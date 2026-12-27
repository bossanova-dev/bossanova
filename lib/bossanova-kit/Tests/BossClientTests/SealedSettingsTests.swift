import BossCore
import BossCrypto
import BossProto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossClient

private final class SettingsKeys: ContentKeyProvider {
  static let userRef = KeyRef(scopeKind: .user, scopeID: "user-1", version: 1)
  static let userKey = Data(repeating: 0x24, count: 32)
  static let v1Ref = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 1)
  static let v1Key = Data(repeating: 0x11, count: 32)
  static let v2Ref = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 2)
  static let v2Key = Data(repeating: 0x22, count: 32)

  struct State {
    var organizationVersion: UInt32 = 2
    var hasV1 = true
    var isUserRotationPending = false
    var sealingCalls: [String] = []
    var lookups: [KeyRef] = []
  }

  let state = Mutex(State())

  init(organizationVersion: UInt32 = 2, hasV1: Bool = true, isUserRotationPending: Bool = false) {
    state.withLock {
      $0.organizationVersion = organizationVersion
      $0.hasV1 = hasV1
      $0.isUserRotationPending = isUserRotationPending
    }
  }

  var sealingCalls: [String] { state.withLock { $0.sealingCalls } }
  var lookups: [KeyRef] { state.withLock { $0.lookups } }

  static func lookup(_ ref: KeyRef) -> Data? {
    switch ref {
    case userRef: userKey
    case v1Ref: v1Key
    case v2Ref: v2Key
    default: nil
    }
  }

  func prepare() async {}

  func all() async throws -> [KeyRef: Data] { [:] }

  func key(for ref: KeyRef) async -> Data? {
    state.withLock { state in
      state.lookups.append(ref)
      return ref == Self.v1Ref && !state.hasV1 ? nil : Self.lookup(ref)
    }
  }

  func sealingKey(organizationID: String) async throws -> SealingKey {
    let version = state.withLock { state in
      state.sealingCalls.append(organizationID)
      return state.organizationVersion
    }
    guard organizationID == "org-1" else { return .rotationPending }
    let ref = version == 1 ? Self.v1Ref : Self.v2Ref
    return .ready(key: SymmetricKey(data: Self.lookup(ref)!), ref: ref)
  }

  func userSealingKey() async throws -> SealingKey {
    if state.withLock({ $0.isUserRotationPending }) { return .rotationPending }
    return .ready(key: SymmetricKey(data: Self.userKey), ref: Self.userRef)
  }
}

@Suite struct SealedSettingsTests {
  private static func tokens() -> CloudTokens {
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    return CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
  }

  private static func backend(_ recorder: RecordingHTTPClient, keys: SettingsKeys) throws -> CloudBackend {
    let deviceKeys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: deviceKeys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    return CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(tokens())),
      contentGate: .enrolled(enrolment, keys: deviceKeys),
      httpClient: recorder,
      contentKeys: keys)
  }

  private static func failure(_ code: Code) -> HTTPResponse {
    HTTPResponse(
      code: code, headers: [:], message: nil, trailers: [:], error: ConnectError(code: code, message: "scripted"),
      tracingInfo: nil)
  }

  private static func recorder(
    _ bodies: [String: any SwiftProtobuf.Message] = [:], failing: [String: Code] = [:]
  ) throws -> RecordingHTTPClient {
    let encoded = try bodies.mapValues { try $0.serializedData() }
    return RecordingHTTPClient(responder: { req in
      let procedure = req.url.lastPathComponent
      if let code = failing[procedure] { return failure(code) }
      return RecordingHTTPClient.ok(encoded[procedure] ?? Data())
    })
  }

  private static func refusal<T>(_ response: ResponseMessage<T>) -> ConnectError? {
    if case .failure(let error) = response.result { return error }
    return nil
  }

  private static func expectRefused<T>(
    _ response: ResponseMessage<T>, _ code: Code, _ message: String, sourceLocation: SourceLocation = #_sourceLocation
  ) {
    let error = refusal(response)
    #expect(error?.code == code, sourceLocation: sourceLocation)
    #expect(error?.message == message, sourceLocation: sourceLocation)
  }

  private static func tagHash(_ tag: String, key: Data = SettingsKeys.v1Key) throws -> String {
    try ContentSeal.keyedHash(key: key, purpose: SealedSettings.noteTagHashPurpose, value: tag)
  }

  private static func openedNote(_ sealedBody: Bossanova_V1_SealedBody, organizationID: String = "org-1")
    -> Bossanova_V1_OrganizationNote
  {
    var carrier = Bossanova_V1_OrganizationNote()
    carrier.organizationID = organizationID
    carrier.sealedBody = sealedBody
    return carrier.openedSealed(lookup: SettingsKeys.lookup)
  }

  private static func note(
    id: String = "n1", organizationID: String = "org-1", body: String, tags: [String], sealedWith ref: KeyRef? = nil
  ) throws -> Bossanova_V1_OrganizationNote {
    var note = Bossanova_V1_OrganizationNote()
    note.id = id
    note.organizationID = organizationID
    note.body = body
    note.tags = tags
    guard let ref else { return note }
    return try note.sealed(key: SettingsKeys.lookup(ref) ?? Data(repeating: 0x77, count: 32), ref: ref)
  }

  private static func noteResponse(_ note: Bossanova_V1_OrganizationNote) -> Bossanova_V1_GetOrganizationNoteResponse {
    var response = Bossanova_V1_GetOrganizationNoteResponse()
    response.note = note
    return response
  }


  @Test func tagHashesMatchGoVectors() throws {
    let key = Data(repeating: 0x69, count: 32)
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 1)
    for raw in ["tech-debt", "  Tech-Debt \t"] {
      let tags = try SealedSettings.normalizeNoteTags([raw])
      #expect(
        try SealedSettings.hashNormalizedNoteTags(tags, key: key, ref: ref, tagHashKey: nil)
          == ["369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821"])
    }
    let unicode = try SealedSettings.normalizeNoteTags(["  ÉCLAIR  "])
    #expect(unicode == ["éclair"])
    #expect(
      try SealedSettings.hashNormalizedNoteTags(unicode, key: key, ref: ref, tagHashKey: nil)
        == ["413d814c022274bed35ff6bf906861408fdec3923cdbc23481596799c2985e09"])
  }

  @Test func tagsNormalizeAndInvalidNotesFailWithTheWebsMessages() throws {
    #expect(try SealedSettings.normalizeNoteTags([" Z ", "Tech-Debt", "tech-debt", "  ÉCLAIR  ", "alpha"])
      == ["alpha", "tech-debt", "z", "éclair"])
    #expect(throws: SealedSettingsError.invalid("invalid note tag: tag must not be empty")) {
      try SealedSettings.normalizeNoteTags(["ok", " \n\t "])
    }
    let long = String(repeating: "A", count: 65)
    #expect(throws: SealedSettingsError.invalid("invalid note tag: tag \"\(long.lowercased())\" exceeds 64 bytes")) {
      try SealedSettings.normalizeNoteTags([long])
    }
    #expect(try SealedSettings.normalizeNoteTags(["  " + String(repeating: "b", count: 64) + "  "]).count == 1)
    let many = (0..<33).map { "tag-\($0)" }
    #expect(throws: SealedSettingsError.invalid("invalid note tag: 33 tags exceeds the limit of 32")) {
      try SealedSettings.normalizeNoteTags(many)
    }
    #expect(try SealedSettings.normalizeNoteTags(many.dropLast() + ["TAG-0"]).count == 32)

    var request = Bossanova_V1_CreateOrganizationNoteRequest()
    request.organizationID = "org-1"
    request.body = " \n "
    #expect(throws: SealedSettingsError.invalid("body must not be empty")) {
      try SealedSettings.sealCreateOrganizationNoteRequest(request: request, key: SettingsKeys.v1Key, ref: SettingsKeys.v1Ref)
    }
    request.body = String(repeating: "x", count: 65537)
    #expect(throws: SealedSettingsError.invalid("body exceeds 65536 bytes")) {
      try SealedSettings.sealCreateOrganizationNoteRequest(request: request, key: SettingsKeys.v1Key, ref: SettingsKeys.v1Ref)
    }
    request.body = String(repeating: "x", count: 65536)
    _ = try SealedSettings.sealCreateOrganizationNoteRequest(request: request, key: SettingsKeys.v1Key, ref: SettingsKeys.v1Ref)
  }

  @Test func nfcAndNfdTagsStayApart() throws {
    let composed = "caf\u{E9}"
    let decomposed = "cafe\u{301}"
    #expect(composed == decomposed, "Swift String equality is canonical, so the dedupe must not use it")
    let tags = try SealedSettings.normalizeNoteTags([composed, decomposed])
    #expect(tags.count == 2)
    let hashes = try SealedSettings.hashNormalizedNoteTags(tags, key: SettingsKeys.v1Key, ref: SettingsKeys.v1Ref, tagHashKey: nil)
    #expect(Set(hashes) == [try Self.tagHash(composed), try Self.tagHash(decomposed)])
  }


  @Test func noteCreateIsSealedUnderTheCurrentKeyWithV1TagHashes() async throws {
    let keys = SettingsKeys()
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder, keys: keys)
    var request = Bossanova_V1_CreateOrganizationNoteRequest()
    request.organizationID = "org-1"
    request.body = "marker-note-body"
    request.tags = [" Ops", "deploy", "OPS"]
    request.repoOriginURL = "https://example.com/repo.git"
    request.sessionID = "s1"
    request.chatID = "c1"
    request.idempotencyKey = " idem-1 "

    _ = try backend.call(await backend.client.createOrganizationNote(request: request, headers: [:]))

    let body = try #require(recorder.bodies(for: "CreateOrganizationNote").first)
    #expect(body.range(of: Data("marker-note-body".utf8)) == nil)
    let sent = try Bossanova_V1_CreateOrganizationNoteRequest(serializedBytes: body)
    #expect(sent.body.isEmpty && sent.tags.isEmpty)
    #expect(sent.sealedBody.sealedType == "bossanova.v1.OrganizationNote")
    #expect(sent.sealedBody.keyRef.keyVersion == 2)
    #expect(sent.tagHashes == [try Self.tagHash("deploy"), try Self.tagHash("ops")].sorted())
    #expect(sent.organizationID == "org-1")
    #expect(sent.repoOriginURL == "https://example.com/repo.git")
    #expect(sent.sessionID == "s1" && sent.chatID == "c1")
    #expect(sent.idempotencyKey == " idem-1 ")
    let opened = Self.openedNote(sent.sealedBody)
    #expect(!opened.hasSealedBody)
    #expect(opened.body == "marker-note-body")
    #expect(opened.tags == ["deploy", "ops"])
    #expect(keys.lookups == [SettingsKeys.v1Ref])
  }

  @Test func noteCreateSealsDeterministicallyOnTheTrimmedIdempotencyKey() throws {
    func sealed(body: String, tags: [String], idempotencyKey: String) throws -> Bossanova_V1_SealedBody {
      var request = Bossanova_V1_CreateOrganizationNoteRequest()
      request.organizationID = "org-1"
      request.body = body
      request.tags = tags
      request.idempotencyKey = idempotencyKey
      return try SealedSettings.sealCreateOrganizationNoteRequest(
        request: request, key: SettingsKeys.v2Key, ref: SettingsKeys.v2Ref, tagHashKey: SettingsKeys.v1Key
      ).sealedBody
    }
    let first = try sealed(body: "same", tags: ["ops", "Deploy"], idempotencyKey: "form-idem-1")
    let retry = try sealed(body: "same", tags: [" deploy ", "OPS"], idempotencyKey: " form-idem-1 ")
    #expect(first.salt == retry.salt)
    #expect(first.ciphertext == retry.ciphertext)
    let changed = try sealed(body: "different", tags: ["ops", "deploy"], idempotencyKey: "form-idem-1")
    #expect(changed.salt != first.salt)
    #expect(changed.ciphertext != first.ciphertext)
  }

  @Test func addNoteSendsASealedNote() async throws {
    let keys = SettingsKeys()
    let recorder = try Self.recorder()
    try await Self.backend(recorder, keys: keys).addNote(organizationID: "org-1", body: "marker-add-note")
    let body = try #require(recorder.bodies(for: "CreateOrganizationNote").first)
    #expect(body.range(of: Data("marker-add-note".utf8)) == nil)
    let sent = try Bossanova_V1_CreateOrganizationNoteRequest(serializedBytes: body)
    #expect(Self.openedNote(sent.sealedBody).body == "marker-add-note")
    #expect(sent.tagHashes.isEmpty)
    #expect(keys.lookups.isEmpty, "a note with no tags needs no v1 key")
  }

  @Test func tagHashKeySelection() async throws {
    var request = Bossanova_V1_CreateOrganizationNoteRequest()
    request.organizationID = "org-1"
    request.body = "body"
    request.tags = ["ops"]

    let v1Only = SettingsKeys(organizationVersion: 1)
    let v1Recorder = try Self.recorder()
    let v1Backend = try Self.backend(v1Recorder, keys: v1Only)
    _ = try v1Backend.call(await v1Backend.client.createOrganizationNote(request: request, headers: [:]))
    let v1Sent = try Bossanova_V1_CreateOrganizationNoteRequest(
      serializedBytes: try #require(v1Recorder.bodies(for: "CreateOrganizationNote").first))
    #expect(v1Sent.tagHashes == [try Self.tagHash("ops")])
    #expect(v1Sent.sealedBody.keyRef.keyVersion == 1)
    #expect(v1Only.lookups.isEmpty, "a v1 sealing key hashes tags without a lookup")

    let noV1 = SettingsKeys(hasV1: false)
    let noV1Recorder = try Self.recorder()
    let noV1Backend = try Self.backend(noV1Recorder, keys: noV1)
    Self.expectRefused(
      await noV1Backend.client.createOrganizationNote(request: request, headers: [:]), .failedPrecondition,
      SealedSettingsError.missingNoteTagKeyMessage)
    #expect(noV1Recorder.bodies(for: "CreateOrganizationNote").isEmpty)
    #expect(throws: SealedSettingsError.missingNoteTagKey) {
      try SealedSettings.sealCreateOrganizationNoteRequest(request: request, key: SettingsKeys.v2Key, ref: SettingsKeys.v2Ref)
    }

    request.tags = []
    _ = try noV1Backend.call(await noV1Backend.client.createOrganizationNote(request: request, headers: [:]))
    #expect(noV1Recorder.bodies(for: "CreateOrganizationNote").count == 1)
    #expect(
      try SealedSettings.sealCreateOrganizationNoteRequest(request: request, key: SettingsKeys.v2Key, ref: SettingsKeys.v2Ref)
        .tagHashes.isEmpty)
  }

  @Test func invalidNoteIsRefusedAsInvalidArgumentWithNothingSent() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder, keys: SettingsKeys())
    var request = Bossanova_V1_CreateOrganizationNoteRequest()
    request.organizationID = "org-1"
    request.body = "   "
    Self.expectRefused(
      await backend.client.createOrganizationNote(request: request, headers: [:]), .invalidArgument,
      "body must not be empty")
    #expect(recorder.bodies(for: "CreateOrganizationNote").isEmpty)
  }


  @Test func noteUpdateMergesTheBodyOrTagsItLeavesUnsetFromTheOpenedBase() async throws {
    let base = try Self.note(body: "base-body", tags: ["ops", "deploy"], sealedWith: SettingsKeys.v2Ref)
    let recorder = try Self.recorder(["GetOrganizationNote": Self.noteResponse(base)])
    let backend = try Self.backend(recorder, keys: SettingsKeys())

    var bodyOnly = Bossanova_V1_UpdateOrganizationNoteRequest()
    bodyOnly.organizationID = "org-1"
    bodyOnly.id = "n1"
    bodyOnly.body = "marker-new-body"
    _ = try backend.call(await backend.client.updateOrganizationNote(request: bodyOnly, headers: [:]))

    var tagsOnly = Bossanova_V1_UpdateOrganizationNoteRequest()
    tagsOnly.organizationID = "org-1"
    tagsOnly.id = "n1"
    tagsOnly.tags.tags = ["Infra"]
    _ = try backend.call(await backend.client.updateOrganizationNote(request: tagsOnly, headers: [:]))

    var both = Bossanova_V1_UpdateOrganizationNoteRequest()
    both.organizationID = "org-1"
    both.id = "n1"
    both.body = "whole"
    both.tags = Bossanova_V1_NoteTagSet()
    _ = try backend.call(await backend.client.updateOrganizationNote(request: both, headers: [:]))

    #expect(recorder.bodies(for: "GetOrganizationNote").count == 2, "a full replacement reads no base")
    let sent = try recorder.bodies(for: "UpdateOrganizationNote").map {
      try Bossanova_V1_UpdateOrganizationNoteRequest(serializedBytes: $0)
    }
    #expect(sent.count == 3)
    #expect(sent.allSatisfy { !$0.hasBody && !$0.hasTags && $0.id == "n1" && $0.organizationID == "org-1" })
    let first = Self.openedNote(sent[0].sealedBody)
    #expect(first.body == "marker-new-body" && first.tags == ["deploy", "ops"])
    #expect(sent[0].tagHashes == [try Self.tagHash("deploy"), try Self.tagHash("ops")].sorted())
    let second = Self.openedNote(sent[1].sealedBody)
    #expect(second.body == "base-body" && second.tags == ["infra"])
    #expect(sent[1].tagHashes == [try Self.tagHash("infra")])
    let third = Self.openedNote(sent[2].sealedBody)
    #expect(third.body == "whole" && third.tags.isEmpty && sent[2].tagHashes.isEmpty)
    #expect(sent[0].sealedBody.salt != sent[1].sealedBody.salt)
  }

  @Test func noteUpdateRefusesAnUnusableBaseWithNothingSent() async throws {
    var update = Bossanova_V1_UpdateOrganizationNoteRequest()
    update.organizationID = "org-1"
    update.id = "n1"
    update.body = "marker-refused"

    let cases: [(String, RecordingHTTPClient, Code, String)] = [
      (
        "unopened",
        try Self.recorder([
          "GetOrganizationNote": Self.noteResponse(
            try Self.note(body: "b", tags: [], sealedWith: KeyRef(scopeKind: .organization, scopeID: "org-1", version: 9)))
        ]), .failedPrecondition, SealedBodySealer.unreadableNoteMessage
      ),
      (
        "other organization",
        try Self.recorder(["GetOrganizationNote": Self.noteResponse(try Self.note(organizationID: "org-2", body: "b", tags: []))]),
        .failedPrecondition, SealedBodySealer.mismatchedNoteMessage
      ),
      (
        "other id",
        try Self.recorder(["GetOrganizationNote": Self.noteResponse(try Self.note(id: "n2", body: "b", tags: []))]),
        .failedPrecondition, SealedBodySealer.mismatchedNoteMessage
      ),
      ("no base", try Self.recorder(), .notFound, SealedBodySealer.noteNotFoundMessage),
      (
        "failed read", try Self.recorder(failing: ["GetOrganizationNote": .notFound]), .failedPrecondition,
        SealedBodySealer.unreadableNoteMessage
      ),
    ]
    for (name, recorder, code, message) in cases {
      let backend = try Self.backend(recorder, keys: SettingsKeys())
      let response = await backend.client.updateOrganizationNote(request: update, headers: [:])
      #expect(Self.refusal(response)?.code == code, "\(name)")
      #expect(Self.refusal(response)?.message == message, "\(name)")
      #expect(recorder.bodies(for: "UpdateOrganizationNote").isEmpty, "\(name)")
    }

    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder, keys: SettingsKeys())
    update.id = ""
    Self.expectRefused(
      await backend.client.updateOrganizationNote(request: update, headers: [:]), .invalidArgument,
      SealedBodySealer.noteIDRequiredMessage)
    #expect(recorder.requests.isEmpty)
  }

  @Test func noteUpdateWithoutABaseReaderRefuses() async throws {
    var update = Bossanova_V1_UpdateOrganizationNoteRequest()
    update.organizationID = "org-1"
    update.id = "n1"
    update.body = "b"
    let sealer = SealedBodySealer(keys: SettingsKeys()) { _ in nil }
    await #expect(throws: ConnectError.self) { _ = try await sealer.seal(update) }
  }


  @Test func savedViewsSealUnderTheUserKeyAndMergeOverTheOpenedBase() async throws {
    var stored = Bossanova_V1_SavedView()
    stored.id = "v1"
    stored.name = "marker-stored-name"
    stored.description_p = "kept"
    stored.filter = Self.filter("old")
    var other = Bossanova_V1_SavedView()
    other.id = "v2"
    other.name = "other"
    var list = Bossanova_V1_ListSavedViewsResponse()
    list.views = [try other.sealed(key: SettingsKeys.userKey, ref: SettingsKeys.userRef),
      try stored.sealed(key: SettingsKeys.userKey, ref: SettingsKeys.userRef)]
    let keys = SettingsKeys()
    let recorder = try Self.recorder(["ListSavedViews": list])
    let backend = try Self.backend(recorder, keys: keys)

    var create = Bossanova_V1_CreateSavedViewRequest()
    create.name = "marker-create-name"
    create.description_p = "d"
    create.filter = Self.filter("q")
    _ = try backend.call(await backend.client.createSavedView(request: create, headers: [:]))
    var update = Bossanova_V1_UpdateSavedViewRequest()
    update.id = "v1"
    update.filter = Self.filter("marker-new-query")
    _ = try backend.call(await backend.client.updateSavedView(request: update, headers: [:]))
    var unmatched = Bossanova_V1_UpdateSavedViewRequest()
    unmatched.id = "gone"
    unmatched.name = "fresh"
    _ = try backend.call(await backend.client.updateSavedView(request: unmatched, headers: [:]))

    #expect(keys.sealingCalls.isEmpty, "saved views never use an organization key")
    let createBody = try #require(recorder.bodies(for: "CreateSavedView").first)
    #expect(createBody.range(of: Data("marker-create-name".utf8)) == nil)
    let sentCreate = try Bossanova_V1_CreateSavedViewRequest(serializedBytes: createBody)
    #expect(sentCreate.name.isEmpty && !sentCreate.hasFilter)
    #expect(sentCreate.sealedBody.keyRef.scopeID == "user-1")
    let openedCreate = Self.openedView(sentCreate.sealedBody)
    #expect(openedCreate.name == "marker-create-name" && openedCreate.filter == Self.filter("q"))

    let updates = try recorder.bodies(for: "UpdateSavedView").map { try Bossanova_V1_UpdateSavedViewRequest(serializedBytes: $0) }
    #expect(updates.count == 2)
    #expect(updates[0].id == "v1" && !updates[0].hasFilter)
    let merged = Self.openedView(updates[0].sealedBody)
    #expect(merged.name == "marker-stored-name" && merged.description_p == "kept")
    #expect(merged.filter == Self.filter("marker-new-query"))
    let fresh = Self.openedView(updates[1].sealedBody)
    #expect(fresh.name == "fresh" && fresh.description_p.isEmpty)
  }

  private static func filter(_ facet: String) -> Bossanova_V1_ViewFilter {
    var clause = Bossanova_V1_ViewFilterClause()
    clause.facet = facet
    var filter = Bossanova_V1_ViewFilter()
    filter.clauses = [clause]
    return filter
  }

  private static func openedView(_ sealedBody: Bossanova_V1_SealedBody) -> Bossanova_V1_SavedView {
    var carrier = Bossanova_V1_SavedView()
    carrier.sealedBody = sealedBody
    return carrier.openedSealed(lookup: SettingsKeys.lookup)
  }

  @Test func savedViewUpdateRefusesAnUnreadableBase() async throws {
    var stored = Bossanova_V1_SavedView()
    stored.id = "v1"
    stored.name = "n"
    var list = Bossanova_V1_ListSavedViewsResponse()
    list.views = [try stored.sealed(key: Data(repeating: 0x77, count: 32), ref: KeyRef(scopeKind: .user, scopeID: "user-1", version: 7))]
    var update = Bossanova_V1_UpdateSavedViewRequest()
    update.id = "v1"
    update.name = "marker"
    for recorder in [try Self.recorder(["ListSavedViews": list]), try Self.recorder(failing: ["ListSavedViews": .notFound])] {
      let backend = try Self.backend(recorder, keys: SettingsKeys())
      Self.expectRefused(
        await backend.client.updateSavedView(request: update, headers: [:]), .failedPrecondition,
        SealedBodySealer.unreadableRecordMessage)
      #expect(recorder.bodies(for: "UpdateSavedView").isEmpty)
    }
  }

  @Test func preferencePatchesMergeOverTheOpenedBase() async throws {
    var stored = Bossanova_V1_UserPreferences()
    stored.theme = .dark
    stored.isIdleShown = true
    stored.pinnedActions = ["archive"]
    stored.isNotifyAllOrgs = true
    var response = Bossanova_V1_GetUserPreferencesResponse()
    response.preferences = try stored.sealed(key: SettingsKeys.userKey, ref: SettingsKeys.userRef)
    let keys = SettingsKeys()
    let recorder = try Self.recorder(["GetUserPreferences": response])
    let backend = try Self.backend(recorder, keys: keys)

    try await backend.updateAccountPreferences(PreferencesPatch(layout: .list))
    var pins = Bossanova_V1_UpdateUserPreferencesRequest()
    pins.pinnedActions.actions = ["merge", "pause"]
    pins.isIdleShown = false
    _ = try backend.call(await backend.client.updateUserPreferences(request: pins, headers: [:]))

    #expect(keys.sealingCalls.isEmpty)
    let sent = try recorder.bodies(for: "UpdateUserPreferences").map {
      try Bossanova_V1_UpdateUserPreferencesRequest(serializedBytes: $0)
    }
    #expect(sent.count == 2)
    #expect(sent.allSatisfy { !$0.hasSessionsLayout && !$0.hasPinnedActions && $0.hasSealedBody })
    let layout = Self.openedPreferences(sent[0].sealedBody)
    #expect(layout.sessionsLayout == .list && layout.theme == .dark && layout.isIdleShown)
    #expect(layout.pinnedActions == ["archive"] && layout.isNotifyAllOrgs)
    let pinned = Self.openedPreferences(sent[1].sealedBody)
    #expect(pinned.pinnedActions == ["merge", "pause"] && !pinned.isIdleShown && pinned.theme == .dark)
  }

  @Test func aDisplayPreferenceChangesOnlyItsFieldsOfTheOpenedDisplay() async throws {
    var stored = Bossanova_V1_UserPreferences()
    stored.sessionsDisplay.grouping = .UNRECOGNIZED(42)
    stored.sessionsDisplay.ordering = .smallest
    stored.sessionsDisplay.properties = ["size"]
    var response = Bossanova_V1_GetUserPreferencesResponse()
    response.preferences = try stored.sealed(key: SettingsKeys.userKey, ref: SettingsKeys.userRef)
    let recorder = try Self.recorder(["GetUserPreferences": response])
    let backend = try Self.backend(recorder, keys: SettingsKeys())

    try await backend.updateAccountPreferences(PreferencesPatch(subSessions: .hidden))

    let sent = try recorder.bodies(for: "UpdateUserPreferences").map {
      try Bossanova_V1_UpdateUserPreferencesRequest(serializedBytes: $0)
    }
    let display = Self.openedPreferences(try #require(sent.first).sealedBody).sessionsDisplay
    #expect(display.subSessions == .hidden)
    #expect(display.grouping == .UNRECOGNIZED(42))
    #expect(display.ordering == .smallest && display.properties == ["size"])
    #expect(try await backend.accountPreferences().grouping == nil)
  }

  private static func openedPreferences(_ sealedBody: Bossanova_V1_SealedBody) -> Bossanova_V1_UserPreferences {
    var carrier = Bossanova_V1_UserPreferences()
    carrier.sealedBody = sealedBody
    return carrier.openedSealed(lookup: SettingsKeys.lookup)
  }

  @Test func preferencesRefuseOnRotationPendingOrAnUnreadableBase() async throws {
    var patch = Bossanova_V1_UpdateUserPreferencesRequest()
    patch.theme = .light

    let pendingRecorder = try Self.recorder()
    let pending = try Self.backend(pendingRecorder, keys: SettingsKeys(isUserRotationPending: true))
    Self.expectRefused(
      await pending.client.updateUserPreferences(request: patch, headers: [:]), .failedPrecondition,
      SealedBodySealer.rotationPendingMessage)
    #expect(pendingRecorder.requests.isEmpty)

    let failingRecorder = try Self.recorder(failing: ["GetUserPreferences": .unavailable])
    let failing = try Self.backend(failingRecorder, keys: SettingsKeys())
    Self.expectRefused(
      await failing.client.updateUserPreferences(request: patch, headers: [:]), .failedPrecondition,
      SealedBodySealer.unreadableRecordMessage)
    #expect(failingRecorder.bodies(for: "UpdateUserPreferences").isEmpty)
  }

  @Test func userSettingsMergesCopyEveryPatchedField() {
    var request = Bossanova_V1_UpdateUserPreferencesRequest()
    request.theme = .light
    request.sessionOpenTarget = .chat
    request.sessionsLayout = .list
    request.isIdleShown = true
    request.pinnedActions.actions = ["a"]
    request.isNotifyAllOrgs = true
    request.sessionsDisplay.properties = ["status"]
    request.defaultSessionsDisplay.properties = ["repo"]
    var expected = Bossanova_V1_UserPreferences()
    expected.theme = .light
    expected.sessionOpenTarget = .chat
    expected.sessionsLayout = .list
    expected.isIdleShown = true
    expected.pinnedActions = ["a"]
    expected.isNotifyAllOrgs = true
    expected.sessionsDisplay = request.sessionsDisplay
    expected.defaultSessionsDisplay = request.defaultSessionsDisplay
    #expect(SealedSettings.mergeUserPreferencesPatch(request: request, base: nil) == expected)
    #expect(SealedSettings.mergeUserPreferencesPatch(request: .init(), base: expected) == expected)

    var view = Bossanova_V1_UpdateSavedViewRequest()
    view.name = "n"
    view.description_p = "d"
    view.display.properties = ["repo"]
    let merged = SealedSettings.mergeSavedViewPatch(request: view, base: nil)
    #expect(merged.name == "n" && merged.description_p == "d" && merged.display.properties == ["repo"] && !merged.hasFilter)
  }


  @Test func triggerToggleGoesOutUnsealedAndBodyWritesAreSealed() async throws {
    let keys = SettingsKeys(organizationVersion: 1)
    var base = Bossanova_V1_Trigger()
    base.id = "t1"
    base.organizationID = "org-1"
    base.name = "Watcher"
    base.launch.promptTemplate = "Run it"
    var getTrigger = Bossanova_V1_GetTriggerResponse()
    getTrigger.trigger = try base.sealed(key: SettingsKeys.v1Key, ref: SettingsKeys.v1Ref)
    let recorder = try Self.recorder(["GetTrigger": getTrigger])
    let backend = try Self.backend(recorder, keys: keys)

    try await backend.setTriggerEnabled(id: "t1", true)
    var toggle = Bossanova_V1_UpdateTriggerRequest()
    toggle.id = "t1"
    toggle.isEnabled = true
    #expect(recorder.bodies(for: "UpdateTrigger") == [try toggle.serializedData()])
    #expect(keys.sealingCalls.isEmpty && keys.lookups.isEmpty)

    var rename = toggle
    rename.organizationID = "org-1"
    rename.name = "marker-trigger-name"
    _ = await backend.client.updateTrigger(request: rename, headers: [:])
    var create = Bossanova_V1_CreateTriggerRequest()
    create.organizationID = "org-1"
    create.name = "marker-trigger-name"
    create.launch.promptTemplate = "Run it"
    _ = await backend.client.createTrigger(request: create, headers: [:])

    let updates = recorder.bodies(for: "UpdateTrigger")
    let creates = recorder.bodies(for: "CreateTrigger")
    #expect(updates.count == 2 && creates.count == 1)
    let sealedUpdate = try Bossanova_V1_UpdateTriggerRequest(serializedBytes: updates[1])
    let sealedCreate = try Bossanova_V1_CreateTriggerRequest(serializedBytes: creates[0])
    #expect(sealedUpdate.hasSealedBody && !sealedUpdate.hasName)
    #expect(sealedCreate.hasSealedBody && sealedCreate.name.isEmpty)
    for body in updates.dropFirst() + creates {
      #expect(!String(decoding: body, as: UTF8.self).contains("marker-trigger-name"))
    }
  }

  @Test func triggerUpdateNeedsSealOnlyForSealedFields() {
    var request = Bossanova_V1_UpdateTriggerRequest()
    request.id = "t1"
    request.isEnabled = false
    request.cooldownSeconds = 5
    request.launch.shouldRunSetupCommand = true
    #expect(!SealedSettings.triggerUpdateNeedsSeal(request))
    let sealedEdits: [(inout Bossanova_V1_UpdateTriggerRequest) -> Void] = [
      { $0.name = "n" },
      { $0.gate = Bossanova_V1_TriggerGate() },
      { $0.shouldClearGate = true },
      { $0.payloadFields = ["a"] },
      { $0.shouldClearPayloadFields = true },
      { $0.launch.promptTemplate = "p" },
      { $0.launch.skillName = "s" },
    ]
    for edit in sealedEdits {
      var edited = request
      edit(&edited)
      #expect(SealedSettings.triggerUpdateNeedsSeal(edited))
    }
  }


  @Test func everySealedRequestRootHasARoute() {
    let roots = SealedEnvelope.requestRoots.filter { SealedEnvelope.isSealedRequestRoot($0) }
    #expect(roots == SealedEnvelope.requestRoots)
    #expect(Set(SealedBodySealer.routes.keys) == roots)
    for type in SealedEnvelope.dedicatedSealerTypes {
      #expect(SealedBodySealer.routes[type] != .envelope, "\(type) needs its dedicated sealer")
    }
  }

  @Test func theEnvelopeStillRefusesTheDedicatedTypes() {
    let messages: [any SwiftProtobuf.Message] = [
      Bossanova_V1_CreateOrganizationNoteRequest(), Bossanova_V1_UpdateOrganizationNoteRequest(),
      Bossanova_V1_CreateSavedViewRequest(), Bossanova_V1_UpdateSavedViewRequest(),
      Bossanova_V1_UpdateUserPreferencesRequest(),
    ]
    #expect(Set(messages.map { type(of: $0).protoMessageName }) == SealedEnvelope.dedicatedSealerTypes)
    for message in messages {
      #expect(throws: SealedEnvelopeError.requiresDedicatedSealer(type(of: message).protoMessageName)) {
        _ = try message.sealed(key: SettingsKeys.v1Key, ref: SettingsKeys.v1Ref)
      }
    }
  }

  @Test func noSessionWebhookMessageIsASealedRoot() {
    let webhooks = SealSchema.bundled.allMessages.filter { $0.fullName.contains("SessionWebhook") }
    #expect(!webhooks.isEmpty)
    for message in webhooks {
      #expect(!message.isSealedRoot, "\(message.fullName)")
      #expect(SealedBodySealer.routes[message.fullName] == nil, "\(message.fullName)")
    }
  }
}
