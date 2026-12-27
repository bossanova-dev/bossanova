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

private final class TriggerContentKeys: ContentKeyProvider {
  enum Mode: Sendable { case ready, rotationPending, throwing }

  static let ref = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 1)

  private struct State {
    var mode = Mode.ready
    var sealingCalls: [String] = []
  }

  let symmetric = SymmetricKey(size: .bits256)
  private let state = Mutex(State())

  init(_ mode: Mode = .ready) {
    state.withLock { $0.mode = mode }
  }

  var data: Data { symmetric.withUnsafeBytes { Data($0) } }
  var sealingCalls: [String] { state.withLock { $0.sealingCalls } }

  func lookup(_ ref: KeyRef) -> Data? { ref == Self.ref ? data : nil }

  func prepare() async {}

  func all() async throws -> [KeyRef: Data] { [:] }

  func key(for ref: KeyRef) async -> Data? { lookup(ref) }

  func sealingKey(organizationID: String) async throws -> SealingKey {
    let mode = state.withLock { state in
      state.sealingCalls.append(organizationID)
      return state.mode
    }
    switch mode {
    case .rotationPending: return .rotationPending
    case .throwing: throw ContentKeyError.recipientNotActive
    case .ready:
      return organizationID == "org-1" ? .ready(key: symmetric, ref: Self.ref) : .rotationPending
    }
  }

  func userSealingKey() async throws -> SealingKey { .rotationPending }
}

@Suite struct TriggerSealTests {
  private static let ref = TriggerContentKeys.ref
  private static let validFields = TriggerSealedFields(
    name: "Deploy watcher",
    promptTemplate: "Inspect {{payload.body.ref}} for {{trigger.name}} ({{event.type}})",
    skillName: "boss-review",
    gateScriptPath: "ci/check.sh",
    gateTimeoutSeconds: 45,
    payloadFields: ["body.ref"])
  private static let plainFields = TriggerSealedFields(name: "Deploy", promptTemplate: "Run it")

  private static func keyData() -> Data {
    SymmetricKey(size: .bits256).withUnsafeBytes { Data($0) }
  }

  private static func validationError(_ body: () throws -> Void) -> TriggerValidationError? {
    do {
      try body()
      return nil
    } catch let error as TriggerValidationError {
      return error
    } catch {
      return nil
    }
  }

  /// Compares by UTF-8 bytes: Swift `String` equality is canonical, the web's is not.
  private static func expectRefusal(
    _ fields: TriggerSealedFields, _ message: String, sourceLocation: SourceLocation = #_sourceLocation
  ) {
    let error = validationError { try TriggerSeal.validateTriggerSealedFields(fields) }
    #expect(error.map { Array($0.message.utf8) } == Array(message.utf8), sourceLocation: sourceLocation)
  }

  private static func with(_ edit: (inout TriggerSealedFields) -> Void) -> TriggerSealedFields {
    var fields = plainFields
    edit(&fields)
    return fields
  }

  private static func opened(_ sealedBody: Bossanova_V1_SealedBody, key: Data, gateTimeout: Int32? = nil)
    -> Bossanova_V1_Trigger
  {
    var stored = Bossanova_V1_Trigger()
    stored.id = "trg-1"
    stored.organizationID = "org-1"
    stored.launch = Bossanova_V1_TriggerLaunchSettings()
    if let gateTimeout { stored.gate.timeoutSeconds = gateTimeout }
    stored.sealedBody = sealedBody
    return stored.openedSealed { _ in key }
  }

  private static func baseCreate() -> Bossanova_V1_CreateTriggerRequest {
    var create = Bossanova_V1_CreateTriggerRequest()
    create.organizationID = "org-1"
    create.name = "Deploy watcher"
    create.payloadFields = ["body.ref"]
    create.launch.promptTemplate = "Inspect {{payload.body.ref}}"
    create.launch.skillName = "boss-review"
    create.gate.scriptPath = "ci/check.sh"
    create.gate.timeoutSeconds = 30
    return create
  }

  private static func storedTrigger(_ create: Bossanova_V1_CreateTriggerRequest = baseCreate(), key: Data) throws
    -> Bossanova_V1_Trigger
  {
    let sealed = try TriggerSeal.sealCreateTriggerRequest(create, key: key, ref: ref)
    var stored = Bossanova_V1_Trigger()
    stored.id = "trg-1"
    stored.organizationID = sealed.organizationID
    stored.payloadFields = sealed.payloadFields
    stored.launch = sealed.launch
    stored.gate = sealed.gate
    stored.sealedBody = sealed.sealedBody
    return stored
  }

  private static func openedBase(key: Data) throws -> Bossanova_V1_Trigger {
    try storedTrigger(key: key).openedSealed { _ in key }
  }

  @Test func validationAcceptsTheWebsValidFields() throws {
    try TriggerSeal.validateTriggerSealedFields(Self.validFields)
    try TriggerSeal.validateTriggerSealedFields(Self.with { $0.promptTemplate = "Type {{ event.type }}" })
  }

  @Test func validationRefusesWithTheWebsMessages() {
    let cases: [(TriggerSealedFields, String)] = [
      (Self.with { $0.promptTemplate = "Check {{payload.body.missing}}" },
       "launch.prompt_template: unknown placeholder {{payload.body.missing}}"),
      (Self.with { $0.promptTemplate = "Open {{event.type" }, "launch.prompt_template: unterminated {{ placeholder"),
      (Self.with { $0.promptTemplate = String(repeating: "x", count: 16 * 1024 + 1) },
       "launch.prompt_template: must be at most 16384 bytes"),
      (Self.with { $0.promptTemplate = "" }, "launch.prompt_template: prompt template is required"),
      (Self.with { $0.skillName = "BAD!" }, "launch.skill_name: must match ^[a-z0-9][a-z0-9:_-]{0,63}$"),
      (Self.with { $0.gateScriptPath = "../escape.sh" }, "gate.script_path: must not contain a \"..\" segment"),
      (Self.with { $0.gateScriptPath = "/abs.sh" },
       "gate.script_path: must be relative to the repo root, e.g. scripts/has-work.sh"),
      (Self.with { $0.gateScriptPath = "a b.sh" }, "gate.script_path: must not contain whitespace or control characters"),
      (Self.with { $0.gateScriptPath = "./x.sh" }, "gate.script_path: must be a clean file path, e.g. scripts/has-work.sh"),
      (Self.with { $0.gateScriptPath = "a//b.sh" }, "gate.script_path: must be a clean file path, e.g. scripts/has-work.sh"),
      (Self.with { $0.gateScriptPath = "." }, "gate.script_path: must be a clean file path, e.g. scripts/has-work.sh"),
      (Self.with { $0.gateScriptPath = "ci/x.sh"; $0.gateTimeoutSeconds = -1 },
       "gate.timeout_seconds: must be between 0 and 300"),
      (Self.with { $0.gateScriptPath = "ci/x.sh"; $0.gateTimeoutSeconds = 301 },
       "gate.timeout_seconds: must be between 0 and 300"),
      (Self.with { $0.gateTimeoutSeconds = 5 }, "gate.timeout_seconds: requires gate.script_path"),
      (Self.with { $0.name = "bad\nname" }, "name: must not contain control characters"),
      (Self.with { $0.name = "   " }, "name: name is required"),
      (Self.with { $0.name = "\u{FEFF}" }, "name: name is required"),
      (Self.with { $0.name = "\u{85}" }, "name: must not contain control characters"),
      (Self.with { $0.promptTemplate = "{{\u{85}event.type}}" },
       "launch.prompt_template: unknown placeholder {{\u{85}event.type}}"),
      (Self.with { $0.name = String(repeating: "n", count: 101) },
       "name: must be valid text of at most 100 characters"),
    ]
    for (fields, message) in cases {
      Self.expectRefusal(fields, message)
    }
  }

  @Test func nameLengthCountsUnicodeScalarsNotGraphemes() throws {
    let hundred = "a" + String(repeating: "\u{301}", count: 99)
    #expect(hundred.count == 1 && hundred.unicodeScalars.count == 100)
    try TriggerSeal.validateTriggerSealedFields(Self.with { $0.name = hundred })
    Self.expectRefusal(Self.with { $0.name = hundred + "\u{301}" }, "name: must be valid text of at most 100 characters")
  }

  @Test func unknownPlaceholdersAreTruncatedToSixtyFourBytesOnScalarBoundaries() {
    let key = "a" + String(repeating: "\u{E9}", count: 40)
    let truncated = "a" + String(repeating: "\u{E9}", count: 31)
    #expect(truncated.utf8.count == 63)
    Self.expectRefusal(
      Self.with { $0.promptTemplate = "{{\(key)}}" }, "launch.prompt_template: unknown placeholder {{\(truncated)}}")
  }

  @Test func placeholdersMatchDeclaredFieldsByBytesNotCanonicalEquivalence() throws {
    let composed = "caf\u{E9}"
    let decomposed = "cafe\u{301}"
    #expect(composed == decomposed, "Swift String equality is canonical, so placeholder matching must not use it")
    try TriggerSeal.validateTriggerSealedFields(
      Self.with { $0.promptTemplate = "{{payload.\(composed)}}"; $0.payloadFields = [composed] })
    Self.expectRefusal(
      Self.with { $0.promptTemplate = "{{payload.\(decomposed)}}"; $0.payloadFields = [composed] },
      "launch.prompt_template: unknown placeholder {{payload.\(decomposed)}}")
  }

  @Test func createSealsTheBodyAndStripsPlaintextFromTheWire() throws {
    let key = Self.keyData()
    var request = Bossanova_V1_CreateTriggerRequest()
    request.organizationID = "org-1"
    request.name = "Deploy watcher"
    request.triggerType = "http"
    request.payloadFields = ["body.ref"]
    request.launch.promptTemplate = "Inspect {{payload.body.ref}}"
    request.launch.skillName = "boss-review"
    request.launch.agentName = "claude"
    request.gate.scriptPath = "ci/check.sh"
    request.gate.timeoutSeconds = 30

    let sealed = try TriggerSeal.sealCreateTriggerRequest(request, key: key, ref: Self.ref)
    #expect(sealed.hasSealedBody && sealed.sealedBody.sealedType == "bossanova.v1.Trigger")
    #expect(sealed.name.isEmpty && sealed.launch.promptTemplate.isEmpty && sealed.launch.skillName.isEmpty)
    #expect(sealed.launch.agentName == "claude" && sealed.triggerType == "http" && sealed.payloadFields == ["body.ref"])
    #expect(sealed.hasGate && sealed.gate.scriptPath.isEmpty && sealed.gate.timeoutSeconds == 30)

    var stored = Bossanova_V1_Trigger()
    stored.id = "trg-1"
    stored.organizationID = "org-1"
    stored.launch = sealed.launch
    stored.gate = sealed.gate
    stored.sealedBody = sealed.sealedBody
    let opened = stored.openedSealed { _ in key }
    #expect(!opened.hasSealedBody && opened.name == "Deploy watcher")
    #expect(opened.launch.promptTemplate == "Inspect {{payload.body.ref}}" && opened.launch.skillName == "boss-review")
    #expect(opened.gate.scriptPath == "ci/check.sh" && opened.gate.timeoutSeconds == 30)
  }

  @Test func createWithAnEmptyGatePathDropsTheGate() throws {
    var request = Bossanova_V1_CreateTriggerRequest()
    request.organizationID = "org-1"
    request.name = "n"
    request.launch.promptTemplate = "p"
    request.gate = Bossanova_V1_TriggerGate()
    let sealed = try TriggerSeal.sealCreateTriggerRequest(request, key: Self.keyData(), ref: Self.ref)
    #expect(!sealed.hasGate)
  }

  @Test func updateMergesOverTheOpenedBase() throws {
    let key = Self.keyData()
    let base = try Self.openedBase(key: key)
    #expect(TriggerSeal.isOpenedTrigger(base))

    var clear = Bossanova_V1_UpdateTriggerRequest()
    clear.id = "trg-1"
    clear.shouldClearGate = true
    let cleared = try TriggerSeal.sealUpdateTriggerRequest(clear, base: base, key: key, ref: Self.ref)
    #expect(cleared.hasSealedBody && cleared.shouldClearGate && !cleared.hasGate)
    #expect(Self.opened(cleared.sealedBody, key: key).hasGate == false)

    var rename = Bossanova_V1_UpdateTriggerRequest()
    rename.id = "trg-1"
    rename.name = "Renamed"
    let renamed = try TriggerSeal.sealUpdateTriggerRequest(
      rename, base: base, organizationID: "org-1", key: key, ref: Self.ref)
    #expect(!renamed.hasName && !renamed.hasGate && !renamed.shouldClearGate)
    let reopened = Self.opened(renamed.sealedBody, key: key, gateTimeout: 30)
    #expect(reopened.name == "Renamed" && reopened.launch.promptTemplate == "Inspect {{payload.body.ref}}")
    #expect(reopened.launch.skillName == "boss-review" && reopened.gate.scriptPath == "ci/check.sh")
    #expect(reopened.gate.timeoutSeconds == 30)

    var emptyGate = Bossanova_V1_UpdateTriggerRequest()
    emptyGate.id = "trg-1"
    emptyGate.gate = Bossanova_V1_TriggerGate()
    let emptied = try TriggerSeal.sealUpdateTriggerRequest(emptyGate, base: base, key: key, ref: Self.ref)
    #expect(emptied.shouldClearGate && !emptied.hasGate)

    var regate = Bossanova_V1_UpdateTriggerRequest()
    regate.id = "trg-1"
    regate.gate.scriptPath = "ci/other.sh"
    regate.gate.timeoutSeconds = 10
    let regated = try TriggerSeal.sealUpdateTriggerRequest(regate, base: base, key: key, ref: Self.ref)
    #expect(regated.hasGate && regated.gate.scriptPath.isEmpty && regated.gate.timeoutSeconds == 10)
    #expect(Self.opened(regated.sealedBody, key: key, gateTimeout: 10).gate.scriptPath == "ci/other.sh")
  }

  @Test func updateTakesBothLaunchStringsFromTheRequestWhenItCarriesLaunch() throws {
    let key = Self.keyData()
    let base = try Self.openedBase(key: key)
    var request = Bossanova_V1_UpdateTriggerRequest()
    request.id = "trg-1"
    request.name = "Renamed"
    request.launch.agentName = "codex"
    let error = Self.validationError {
      _ = try TriggerSeal.sealUpdateTriggerRequest(request, base: base, key: key, ref: Self.ref)
    }
    #expect(error == TriggerValidationError(field: "launch.prompt_template", reason: "prompt template is required"))
  }

  @Test func clearingPayloadFieldsLeavesNoDeclaredPlaceholders() throws {
    let key = Self.keyData()
    let base = try Self.openedBase(key: key)
    var request = Bossanova_V1_UpdateTriggerRequest()
    request.id = "trg-1"
    request.shouldClearPayloadFields = true
    let error = Self.validationError {
      _ = try TriggerSeal.sealUpdateTriggerRequest(request, base: base, key: key, ref: Self.ref)
    }
    #expect(error?.message == "launch.prompt_template: unknown placeholder {{payload.body.ref}}")

    request.launch.promptTemplate = "No placeholders"
    let sealed = try TriggerSeal.sealUpdateTriggerRequest(request, base: base, key: key, ref: Self.ref)
    #expect(sealed.shouldClearPayloadFields && sealed.payloadFields.isEmpty && sealed.hasSealedBody)
  }

  @Test func aMigratedBaseNeedsAFullReplacement() throws {
    let key = Self.keyData()
    var migrated = Bossanova_V1_Trigger()
    migrated.id = "trg-migrated"
    migrated.organizationID = "org-1"
    migrated.triggerType = "http"
    migrated.payloadFields = ["body.ref"]
    #expect(!TriggerSeal.isOpenedTrigger(migrated))

    var full = Bossanova_V1_UpdateTriggerRequest()
    full.id = "trg-migrated"
    full.organizationID = "org-1"
    full.name = "Migrated watcher"
    full.launch.promptTemplate = "Inspect {{payload.body.ref}}"
    full.shouldClearGate = true
    #expect(TriggerSeal.triggerUpdateSuppliesFullBody(full, base: migrated))
    let resaved = try TriggerSeal.sealUpdateTriggerRequest(
      full, base: migrated, organizationID: "org-1", key: key, ref: Self.ref)
    #expect(resaved.hasSealedBody && !resaved.hasName && resaved.launch.promptTemplate.isEmpty && resaved.shouldClearGate)

    var nameOnly = Bossanova_V1_UpdateTriggerRequest()
    nameOnly.id = "trg-migrated"
    nameOnly.name = "Migrated watcher"
    #expect(!TriggerSeal.triggerUpdateSuppliesFullBody(nameOnly, base: migrated))
    let error = Self.validationError {
      _ = try TriggerSeal.sealUpdateTriggerRequest(nameOnly, base: migrated, key: key, ref: Self.ref)
    }
    #expect(error?.field == "launch.prompt_template")
  }

  private static func tokens() -> CloudTokens {
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    return CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
  }

  private static func backend(_ recorder: RecordingHTTPClient, keys: TriggerContentKeys) throws -> CloudBackend {
    let deviceKeys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: deviceKeys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    return CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(tokens())),
      contentGate: .enrolled(enrolment, keys: deviceKeys),
      httpClient: recorder,
      contentKeys: keys)
  }

  private static func recorder(base: Bossanova_V1_Trigger? = nil, failingRead: Bool = false) throws
    -> RecordingHTTPClient
  {
    var response = Bossanova_V1_GetTriggerResponse()
    if let base { response.trigger = base }
    let encoded = try response.serializedData()
    return RecordingHTTPClient(responder: { req in
      guard req.url.lastPathComponent == "GetTrigger" else { return RecordingHTTPClient.ok() }
      guard !failingRead else {
        return HTTPResponse(
          code: .unavailable, headers: [:], message: nil, trailers: [:],
          error: ConnectError(code: .unavailable, message: "scripted"), tracingInfo: nil)
      }
      return RecordingHTTPClient.ok(encoded)
    })
  }

  private static func expectRefused<T>(
    _ response: ResponseMessage<T>, _ code: Code, _ message: String, sourceLocation: SourceLocation = #_sourceLocation
  ) {
    guard case .failure(let error) = response.result else {
      Issue.record("expected a refusal", sourceLocation: sourceLocation)
      return
    }
    #expect(error.code == code, sourceLocation: sourceLocation)
    #expect(error.message == message, sourceLocation: sourceLocation)
  }

  private static func expectNothingSent(_ recorder: RecordingHTTPClient, sourceLocation: SourceLocation = #_sourceLocation) {
    #expect(recorder.bodies(for: "CreateTrigger").isEmpty, sourceLocation: sourceLocation)
    #expect(recorder.bodies(for: "UpdateTrigger").isEmpty, sourceLocation: sourceLocation)
  }

  private static func rename(organizationID: String = "org-1", id: String = "trg-1") -> Bossanova_V1_UpdateTriggerRequest {
    var request = Bossanova_V1_UpdateTriggerRequest()
    request.organizationID = organizationID
    request.id = id
    request.name = "Renamed"
    return request
  }

  private static func create(promptTemplate: String = "Run it") -> Bossanova_V1_CreateTriggerRequest {
    var request = Bossanova_V1_CreateTriggerRequest()
    request.organizationID = "org-1"
    request.name = "marker-trigger-name"
    request.launch.promptTemplate = promptTemplate
    return request
  }

  @Test func theToggleGoesOutByteIdenticalWithNoKeyOrBaseCall() async throws {
    let keys = TriggerContentKeys()
    let recorder = try Self.recorder()
    try await Self.backend(recorder, keys: keys).setTriggerEnabled(id: "trg-1", false)
    var toggle = Bossanova_V1_UpdateTriggerRequest()
    toggle.id = "trg-1"
    toggle.isEnabled = false
    #expect(recorder.bodies(for: "UpdateTrigger") == [try toggle.serializedData()])
    #expect(keys.sealingCalls.isEmpty && recorder.bodies(for: "GetTrigger").isEmpty)
  }

  @Test func theInterceptorSealsCreatesAndMergesUpdatesOverTheOpenedBase() async throws {
    let keys = TriggerContentKeys()
    let recorder = try Self.recorder(base: Self.storedTrigger(key: keys.data))
    let backend = try Self.backend(recorder, keys: keys)

    _ = await backend.client.createTrigger(request: Self.create(), headers: [:])
    let created = try Bossanova_V1_CreateTriggerRequest(serializedBytes: #require(recorder.bodies(for: "CreateTrigger").first))
    #expect(created.hasSealedBody && created.name.isEmpty && created.launch.promptTemplate.isEmpty)
    #expect(Self.opened(created.sealedBody, key: keys.data).name == "marker-trigger-name")

    _ = await backend.client.updateTrigger(request: Self.rename(), headers: [:])
    let updated = try Bossanova_V1_UpdateTriggerRequest(serializedBytes: #require(recorder.bodies(for: "UpdateTrigger").first))
    #expect(updated.hasSealedBody && !updated.hasName && updated.organizationID == "org-1")
    let merged = Self.opened(updated.sealedBody, key: keys.data, gateTimeout: 30)
    #expect(merged.name == "Renamed" && merged.launch.promptTemplate == "Inspect {{payload.body.ref}}")
    #expect(merged.gate.scriptPath == "ci/check.sh")
    #expect(keys.sealingCalls == ["org-1", "org-1"])
  }

  @Test func aMissingKeyRefusesCreateWithTheTriggerKeyMessage() async throws {
    let keys = TriggerContentKeys(.throwing)
    let recorder = try Self.recorder()
    Self.expectRefused(
      try await Self.backend(recorder, keys: keys).client.createTrigger(request: Self.create(), headers: [:]),
      .failedPrecondition, SealedBodySealer.triggerKeyUnavailableMessage)
    #expect(SealedBodySealer.triggerKeyUnavailableMessage == "Organization encryption key is unavailable to encrypt triggers.")
    Self.expectNothingSent(recorder)
  }

  @Test func keyFailuresRefuseBeforeAnyBaseRead() async throws {
    for (mode, message) in [
      (TriggerContentKeys.Mode.rotationPending, SealedBodySealer.rotationPendingMessage),
      (.throwing, SealedBodySealer.triggerKeyUnavailableMessage),
    ] {
      let keys = TriggerContentKeys(mode)
      let recorder = try Self.recorder(base: Self.storedTrigger(key: keys.data))
      Self.expectRefused(
        try await Self.backend(recorder, keys: keys).client.updateTrigger(request: Self.rename(), headers: [:]),
        .failedPrecondition, message)
      #expect(recorder.bodies(for: "GetTrigger").isEmpty)
      Self.expectNothingSent(recorder)
    }
  }

  @Test func anUpdateWithoutAnOrganizationIsRefusedBeforeAnyKeyOrBaseCall() async throws {
    let keys = TriggerContentKeys()
    let recorder = try Self.recorder()
    Self.expectRefused(
      try await Self.backend(recorder, keys: keys).client.updateTrigger(request: Self.rename(organizationID: ""), headers: [:]),
      .failedPrecondition, SealedBodySealer.organizationUnresolvedMessage)
    #expect(keys.sealingCalls.isEmpty && recorder.bodies(for: "GetTrigger").isEmpty)
    Self.expectNothingSent(recorder)
  }

  @Test func unusableBasesAreRefusedWithTheWebsCodesAndMessages() async throws {
    let unreadable = SealedBodySealer.unreadableTriggerMessage
    #expect(unreadable == "Existing encrypted trigger could not be opened before updating.")
    let sealedElsewhere = try Self.storedTrigger(key: Self.keyData())
    var plaintext = Bossanova_V1_Trigger()
    plaintext.id = "trg-1"
    plaintext.organizationID = "org-1"
    plaintext.name = "Injected name"
    plaintext.launch.promptTemplate = "Injected prompt"
    plaintext.launch.skillName = "injected-skill"
    plaintext.gate.scriptPath = "ci/injected.sh"
    var otherOrganization = plaintext
    otherOrganization.organizationID = "org-2"

    let cases: [(base: Bossanova_V1_Trigger?, failingRead: Bool, request: Bossanova_V1_UpdateTriggerRequest, code: Code, message: String)] = [
      (sealedElsewhere, false, Self.rename(), .failedPrecondition, unreadable),
      (plaintext, false, Self.rename(), .failedPrecondition, unreadable),
      (otherOrganization, false, Self.rename(), .failedPrecondition, SealedBodySealer.mismatchedTriggerMessage),
      (plaintext, false, Self.rename(id: ""), .invalidArgument, "id is required"),
      (nil, false, Self.rename(), .notFound, "Trigger not found"),
      (nil, true, Self.rename(), .failedPrecondition, unreadable),
    ]
    for testCase in cases {
      let keys = TriggerContentKeys()
      let recorder = try Self.recorder(base: testCase.base, failingRead: testCase.failingRead)
      Self.expectRefused(
        try await Self.backend(recorder, keys: keys).client.updateTrigger(request: testCase.request, headers: [:]),
        testCase.code, testCase.message)
      #expect(keys.sealingCalls == ["org-1"])
      Self.expectNothingSent(recorder)
    }
    #expect(SealedBodySealer.mismatchedTriggerMessage == "Existing trigger did not match requested organization or id.")
  }

  @Test func anInvalidCreateIsRefusedAsInvalidArgument() async throws {
    let keys = TriggerContentKeys()
    let recorder = try Self.recorder()
    Self.expectRefused(
      try await Self.backend(recorder, keys: keys).client.createTrigger(
        request: Self.create(promptTemplate: "Missing {{payload.body.nope}}"), headers: [:]),
      .invalidArgument, "launch.prompt_template: unknown placeholder {{payload.body.nope}}")
    Self.expectNothingSent(recorder)
  }
}
