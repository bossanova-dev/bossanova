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

/// The content keys the sealed-body interceptor seals and opens with.
public protocol ContentKeyProvider: Sendable {
  /// Loads the first wraps. Idempotent; a failure leaves every later call to fail closed.
  func prepare() async
  func key(for ref: KeyRef) async -> Data?
  /// Every key held now; empty when this device is not, or no longer, one of the person's.
  func all() async throws -> [KeyRef: Data]
  func sealingKey(organizationID: String) async throws -> SealingKey
  func userSealingKey() async throws -> SealingKey
}

public final class EnrolledContentKeys: ContentKeyProvider {
  private struct Loading {
    var task: Task<ContentKeyStore, Error>
    var startedAt: ContinuousClock.Instant = .now
    var failedAt: ContinuousClock.Instant?
  }

  private struct Refreshing {
    var task: Task<Void, Never>
    var startedAt: ContinuousClock.Instant
    var id: UInt64
  }

  static let retryInterval: Duration = .seconds(30)
  /// How often a missing key is looked for on a device that may have just joined, whose keys come
  /// from another of the person's one by one.
  private var retryInterval: Duration {
    ContinuousClock.now - createdAt < AwaitedNames.patience ? AwaitedNames.retry : Self.retryInterval
  }
  /// How long a sealing key may rest on one roster read, as the web's roster refresh interval.
  static let defaultRosterMaxAge: Duration = .seconds(300)

  private let load: @Sendable () async throws -> ContentKeyStore
  private let rosterMaxAge: Duration
  private let createdAt = ContinuousClock.now
  private let loading = Mutex<Loading?>(nil)
  private let refreshing = Mutex<Refreshing?>(nil)

  init(
    rosterMaxAge: Duration = EnrolledContentKeys.defaultRosterMaxAge,
    load: @escaping @Sendable () async throws -> ContentKeyStore
  ) {
    self.rosterMaxAge = rosterMaxAge
    self.load = load
  }

  convenience init(backend: CloudBackend, auth: CloudAuth, environment: CloudEnvironment, deviceKeys: DeviceKeys) {
    self.init {
      guard let scope = Self.accountScope(auth.tokens) else {
        throw BackendError(.unauthenticated, "Sign in to Bossanova Cloud to load encryption keys")
      }
      guard case .verified(let roster) = try await backend.verifiedRoster(
        store: RosterStore(environment: environment), userSubject: scope)
      else { throw ContentKeyError.recipientNotActive }
      let store = ContentKeyStore(
        service: backend,
        organizations: backend.contentKeyOrganizationRosters(),
        heldScopes: FileContentKeyScopeStore(environment: environment, userScope: roster.userScope),
        roster: roster,
        deviceKeys: deviceKeys)
      try await store.refresh()
      return store
    }
  }

  static func accountScope(_ tokens: CloudTokens?) -> String? {
    guard let tokens else { return nil }
    if let subject = tokens.subject, !subject.isEmpty { return subject }
    let email = tokens.email.trimmingCharacters(in: .whitespacesAndNewlines)
    return email.isEmpty ? nil : email
  }

  func store() async throws -> ContentKeyStore {
    let task = loading.withLock { current in
      if let current, current.failedAt.map({ ContinuousClock.now - $0 < retryInterval }) ?? true {
        return current.task
      }
      let started = Task { try await load() }
      current = Loading(task: started)
      return started
    }
    do {
      return try await task.value
    } catch {
      loading.withLock { current in
        if current?.task == task, current?.failedAt == nil { current?.failedAt = .now }
      }
      throw error
    }
  }

  public func prepare() async {
    _ = try? await store()
  }

  /// A miss reloads at most once per `retryInterval`, so keys wrapped or rotated after the first
  /// load still open, without a run of unopenable rows refetching per row. The reload builds a new
  /// store from a fresh roster read and replaces the current one only when it succeeds, so a failed
  /// reload leaves the loaded keys in place. A reload that finds this device no longer active
  /// clears them instead.
  public func key(for ref: KeyRef) async -> Data? {
    guard let store = try? await store() else { return nil }
    if let key = await store.key(for: ref) { return Self.data(key) }
    await reload()
    guard let current = try? await self.store() else { return nil }
    return await current.key(for: ref).map(Self.data)
  }

  /// Reads the roster and keys afresh, so a removed device learns that it holds none.
  public func all() async throws -> [KeyRef: Data] {
    do {
      _ = try await store()
      await reload()
      return try await store().allKeys().mapValues(Self.data)
    } catch ContentKeyError.recipientNotActive {
      return [:]
    }
  }

  private func reload() async {
    let task = refreshing.withLock { current in
      if let current, ContinuousClock.now - current.startedAt < retryInterval { return current.task }
      let id = (current?.id ?? 0) &+ 1
      let started = Task { [self] in
        let reloaded: ContentKeyStore
        do {
          reloaded = try await load()
        } catch ContentKeyError.recipientNotActive {
          await dropLoadedKeys()
          return
        } catch {
          return
        }
        refreshing.withLock { latest in
          guard latest?.id == id else { return }
          loading.withLock { $0 = Loading(task: Task { reloaded }) }
        }
      }
      current = Refreshing(task: started, startedAt: .now, id: id)
      return started
    }
    await task.value
  }

  private func dropLoadedKeys() async {
    let previous = loading.withLock { current in
      defer { current = nil }
      return current?.task
    }
    guard let previous, let store = try? await previous.value else { return }
    await store.clear()
  }

  public func sealingKey(organizationID: String) async throws -> SealingKey {
    try await sealingStore().sealingKey(organizationID: organizationID)
  }

  public func userSealingKey() async throws -> SealingKey {
    try await sealingStore().userSealingKey()
  }

  /// Seals with a store whose roster read is at most `rosterMaxAge` old, so a device revoked
  /// since then is seen before its key is reused. The re-read is the miss reload: it keeps the
  /// loaded keys when it fails and drops them when this device is no longer active.
  private func sealingStore() async throws -> ContentKeyStore {
    let store = try await store()
    let age = loading.withLock { $0.map { ContinuousClock.now - $0.startedAt } }
    guard let age, age >= rosterMaxAge else { return store }
    await reload()
    return try await self.store()
  }

  static func data(_ key: SymmetricKey) -> Data {
    key.withUnsafeBytes { Data($0) }
  }
}

protocol SealedBodyCarrier {
  var hasSealedBody: Bool { get }
  var sealedBody: Bossanova_V1_SealedBody { get }
}

protocol OrganizationSealedRequest: SealedBodyCarrier {
  var organizationID: String { get set }
}

protocol SessionRoutedRequest {
  var sessionID: String { get }
}

extension Bossanova_V1_ProxySendChatMessageRequest: OrganizationSealedRequest, SessionRoutedRequest {}
extension Bossanova_V1_ProxyAnswerChatQuestionRequest: OrganizationSealedRequest, SessionRoutedRequest {}
extension Bossanova_V1_ProxyAnswerHumanTaskRequest: OrganizationSealedRequest, SessionRoutedRequest {}
extension Bossanova_V1_ProxyCreateSessionRequest: OrganizationSealedRequest {}
extension Bossanova_V1_ProxyCreateCronJobRequest: OrganizationSealedRequest {}
extension Bossanova_V1_ProxyUpdateCronJobRequest: OrganizationSealedRequest {}
extension Bossanova_V1_ProxyAddAgentAccountRequest: SealedBodyCarrier {}
extension Bossanova_V1_ProxyUpdateAgentAccountRequest: SealedBodyCarrier {}
extension Bossanova_V1_ProxySaveAgentRequest: SealedBodyCarrier {}
extension Bossanova_V1_ProxyGetChatTranscriptResponse: SealedBodyCarrier {}
extension Bossanova_V1_GetChatTranscriptResponse: SealedBodyCarrier {}
extension Bossanova_V1_CreateOrganizationNoteRequest: OrganizationSealedRequest, SessionRoutedRequest {}
extension Bossanova_V1_UpdateOrganizationNoteRequest: OrganizationSealedRequest {}
extension Bossanova_V1_CreateSavedViewRequest: SealedBodyCarrier {}
extension Bossanova_V1_UpdateSavedViewRequest: SealedBodyCarrier {}
extension Bossanova_V1_UpdateUserPreferencesRequest: SealedBodyCarrier {}
extension Bossanova_V1_CreateTriggerRequest: SealedBodyCarrier {}
extension Bossanova_V1_UpdateTriggerRequest: SealedBodyCarrier {}
extension Bossanova_V1_OrganizationNote: SealedBodyCarrier {}
extension Bossanova_V1_SavedView: SealedBodyCarrier {}
extension Bossanova_V1_UserPreferences: SealedBodyCarrier {}

public final class SealedBodySealer: Sendable {
  public typealias SessionOrganizationLookup = @Sendable (_ sessionID: String) async throws -> String?

  public static let rotationPendingMessage =
    "Encryption key rotation is pending for this organization; an admin device needs to come online."
  public static let organizationUnresolvedMessage = "Could not determine the organization to encrypt this request."
  public static let userKeyUnavailableMessage = "User encryption key is unavailable to encrypt this request."
  public static let unsealedStreamInputMessage = "This request was not encrypted before it was sent."

  enum Route: Sendable, Equatable {
    case envelope, organizationNote, userSettings, trigger
  }

  static let routes: [String: Route] = [
    Bossanova_V1_ProxySendChatMessageRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxyAnswerChatQuestionRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxyAnswerHumanTaskRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxyCreateSessionRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxyCreateCronJobRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxyUpdateCronJobRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxyAddAgentAccountRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxyUpdateAgentAccountRequest.protoMessageName: .envelope,
    Bossanova_V1_ProxySaveAgentRequest.protoMessageName: .envelope,
    Bossanova_V1_CreateOrganizationNoteRequest.protoMessageName: .organizationNote,
    Bossanova_V1_UpdateOrganizationNoteRequest.protoMessageName: .organizationNote,
    Bossanova_V1_CreateSavedViewRequest.protoMessageName: .userSettings,
    Bossanova_V1_UpdateSavedViewRequest.protoMessageName: .userSettings,
    Bossanova_V1_UpdateUserPreferencesRequest.protoMessageName: .userSettings,
    Bossanova_V1_CreateTriggerRequest.protoMessageName: .trigger,
    Bossanova_V1_UpdateTriggerRequest.protoMessageName: .trigger,
  ]

  static let relayedTypes: [String: any SwiftProtobuf.Message.Type] = [
    Bossanova_V1_ProxyGetChatTranscriptResponse.protoMessageName: Bossanova_V1_GetChatTranscriptResponse.self
  ]

  let keys: any ContentKeyProvider
  let bases: (any SealedSettingsBases)?
  private let sessionOrganization: SessionOrganizationLookup
  private let sessionOrganizations = Mutex<[String: String]>([:])

  /// `bases` reads the records a partial settings or note update merges over; without it such an
  /// update is refused rather than sent with the fields it leaves out wiped.
  public init(
    keys: any ContentKeyProvider,
    bases: (any SealedSettingsBases)? = nil,
    sessionOrganization: @escaping SessionOrganizationLookup
  ) {
    self.keys = keys
    self.bases = bases
    self.sessionOrganization = sessionOrganization
  }

  static func seals<M: SwiftProtobuf.Message>(_ type: M.Type) -> Bool {
    routes[M.protoMessageName] != nil
  }

  static func refusal(_ message: String, exception: Error? = nil) -> ConnectError {
    ConnectError(code: .failedPrecondition, message: message, exception: exception)
  }

  /// Seals an in-scope root that carries no `sealed_body` yet; returns anything else unchanged.
  /// Throws a `failedPrecondition` `ConnectError` instead of ever returning plaintext.
  public func seal<M: SwiftProtobuf.Message>(_ message: M) async throws -> M {
    guard let route = Self.routes[M.protoMessageName], let carrier = message as? any SealedBodyCarrier,
      !carrier.hasSealedBody
    else {
      return message
    }
    switch route {
    case .trigger: return try await sealedTrigger(message)
    case .userSettings: return try await sealedUserSettings(message)
    case .organizationNote: return try await sealedOrganizationNote(message)
    case .envelope: break
    }
    await keys.prepare()
    if SealedEnvelope.sealScope(for: M.protoMessageName) == .user {
      let (key, ref) = try await readyUserKey()
      return try Self.sealed(message, key: key, ref: ref)
    }
    let target = try await withOrganization(message)
    let organizationID = (target as? any OrganizationSealedRequest)?.organizationID ?? ""
    let (key, ref) = try await readyOrganizationKey(organizationID)
    return try Self.sealed(target, key: key, ref: ref)
  }

  func readyUserKey() async throws -> (key: Data, ref: KeyRef) {
    let key: SealingKey
    do {
      key = try await keys.userSealingKey()
    } catch {
      let message = isUnknownRosterEntryKind(error) ? error.localizedDescription : Self.userKeyUnavailableMessage
      throw Self.refusal(message, exception: error)
    }
    return try Self.ready(key)
  }

  func readyOrganizationKey(_ organizationID: String, unavailable: String? = nil) async throws -> (
    key: Data, ref: KeyRef
  ) {
    let key: SealingKey
    do {
      key = try await keys.sealingKey(organizationID: organizationID)
    } catch let error as ConnectError {
      throw error
    } catch {
      let message =
        isUnknownRosterEntryKind(error)
        ? error.localizedDescription
        : unavailable ?? (error as? BackendError)?.message ?? error.localizedDescription
      throw Self.refusal(message, exception: error)
    }
    return try Self.ready(key)
  }

  private static func ready(_ key: SealingKey) throws -> (key: Data, ref: KeyRef) {
    guard case .ready(let symmetric, let ref) = key else {
      throw refusal(rotationPendingMessage)
    }
    return (EnrolledContentKeys.data(symmetric), ref)
  }

  func withOrganization<M: SwiftProtobuf.Message>(_ message: M) async throws -> M {
    guard var request = message as? any OrganizationSealedRequest else {
      throw Self.refusal(Self.organizationUnresolvedMessage)
    }
    if !request.organizationID.isEmpty { return message }
    let sessionID = (message as? any SessionRoutedRequest)?.sessionID ?? ""
    guard !sessionID.isEmpty else { throw Self.refusal(Self.organizationUnresolvedMessage) }
    var organizationID = sessionOrganizations.withLock { $0[sessionID] } ?? ""
    if organizationID.isEmpty {
      do {
        organizationID = try await sessionOrganization(sessionID) ?? ""
      } catch {
        throw Self.refusal(Self.organizationUnresolvedMessage, exception: error)
      }
      guard !organizationID.isEmpty else { throw Self.refusal(Self.organizationUnresolvedMessage) }
      sessionOrganizations.withLock { $0[sessionID] = organizationID }
    }
    request.organizationID = organizationID
    guard let resolved = request as? M else { throw Self.refusal(Self.organizationUnresolvedMessage) }
    return resolved
  }

  static let encryptionFailedMessage = "Could not encrypt this request."

  private static func sealed<M: SwiftProtobuf.Message>(_ message: M, key: Data, ref: KeyRef) throws -> M {
    do {
      return try message.sealed(key: key, ref: ref)
    } catch {
      throw ConnectError(code: .internalError, message: encryptionFailedMessage, exception: error)
    }
  }

  /// Opens every sealed root in `message`, resolving the refs it names from the key provider first.
  /// A root whose key is missing stays sealed, as part 1's opener leaves it.
  public func open<M: SwiftProtobuf.Message>(_ message: M) async -> M {
    var resolved: [KeyRef: Data] = [:]
    var tried: Set<KeyRef> = []
    while true {
      var missing: [KeyRef] = []
      let opened = Self.opened(message) { ref in
        if let key = resolved[ref] { return key }
        if !tried.contains(ref) { missing.append(ref) }
        return nil
      }
      if missing.isEmpty { return opened }
      for ref in missing where tried.insert(ref).inserted {
        if let key = await keys.key(for: ref) { resolved[ref] = key }
      }
    }
  }

  /// A failed command says why in a sealed detail, because the relay's own message can only say
  /// that it failed. Puts the reason in the message where this device holds the key, as the web's
  /// `openSealedCommandError` does.
  func open(_ error: ConnectError) async -> ConnectError {
    let sealed: [Bossanova_V1_SealedCommandError] = error.unpackedDetails()
    for detail in sealed where detail.hasSealedBody {
      var reason = await open(detail).error
      if error.code == .notFound, reason.hasPrefix("not found: ") { reason.removeFirst("not found: ".count) }
      guard !reason.isEmpty else { continue }
      return ConnectError(
        code: error.code, message: reason, exception: error.exception, details: error.details, metadata: error.metadata)
    }
    return error
  }

  static func opened<M: SwiftProtobuf.Message>(_ message: M, lookup: (KeyRef) -> Data?) -> M {
    if let relayed = relayedTypes[M.protoMessageName],
      let carrier = message as? any SealedBodyCarrier,
      carrier.hasSealedBody,
      carrier.sealedBody.sealedType == relayed.protoMessageName,
      let bytes = try? message.serializedData(),
      let openedBytes = relayOpened(relayed, bytes: bytes, lookup: lookup),
      let opened = try? M(serializedBytes: openedBytes)
    {
      return opened
    }
    return message.openedSealed(lookup: lookup)
  }

  private static func relayOpened<Inner: SwiftProtobuf.Message>(
    _ type: Inner.Type, bytes: Data, lookup: (KeyRef) -> Data?
  ) -> Data? {
    guard let inner = try? Inner(serializedBytes: bytes) else { return nil }
    return try? inner.openedSealed(lookup: lookup).serializedData()
  }
}

public final class SealedBodyInterceptor: UnaryInterceptor, StreamInterceptor, Sendable {
  private struct StreamState {
    var refusal: ConnectError?
    var tail: Task<Void, Never>?
  }

  let sealer: SealedBodySealer
  private let state = Mutex(StreamState())

  public init(_ sealer: SealedBodySealer) {
    self.sealer = sealer
  }

  public static func factory(_ sealer: SealedBodySealer) -> InterceptorFactory {
    InterceptorFactory { _ in SealedBodyInterceptor(sealer) }
  }

  @Sendable
  public func handleUnaryRequest<Message: ProtobufMessage>(
    _ request: HTTPRequest<Message>,
    proceed: @escaping @Sendable (Result<HTTPRequest<Message>, ConnectError>) -> Void
  ) {
    guard SealedBodySealer.seals(Message.self) else {
      proceed(.success(request))
      return
    }
    let sealer = self.sealer
    Task {
      do {
        let sealed = try await sealer.seal(request.message)
        proceed(
          .success(
            HTTPRequest(
              url: request.url, headers: request.headers, message: sealed, method: request.method,
              trailers: request.trailers, idempotencyLevel: request.idempotencyLevel)))
      } catch let error as ConnectError {
        proceed(.failure(error))
      } catch {
        proceed(.failure(ConnectError(code: .internalError, message: error.localizedDescription, exception: error)))
      }
    }
  }

  @Sendable
  public func handleUnaryResponse<Message: ProtobufMessage>(
    _ response: ResponseMessage<Message>,
    proceed: @escaping @Sendable (ResponseMessage<Message>) -> Void
  ) {
    let sealer = self.sealer
    Task {
      let result: Result<Message, ConnectError>
      switch response.result {
      case .success(let message): result = .success(await sealer.open(message))
      case .failure(let error): result = .failure(await sealer.open(error))
      }
      proceed(ResponseMessage(code: response.code, headers: response.headers, result: result, trailers: response.trailers))
    }
  }

  @Sendable
  public func handleStreamStart(
    _ request: HTTPRequest<Void>,
    proceed: @escaping @Sendable (Result<HTTPRequest<Void>, ConnectError>) -> Void
  ) {
    let keys = sealer.keys
    Task {
      await keys.prepare()
      proceed(.success(request))
    }
  }

  /// A backstop only: callers seal stream roots before the stream opens. connect-swift's input hook
  /// cannot fail or wait, so an unsealed in-scope root is replaced by an empty message, never
  /// sent as plaintext, and the stream ends with the refusal.
  @Sendable
  public func handleStreamInput<Message: ProtobufMessage>(
    _ input: Message,
    proceed: @escaping @Sendable (Message) -> Void
  ) {
    guard SealedBodySealer.seals(Message.self), (input as? any SealedBodyCarrier)?.hasSealedBody != true else {
      proceed(input)
      return
    }
    state.withLock { $0.refusal = SealedBodySealer.refusal(SealedBodySealer.unsealedStreamInputMessage) }
    proceed(Message())
  }

  @Sendable
  public func handleStreamResult<Message: ProtobufMessage>(
    _ result: StreamResult<Message>,
    proceed: @escaping @Sendable (StreamResult<Message>) -> Void
  ) {
    state.withLock { state in
      let previous = state.tail
      state.tail = Task {
        await previous?.value
        if let next = await self.intercepted(result) { proceed(next) }
      }
    }
  }

  private func intercepted<Message: ProtobufMessage>(_ result: StreamResult<Message>) async -> StreamResult<Message>? {
    if let refusal = state.withLock({ $0.refusal }) {
      switch result {
      case .message: return nil
      case .complete(_, _, let trailers): return .complete(code: refusal.code, error: refusal, trailers: trailers)
      case .headers: return result
      }
    }
    guard case .message(let message) = result else { return result }
    return .message(await sealer.open(message))
  }
}
