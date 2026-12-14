import BossCrypto
import BossProto
import Foundation
import SwiftProtobuf

public enum SealedSettingsError: Error, Equatable, Sendable {
  case invalid(String)
  case missingNoteTagKey

  public static let missingNoteTagKeyMessage = "Organization v1 content key is unavailable to hash note tags."

  public var message: String {
    switch self {
    case .invalid(let message): message
    case .missingNoteTagKey: Self.missingNoteTagKeyMessage
    }
  }
}

/// The dedicated sealers for the request roots the generic envelope split refuses: organization
/// notes, saved views and preferences. Each builds a carrier message (`OrganizationNote`,
/// `SavedView`, `UserPreferences`), seals it and copies its `sealedBody` into a fresh request,
/// as the web's `sealedEnvelope.ts` does. No I/O: bases are read by the caller.
public enum SealedSettings {
  public static let noteTagHashPurpose = "organization-note-tag v1"
  static let noteMaxBodyBytes = 64 * 1024
  static let noteMaxTagBytes = 64
  static let noteMaxTags = 32

  static func precedesByUTF8(_ lhs: String, _ rhs: String) -> Bool {
    lhs.utf8.lexicographicallyPrecedes(rhs.utf8)
  }

  static func validateNoteBody(_ body: String) throws {
    if body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
      throw SealedSettingsError.invalid("body must not be empty")
    }
    if body.utf8.count > noteMaxBodyBytes {
      throw SealedSettingsError.invalid("body exceeds \(noteMaxBodyBytes) bytes")
    }
  }

  /// Trims, lowercases with the full Unicode case mapping, de-duplicates by UTF-8 bytes (so NFC
  /// and NFD spellings stay apart, as on the web) and sorts by UTF-8 bytes.
  public static func normalizeNoteTags(_ tags: [String]) throws -> [String] {
    var result: [String] = []
    var seen: Set<[UInt8]> = []
    for raw in tags {
      let tag = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
      if tag.isEmpty {
        throw SealedSettingsError.invalid("invalid note tag: tag must not be empty")
      }
      if tag.utf8.count > noteMaxTagBytes {
        throw SealedSettingsError.invalid("invalid note tag: tag \"\(tag)\" exceeds \(noteMaxTagBytes) bytes")
      }
      if seen.insert(Array(tag.utf8)).inserted {
        result.append(tag)
      }
    }
    if result.count > noteMaxTags {
      throw SealedSettingsError.invalid("invalid note tag: \(result.count) tags exceeds the limit of \(noteMaxTags)")
    }
    return result.sorted(by: precedesByUTF8)
  }

  static func hashNormalizedNoteTags(_ tags: [String], key: Data, ref: KeyRef, tagHashKey: Data?) throws -> [String] {
    if tags.isEmpty { return [] }
    guard let hashKey = tagHashKey ?? (ref.version == 1 ? key : nil) else {
      throw SealedSettingsError.missingNoteTagKey
    }
    let hashes = try tags.map { try ContentSeal.keyedHash(key: hashKey, purpose: noteTagHashPurpose, value: $0) }
    return Set(hashes).sorted(by: precedesByUTF8)
  }

  private static func sealedBody<M: SwiftProtobuf.Message & SealedBodyCarrier>(
    _ carrier: M, key: Data, ref: KeyRef, salt: Data?, idempotencyKey: String? = nil
  ) throws -> Bossanova_V1_SealedBody {
    try carrier.sealed(key: key, ref: ref, salt: salt, idempotencyKey: idempotencyKey).sealedBody
  }

  private static func noteCarrier(organizationID: String, body: String, tags: [String]) -> Bossanova_V1_OrganizationNote {
    var note = Bossanova_V1_OrganizationNote()
    note.organizationID = organizationID
    note.body = body
    note.tags = tags
    return note
  }

  /// Seals a note create. The seal is deterministic on the trimmed idempotency key, so a retry
  /// with the same key and content sends the same bytes.
  public static func sealCreateOrganizationNoteRequest(
    request: Bossanova_V1_CreateOrganizationNoteRequest,
    key: Data,
    ref: KeyRef,
    tagHashKey: Data? = nil,
    salt: Data? = nil
  ) throws -> Bossanova_V1_CreateOrganizationNoteRequest {
    try validateNoteBody(request.body)
    let tags = try normalizeNoteTags(request.tags)
    let idempotencyKey = request.idempotencyKey.trimmingCharacters(in: .whitespacesAndNewlines)
    let sealed = try sealedBody(
      noteCarrier(organizationID: request.organizationID, body: request.body, tags: tags),
      key: key, ref: ref, salt: salt, idempotencyKey: idempotencyKey.isEmpty ? nil : idempotencyKey)
    var out = Bossanova_V1_CreateOrganizationNoteRequest()
    out.organizationID = request.organizationID
    if request.hasRepoOriginURL { out.repoOriginURL = request.repoOriginURL }
    if request.hasSessionID { out.sessionID = request.sessionID }
    if request.hasChatID { out.chatID = request.chatID }
    if request.hasIdempotencyKey { out.idempotencyKey = request.idempotencyKey }
    out.sealedBody = sealed
    out.tagHashes = try hashNormalizedNoteTags(tags, key: key, ref: ref, tagHashKey: tagHashKey)
    return out
  }

  /// Seals a note update: the body and tags the request leaves unset come from `base`.
  public static func sealUpdateOrganizationNoteRequest(
    request: Bossanova_V1_UpdateOrganizationNoteRequest,
    base: Bossanova_V1_OrganizationNote?,
    key: Data,
    ref: KeyRef,
    tagHashKey: Data? = nil,
    salt: Data? = nil
  ) throws -> Bossanova_V1_UpdateOrganizationNoteRequest {
    let body = request.hasBody ? request.body : base?.body ?? ""
    try validateNoteBody(body)
    let tags = try normalizeNoteTags(request.hasTags ? request.tags.tags : base?.tags ?? [])
    let sealed = try sealedBody(
      noteCarrier(organizationID: request.organizationID, body: body, tags: tags), key: key, ref: ref, salt: salt)
    var out = Bossanova_V1_UpdateOrganizationNoteRequest()
    out.organizationID = request.organizationID
    out.id = request.id
    out.sealedBody = sealed
    out.tagHashes = try hashNormalizedNoteTags(tags, key: key, ref: ref, tagHashKey: tagHashKey)
    return out
  }

  /// The saved view an update leaves behind: each field the request sets replaces `base`'s.
  public static func mergeSavedViewPatch(
    request: Bossanova_V1_UpdateSavedViewRequest, base: Bossanova_V1_SavedView?
  ) -> Bossanova_V1_SavedView {
    var merged = base ?? Bossanova_V1_SavedView()
    if request.hasName { merged.name = request.name }
    if request.hasDescription_p { merged.description_p = request.description_p }
    if request.hasFilter { merged.filter = request.filter }
    if request.hasDisplay { merged.display = request.display }
    return merged
  }

  public static func sealCreateSavedViewRequest(
    request: Bossanova_V1_CreateSavedViewRequest, key: Data, ref: KeyRef, salt: Data? = nil
  ) throws -> Bossanova_V1_CreateSavedViewRequest {
    var view = Bossanova_V1_SavedView()
    view.name = request.name
    view.description_p = request.description_p
    if request.hasFilter { view.filter = request.filter }
    if request.hasDisplay { view.display = request.display }
    var out = Bossanova_V1_CreateSavedViewRequest()
    out.sealedBody = try sealedBody(view, key: key, ref: ref, salt: salt)
    return out
  }

  public static func sealUpdateSavedViewRequest(
    request: Bossanova_V1_UpdateSavedViewRequest,
    base: Bossanova_V1_SavedView?,
    key: Data,
    ref: KeyRef,
    salt: Data? = nil
  ) throws -> Bossanova_V1_UpdateSavedViewRequest {
    var out = Bossanova_V1_UpdateSavedViewRequest()
    out.id = request.id
    out.sealedBody = try sealedBody(mergeSavedViewPatch(request: request, base: base), key: key, ref: ref, salt: salt)
    return out
  }

  /// The preferences an update leaves behind: each field the request sets replaces `base`'s.
  public static func mergeUserPreferencesPatch(
    request: Bossanova_V1_UpdateUserPreferencesRequest, base: Bossanova_V1_UserPreferences?
  ) -> Bossanova_V1_UserPreferences {
    var merged = base ?? Bossanova_V1_UserPreferences()
    if request.hasTheme { merged.theme = request.theme }
    if request.hasSessionOpenTarget { merged.sessionOpenTarget = request.sessionOpenTarget }
    if request.hasSessionsLayout { merged.sessionsLayout = request.sessionsLayout }
    if request.hasIsIdleShown { merged.isIdleShown = request.isIdleShown }
    if request.hasPinnedActions { merged.pinnedActions = request.pinnedActions.actions }
    if request.hasIsNotifyAllOrgs { merged.isNotifyAllOrgs = request.isNotifyAllOrgs }
    if request.hasSessionsDisplay { merged.sessionsDisplay = request.sessionsDisplay }
    if request.hasDefaultSessionsDisplay { merged.defaultSessionsDisplay = request.defaultSessionsDisplay }
    return merged
  }

  public static func sealUpdateUserPreferencesRequest(
    request: Bossanova_V1_UpdateUserPreferencesRequest,
    base: Bossanova_V1_UserPreferences?,
    key: Data,
    ref: KeyRef,
    salt: Data? = nil
  ) throws -> Bossanova_V1_UpdateUserPreferencesRequest {
    var out = Bossanova_V1_UpdateUserPreferencesRequest()
    out.sealedBody = try sealedBody(
      mergeUserPreferencesPatch(request: request, base: base), key: key, ref: ref, salt: salt)
    return out
  }

  public static func triggerUpdateNeedsSeal(_ request: Bossanova_V1_UpdateTriggerRequest) -> Bool {
    if request.hasName || request.hasGate || request.shouldClearGate || !request.payloadFields.isEmpty
      || request.shouldClearPayloadFields
    {
      return true
    }
    return request.hasLaunch && (!request.launch.promptTemplate.isEmpty || !request.launch.skillName.isEmpty)
  }
}
