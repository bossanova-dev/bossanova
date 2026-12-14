import BossCrypto
import BossProto
import Connect
import Foundation
import SwiftProtobuf

/// Reads the stored records a partial note, saved-view, preference or trigger update merges over,
/// as fetched: the sealer opens them. A failed read throws; nil means the read succeeded and found
/// nothing.
public protocol SealedSettingsBases: Sendable {
  func organizationNote(organizationID: String, id: String) async throws -> Bossanova_V1_OrganizationNote?
  func savedView(id: String) async throws -> Bossanova_V1_SavedView?
  func userPreferences() async throws -> Bossanova_V1_UserPreferences?
  func trigger(id: String) async throws -> Bossanova_V1_Trigger?
}

struct CloudSealedSettingsBases: SealedSettingsBases {
  let backend: CloudBackend

  func organizationNote(organizationID: String, id: String) async throws -> Bossanova_V1_OrganizationNote? {
    var req = Bossanova_V1_GetOrganizationNoteRequest()
    req.organizationID = organizationID
    req.id = id
    let response = try backend.call(await backend.client.getOrganizationNote(request: req, headers: [:]))
    return response.hasNote ? response.note : nil
  }

  func savedView(id: String) async throws -> Bossanova_V1_SavedView? {
    try backend.call(await backend.client.listSavedViews(request: .init(), headers: [:])).views.first { $0.id == id }
  }

  func userPreferences() async throws -> Bossanova_V1_UserPreferences? {
    let response = try backend.call(await backend.client.getUserPreferences(request: .init(), headers: [:]))
    return response.hasPreferences ? response.preferences : nil
  }

  func trigger(id: String) async throws -> Bossanova_V1_Trigger? {
    var req = Bossanova_V1_GetTriggerRequest()
    req.id = id
    let response = try backend.call(await backend.client.getTrigger(request: req, headers: [:]))
    return response.hasTrigger ? response.trigger : nil
  }
}

extension SealedBodySealer {
  public static let unreadableRecordMessage = "Existing encrypted settings could not be opened before updating."
  public static let unreadableNoteMessage =
    "Existing encrypted organization note could not be opened before updating."
  public static let mismatchedNoteMessage = "Existing organization note did not match requested organization or id."
  public static let noteNotFoundMessage = "Organization note not found"
  public static let noteIDRequiredMessage = "id is required"
  public static let unreadableTriggerMessage = "Existing encrypted trigger could not be opened before updating."
  public static let mismatchedTriggerMessage = "Existing trigger did not match requested organization or id."
  public static let triggerKeyUnavailableMessage = "Organization encryption key is unavailable to encrypt triggers."
  public static let triggerNotFoundMessage = "Trigger not found"

  func sealedTrigger<M: SwiftProtobuf.Message>(_ message: M) async throws -> M {
    let organizationID: String
    switch message {
    case let request as Bossanova_V1_UpdateTriggerRequest:
      guard SealedSettings.triggerUpdateNeedsSeal(request) else { return message }
      organizationID = request.organizationID
    case let request as Bossanova_V1_CreateTriggerRequest:
      organizationID = request.organizationID
    default:
      throw Self.refusal(Self.encryptionFailedMessage)
    }
    guard !organizationID.isEmpty else { throw Self.refusal(Self.organizationUnresolvedMessage) }
    await keys.prepare()
    let (key, ref) = try await readyOrganizationKey(organizationID, unavailable: Self.triggerKeyUnavailableMessage)
    let sealed: any SwiftProtobuf.Message
    switch message {
    case let request as Bossanova_V1_CreateTriggerRequest:
      sealed = try Self.validatingTrigger { try TriggerSeal.sealCreateTriggerRequest(request, key: key, ref: ref) }
    case let request as Bossanova_V1_UpdateTriggerRequest:
      let base = try await triggerBase(organizationID: organizationID, request: request)
      sealed = try Self.validatingTrigger {
        try TriggerSeal.sealUpdateTriggerRequest(
          request, base: base, organizationID: organizationID, key: key, ref: ref)
      }
    default:
      throw Self.refusal(Self.encryptionFailedMessage)
    }
    return try Self.cast(sealed)
  }

  private func triggerBase(
    organizationID: String, request: Bossanova_V1_UpdateTriggerRequest
  ) async throws -> Bossanova_V1_Trigger {
    guard !request.id.isEmpty else {
      throw ConnectError(code: .invalidArgument, message: Self.noteIDRequiredMessage)
    }
    let fetched = try await openedBase(unreadable: Self.unreadableTriggerMessage) {
      try await $0.trigger(id: request.id)
    }
    guard let base = fetched else {
      throw ConnectError(code: .notFound, message: Self.triggerNotFoundMessage)
    }
    guard base.organizationID == organizationID, base.id == request.id else {
      throw Self.refusal(Self.mismatchedTriggerMessage)
    }
    guard !base.hasSealedBody,
      TriggerSeal.isOpenedTrigger(base) || TriggerSeal.triggerUpdateSuppliesFullBody(request, base: base)
    else { throw Self.refusal(Self.unreadableTriggerMessage) }
    return base
  }

  private static func validatingTrigger<T>(_ body: () throws -> T) throws -> T {
    do {
      return try body()
    } catch let error as TriggerValidationError {
      throw ConnectError(code: .invalidArgument, message: error.message, exception: error)
    } catch {
      throw ConnectError(code: .internalError, message: encryptionFailedMessage, exception: error)
    }
  }

  func sealedUserSettings<M: SwiftProtobuf.Message>(_ message: M) async throws -> M {
    await keys.prepare()
    let (key, ref) = try await readyUserKey()
    let sealed: any SwiftProtobuf.Message
    switch message {
    case let request as Bossanova_V1_CreateSavedViewRequest:
      sealed = try Self.encrypting { try SealedSettings.sealCreateSavedViewRequest(request: request, key: key, ref: ref) }
    case let request as Bossanova_V1_UpdateSavedViewRequest:
      let base = request.id.isEmpty ? nil : try await readableBase { try await $0.savedView(id: request.id) }
      sealed = try Self.encrypting {
        try SealedSettings.sealUpdateSavedViewRequest(request: request, base: base, key: key, ref: ref)
      }
    case let request as Bossanova_V1_UpdateUserPreferencesRequest:
      let base = try await readableBase { try await $0.userPreferences() }
      sealed = try Self.encrypting {
        try SealedSettings.sealUpdateUserPreferencesRequest(request: request, base: base, key: key, ref: ref)
      }
    default:
      throw Self.refusal(Self.encryptionFailedMessage)
    }
    return try Self.cast(sealed)
  }

  func sealedOrganizationNote<M: SwiftProtobuf.Message>(_ message: M) async throws -> M {
    await keys.prepare()
    let target = try await withOrganization(message)
    let organizationID = (target as? any OrganizationSealedRequest)?.organizationID ?? ""
    let (key, ref) = try await readyOrganizationKey(organizationID)
    let sealed: any SwiftProtobuf.Message
    switch target {
    case let request as Bossanova_V1_CreateOrganizationNoteRequest:
      let tagHashKey = request.tags.isEmpty ? nil : await noteTagKey(ref)
      sealed = try Self.encrypting {
        try SealedSettings.sealCreateOrganizationNoteRequest(request: request, key: key, ref: ref, tagHashKey: tagHashKey)
      }
    case let request as Bossanova_V1_UpdateOrganizationNoteRequest:
      let base =
        request.hasBody && request.hasTags
        ? nil : try await noteBase(organizationID: organizationID, id: request.id)
      let tags = request.hasTags ? request.tags.tags : base?.tags ?? []
      let tagHashKey = tags.isEmpty ? nil : await noteTagKey(ref)
      sealed = try Self.encrypting {
        try SealedSettings.sealUpdateOrganizationNoteRequest(
          request: request, base: base, key: key, ref: ref, tagHashKey: tagHashKey)
      }
    default:
      throw Self.refusal(Self.encryptionFailedMessage)
    }
    return try Self.cast(sealed)
  }

  private func noteTagKey(_ ref: KeyRef) async -> Data? {
    guard ref.version != 1 else { return nil }
    return await keys.key(for: KeyRef(scopeKind: ref.scopeKind, scopeID: ref.scopeID, version: 1))
  }

  private func noteBase(organizationID: String, id: String) async throws -> Bossanova_V1_OrganizationNote {
    guard !id.isEmpty else {
      throw ConnectError(code: .invalidArgument, message: Self.noteIDRequiredMessage)
    }
    let fetched = try await openedBase(unreadable: Self.unreadableNoteMessage) {
      try await $0.organizationNote(organizationID: organizationID, id: id)
    }
    guard let base = fetched else {
      throw ConnectError(code: .notFound, message: Self.noteNotFoundMessage)
    }
    guard base.organizationID == organizationID, base.id == id else {
      throw Self.refusal(Self.mismatchedNoteMessage)
    }
    guard !base.hasSealedBody else { throw Self.refusal(Self.unreadableNoteMessage) }
    return base
  }

  private func readableBase<Base: SwiftProtobuf.Message & SealedBodyCarrier>(
    _ read: (any SealedSettingsBases) async throws -> Base?
  ) async throws -> Base? {
    let base = try await openedBase(unreadable: Self.unreadableRecordMessage, read)
    if base?.hasSealedBody == true { throw Self.refusal(Self.unreadableRecordMessage) }
    return base
  }

  private func openedBase<Base: SwiftProtobuf.Message>(
    unreadable: String, _ read: (any SealedSettingsBases) async throws -> Base?
  ) async throws -> Base? {
    guard let bases else { throw Self.refusal(unreadable) }
    let fetched: Base?
    do {
      fetched = try await read(bases)
    } catch {
      throw Self.refusal(unreadable, exception: error)
    }
    guard let fetched else { return nil }
    return await open(fetched)
  }

  private static func encrypting<T>(_ body: () throws -> T) throws -> T {
    do {
      return try body()
    } catch let error as SealedSettingsError {
      switch error {
      case .invalid(let message): throw ConnectError(code: .invalidArgument, message: message, exception: error)
      case .missingNoteTagKey: throw refusal(error.message, exception: error)
      }
    } catch {
      throw ConnectError(code: .internalError, message: encryptionFailedMessage, exception: error)
    }
  }

  private static func cast<M>(_ sealed: any SwiftProtobuf.Message) throws -> M {
    guard let typed = sealed as? M else {
      throw ConnectError(code: .internalError, message: encryptionFailedMessage)
    }
    return typed
  }
}
