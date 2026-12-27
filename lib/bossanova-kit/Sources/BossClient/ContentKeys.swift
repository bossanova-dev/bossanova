import BossCore
import BossCrypto
import BossProto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Synchronization

/// Result of resolving which content key seals requests for a scope.
///
/// There is no plaintext-allowed legacy state: when no verified, unrevoked content key is
/// available, callers fail closed on `.rotationPending`.
public enum SealingKey: Sendable, Equatable {
  case ready(key: SymmetricKey, ref: KeyRef)
  case rotationPending
}

/// Errors thrown by `ContentKeyStore` when fetching, validating, or updating content keys.
public enum ContentKeyError: Error, Equatable, Sendable {
  case recipientNotActive
  case repeatedPageToken
  case invalidWrap
  case otherUser
  case unauthorizedSigner
  case conflictingWraps
  case accountChanged
}

/// Scope filter passed to `ContentKeyService.contentKeyWraps`.
public struct ContentKeyScopeFilter: Equatable, Hashable, Sendable {
  public var scopeKind: ContentKeyScopeKind
  public var scopeID: String

  public init(scopeKind: ContentKeyScopeKind, scopeID: String) {
    self.scopeKind = scopeKind
    self.scopeID = scopeID
  }
}

/// Network operations consumed by `ContentKeyStore`.
public protocol ContentKeyService: Sendable {
  func contentKeyWraps(
    recipientDeviceID: String,
    scope: ContentKeyScopeFilter?,
    pageToken: String
  ) async throws -> (wraps: [Bossanova_V1_ContentKeyWrap], nextPageToken: String)

  func contentKeyRotationState(
    organizationID: String
  ) async throws -> (latestVersion: UInt32, isRotationDue: Bool)

  func organizations() async throws -> [Organization]
}

/// Organization roster verification and pin queries consumed by `ContentKeyStore`.
public protocol ContentKeyOrganizationRosters: Sendable {
  func verifiedState(
    organizationID: String,
    roster: VerifiedRoster
  ) async throws -> VerifiedOrganizationRoster

  func hasPinnedHead(
    organizationID: String,
    userScope: String
  ) async throws -> Bool
}

/// Identifies a content-key scope once held by a given user account on this device.
public struct HeldScope: Equatable, Hashable, Sendable, Codable {
  public var userScope: String
  public var scopeKind: ContentKeyScopeKind
  public var scopeID: String

  public init(userScope: String, scopeKind: ContentKeyScopeKind, scopeID: String) {
    self.userScope = userScope
    self.scopeKind = scopeKind
    self.scopeID = scopeID
  }
}

/// Durable record of content-key scopes this device has held, preventing downgrade after sign-out
/// or wrap omission.
public protocol ContentKeyScopeStore: Sendable {
  func contains(_ scope: HeldScope) throws -> Bool
  func insert(_ scopes: Set<HeldScope>) throws
}

/// File-backed `ContentKeyScopeStore` that stores a deterministic sorted JSON set of held scopes
/// atomically under a mutex. Files are intentionally kept across sign-out.
public final class FileContentKeyScopeStore: ContentKeyScopeStore, Sendable {
  public static var defaultDirectory: URL {
    FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("Bossanova", isDirectory: true)
      .appendingPathComponent("content-keys", isDirectory: true)
  }

  public static func defaultFileURL(environment: CloudEnvironment, userScope: String) -> URL {
    let filename = "\(safePathComponent(environment.name))-\(safePathComponent(userScope)).json"
    return defaultDirectory.appendingPathComponent(filename, isDirectory: false)
  }

  public let fileURL: URL
  private let lock = Mutex(())

  public init(fileURL: URL) {
    self.fileURL = fileURL
  }

  public init(environment: CloudEnvironment, userScope: String) {
    self.fileURL = Self.defaultFileURL(environment: environment, userScope: userScope)
  }

  public func contains(_ scope: HeldScope) throws -> Bool {
    try lock.withLock { _ in
      guard let existing = try Self.readScopes(at: fileURL) else {
        return false
      }
      return existing.contains(scope)
    }
  }

  public func insert(_ scopes: Set<HeldScope>) throws {
    guard !scopes.isEmpty else {
      return
    }
    try lock.withLock { _ in
      let existing = try Self.readScopes(at: fileURL)
      let current = existing ?? []
      let merged = current.union(scopes)
      if existing != nil && merged == current {
        return
      }
      let sorted = merged.sorted { lhs, rhs in
        if lhs.userScope != rhs.userScope {
          return lhs.userScope < rhs.userScope
        }
        if lhs.scopeKind.rawValue != rhs.scopeKind.rawValue {
          return lhs.scopeKind.rawValue < rhs.scopeKind.rawValue
        }
        return lhs.scopeID < rhs.scopeID
      }
      let encoder = JSONEncoder()
      encoder.outputFormatting = [.sortedKeys]
      let encoded = try encoder.encode(sorted)
      try FileManager.default.createDirectory(
        at: fileURL.deletingLastPathComponent(),
        withIntermediateDirectories: true
      )
      try encoded.write(to: fileURL, options: .atomic)
    }
  }

  private static func readScopes(at url: URL) throws -> Set<HeldScope>? {
    let raw: Data
    do {
      raw = try Data(contentsOf: url)
    } catch let error as NSError
      where (error.domain == NSCocoaErrorDomain && error.code == NSFileReadNoSuchFileError)
      || (error.domain == NSPOSIXErrorDomain && error.code == Int(ENOENT))
    {
      return nil
    }
    let decoded = try JSONDecoder().decode([HeldScope].self, from: raw)
    return Set(decoded)
  }

  private static func safePathComponent(_ value: String) -> String {
    let digest = SHA256.hash(data: Data(value.utf8))
    return digest.map { String(format: "%02x", $0) }.joined()
  }
}

/// In-memory `ContentKeyScopeStore` for tests and previews.
public final class MemoryContentKeyScopeStore: ContentKeyScopeStore, Sendable {
  private let scopes: Mutex<Set<HeldScope>>

  public init(_ initial: Set<HeldScope> = []) {
    self.scopes = Mutex(initial)
  }

  public func contains(_ scope: HeldScope) throws -> Bool {
    scopes.withLock { $0.contains(scope) }
  }

  public func insert(_ newScopes: Set<HeldScope>) throws {
    scopes.withLock { $0.formUnion(newScopes) }
  }
}

/// Multi-organization `ContentKeyOrganizationRosters` adapter backed by `CloudBackend`.
///
/// Delegates each organization to an org-scoped `OrganizationRosterReader` while sharing one
/// `OrgRosterPinStore` across organizations.
public struct CloudOrganizationRosters: ContentKeyOrganizationRosters, Sendable {
  private let backend: CloudBackend
  private let pins: any OrgRosterPinStore
  private let directory: URL

  public init(
    backend: CloudBackend,
    pins: (any OrgRosterPinStore)? = nil,
    directory: URL = FileOrgRosterPinStore.defaultDirectory
  ) {
    self.backend = backend
    self.pins =
      pins
      ?? FileOrgRosterPinStore(
        directory: directory,
        environmentName: backend.contentKeyEnvironmentName
      )
    self.directory = directory
  }

  public func verifiedState(
    organizationID: String,
    roster: VerifiedRoster
  ) async throws -> VerifiedOrganizationRoster {
    try await backend
      .organizationRosterReader(organizationID: organizationID, pins: pins, directory: directory)
      .verifiedState(organizationID: organizationID, roster: roster)
  }

  public func hasPinnedHead(organizationID: String, userScope: String) async throws -> Bool {
    try await pins.load(
      OrganizationRosterReader.pinKey(ownUserScope: userScope, organizationID: organizationID)
    ) != nil
  }
}

extension CloudBackend: ContentKeyService {
  var contentKeyEnvironmentName: String {
    if orchestrator == CloudEnvironment.production.orchestratorURL {
      return CloudEnvironment.production.name
    }
    if orchestrator == CloudEnvironment.staging.orchestratorURL {
      return CloudEnvironment.staging.name
    }
    return orchestrator.absoluteString
  }

  public func contentKeyWraps(
    recipientDeviceID: String,
    scope: ContentKeyScopeFilter?,
    pageToken: String
  ) async throws -> (wraps: [Bossanova_V1_ContentKeyWrap], nextPageToken: String) {
    var req = Bossanova_V1_ListContentKeyWrapsRequest()
    req.recipientDeviceID = recipientDeviceID
    if let scope {
      req.scopeKind =
        Bossanova_V1_ContentKeyScope(rawValue: Int(scope.scopeKind.rawValue)) ?? .unspecified
      req.scopeID = scope.scopeID
    }
    req.pageToken = pageToken
    let response = try call(await client.listContentKeyWraps(request: req, headers: [:]))
    return (wraps: response.wraps, nextPageToken: response.nextPageToken)
  }

  public func contentKeyRotationState(
    organizationID: String
  ) async throws -> (latestVersion: UInt32, isRotationDue: Bool) {
    var req = Bossanova_V1_GetContentKeyRotationStateRequest()
    req.organizationID = organizationID
    let response = try call(await client.getContentKeyRotationState(request: req, headers: [:]))
    return (latestVersion: response.latestKeyVersion, isRotationDue: response.isRotationDue)
  }

  /// Creates a multi-organization `ContentKeyOrganizationRosters` adapter backed by this client.
  public func contentKeyOrganizationRosters(
    pins: (any OrgRosterPinStore)? = nil,
    directory: URL = FileOrgRosterPinStore.defaultDirectory
  ) -> CloudOrganizationRosters {
    CloudOrganizationRosters(backend: self, pins: pins, directory: directory)
  }
}

extension OrganizationRosterReader: ContentKeyOrganizationRosters {
  public func verifiedState(
    organizationID: String,
    roster: VerifiedRoster
  ) async throws -> VerifiedOrganizationRoster {
    try await state(own: roster, organizationID: organizationID)
  }

  public func hasPinnedHead(organizationID: String, userScope: String) async throws -> Bool {
    try await pins.load(Self.pinKey(ownUserScope: userScope, organizationID: organizationID)) != nil
  }
}

/// Fetches, unwraps, caches, and validates content keys for one enrolled device.
public actor ContentKeyStore {
  private enum OrganizationKind {
    case personal
    case team
    case unknown
  }

  private static let signingKeySize = 32

  private let service: any ContentKeyService
  private let organizations: any ContentKeyOrganizationRosters
  private let heldScopesStore: any ContentKeyScopeStore
  private let initialRoster: VerifiedRoster
  private let recipientDeviceID: String
  private let recipientKey: Curve25519.KeyAgreement.PrivateKey

  private var generation: UInt64 = 0
  private var roster: VerifiedRoster?
  private var keys: [KeyRef: SymmetricKey] = [:]
  private var orgRosters: [String: VerifiedOrganizationRoster] = [:]
  private var organizationClassifications: [String: Bool] = [:]
  private var personalOrganizationID: String?
  private var heldScopesCache: Set<HeldScope> = []
  private var refreshingTask: Task<Void, Error>?
  private var refreshingGeneration: UInt64?

  public init(
    service: any ContentKeyService,
    organizations: any ContentKeyOrganizationRosters,
    heldScopes: any ContentKeyScopeStore,
    roster: VerifiedRoster,
    recipientDeviceID: String,
    recipientKey: Curve25519.KeyAgreement.PrivateKey
  ) {
    self.service = service
    self.organizations = organizations
    self.heldScopesStore = heldScopes
    self.initialRoster = roster
    self.roster = roster
    self.recipientDeviceID = recipientDeviceID
    self.recipientKey = recipientKey
  }

  public init(
    service: any ContentKeyService,
    organizations: any ContentKeyOrganizationRosters,
    heldScopes: any ContentKeyScopeStore,
    roster: VerifiedRoster,
    deviceKeys: DeviceKeys
  ) {
    self.init(
      service: service,
      organizations: organizations,
      heldScopes: heldScopes,
      roster: roster,
      recipientDeviceID: deviceKeys.deviceID,
      recipientKey: deviceKeys.sealingPrivateKey
    )
  }

  /// Drops all cached keys, organization rosters, and organization classifications, invalidating
  /// any in-flight refresh.
  public func clear() {
    generation &+= 1
    keys.removeAll()
    orgRosters.removeAll()
    organizationClassifications.removeAll()
  }

  /// Returns the cached content key for `ref`, if present.
  public func key(for ref: KeyRef) -> SymmetricKey? {
    keys[ref]
  }

  func allKeys() -> [KeyRef: SymmetricKey] { keys }

  /// Updates the verified user roster.
  ///
  /// Throws `ContentKeyError.accountChanged`, erases all cached state, and permanently invalidates
  /// this store if the account, genesis hash, recipient active status, or recipient sealing key
  /// changed (or if this store was already invalidated).
  public func setRoster(_ newRoster: VerifiedRoster) throws {
    generation &+= 1
    guard roster != nil else {
      clear()
      throw ContentKeyError.accountChanged
    }
    let recipient = newRoster.devices.first { $0.id == recipientDeviceID && $0.isActive }
    let previous = initialRoster.devices.first { $0.id == recipientDeviceID }
    guard
      newRoster.userScope == initialRoster.userScope,
      newRoster.genesisHash == initialRoster.genesisHash,
      let recipient,
      let previous,
      recipient.sealingPub == previous.sealingPub
    else {
      roster = nil
      clear()
      throw ContentKeyError.accountChanged
    }
    roster = newRoster
    orgRosters.removeAll()
  }

  /// Pages and unwraps all content-key wraps addressed to this device.
  public func refresh() async throws {
    generation &+= 1
    let current = generation
    let previous = keys
    let activeRoster = roster
    let task = Task { [self] in
      try await self.performRefresh(
        current: current,
        previous: previous,
        activeRoster: activeRoster
      )
    }
    refreshingTask = task
    refreshingGeneration = current
    try await task.value
  }

  /// Resolves the content key that should seal requests for `organizationID`.
  public func sealingKey(organizationID: String) async throws -> SealingKey {
    guard try await awaitInFlightRefresh(), let currentRoster = roster else {
      return .rotationPending
    }
    let kind = try await classifyOrganization(
      organizationID: organizationID,
      roster: currentRoster
    )
    guard let activeRoster = roster else {
      return .rotationPending
    }
    switch kind {
    case .unknown:
      return .rotationPending
    case .personal:
      return try await personalSealingKey(roster: activeRoster, organizationID: organizationID)
    case .team:
      return try await teamSealingKey(organizationID: organizationID)
    }
  }

  /// Resolves the user-scope content key directly without consulting `organizations()`.
  public func userSealingKey() async throws -> SealingKey {
    guard try await awaitInFlightRefresh(), let currentRoster = roster else {
      return .rotationPending
    }
    return try await resolveUserKey(roster: currentRoster)
  }

  private func performRefresh(
    current: UInt64,
    previous: [KeyRef: SymmetricKey],
    activeRoster: VerifiedRoster?
  ) async throws {
    defer {
      if refreshingGeneration == current {
        refreshingTask = nil
        refreshingGeneration = nil
      }
    }

    var next: [KeyRef: SymmetricKey] = [:]
    var orgs: [String: VerifiedOrganizationRoster] = [:]
    do {
      guard
        let activeRoster,
        activeRoster.devices.contains(where: { $0.id == recipientDeviceID && $0.isActive })
      else {
        throw ContentKeyError.recipientNotActive
      }

      try await load(
        into: &next,
        previous: previous,
        orgs: &orgs,
        activeRoster: activeRoster
      )

      guard current == generation else {
        next.removeAll()
        return
      }

      let batchScopes = Set(
        next.keys.map {
          HeldScope(
            userScope: initialRoster.userScope,
            scopeKind: $0.scopeKind,
            scopeID: $0.scopeID
          )
        }
      )
      let newScopes = batchScopes.subtracting(heldScopesCache)
      if !newScopes.isEmpty {
        try heldScopesStore.insert(newScopes)
      }

      if current == generation {
        heldScopesCache.formUnion(batchScopes)
        keys = next
        orgRosters = orgs
        organizationClassifications.removeAll()
      } else {
        next.removeAll()
      }
    } catch {
      next.removeAll()
      if current == generation {
        keys.removeAll()
        orgRosters.removeAll()
        organizationClassifications.removeAll()
      }
      throw error
    }
  }

  private func load(
    into next: inout [KeyRef: SymmetricKey],
    previous: [KeyRef: SymmetricKey],
    orgs: inout [String: VerifiedOrganizationRoster],
    activeRoster: VerifiedRoster
  ) async throws {
    let rawWraps = try await wrapPages(recipientDeviceID: recipientDeviceID, scope: nil)
    let batch = try rawWraps.map { (wrap: $0, ref: try validatedReference(for: $0)) }

    var latestByScope: [ContentKeyScopeFilter: UInt32] = [:]
    for (_, ref) in batch {
      let scope = ContentKeyScopeFilter(scopeKind: ref.scopeKind, scopeID: ref.scopeID)
      latestByScope[scope] = max(latestByScope[scope] ?? 0, ref.version)
    }

    var authorizedScopes: Set<ContentKeyScopeFilter> = []
    for (wrap, ref) in batch {
      let scope = ContentKeyScopeFilter(scopeKind: ref.scopeKind, scopeID: ref.scopeID)
      let signerRosters = try await signerRosters(
        for: ref,
        activeRoster: activeRoster,
        orgs: &orgs
      )
      authorizedScopes.insert(scope)

      var unwrapped: Data
      do {
        let cryptoWrap = BossCrypto.ContentKeyWrap(
          ref: ref,
          recipientDeviceID: wrap.recipientDeviceID,
          signerDeviceID: wrap.signerDeviceID,
          box: wrap.wrapBox,
          signature: wrap.signature
        )
        unwrapped = try cryptoWrap.unwrap(
          recipientDeviceID: recipientDeviceID,
          recipientPrivateKey: recipientKey
        ) { signerID, _ in
          try Self.authorizeSigner(signerID, in: signerRosters)
        }
      } catch {
        if ref.version < (latestByScope[scope] ?? 0) {
          continue
        }
        throw error
      }
      let symmetricKey = SymmetricKey(data: unwrapped)
      unwrapped.resetBytes(in: unwrapped.startIndex..<unwrapped.endIndex)
      try Self.remember(key: symmetricKey, for: ref, in: &next)
    }

    for (ref, key) in previous {
      let scope = ContentKeyScopeFilter(scopeKind: ref.scopeKind, scopeID: ref.scopeID)
      if authorizedScopes.contains(scope) {
        try Self.remember(key: key, for: ref, in: &next)
      }
    }
  }

  private func wrapPages(
    recipientDeviceID: String,
    scope: ContentKeyScopeFilter?
  ) async throws -> [Bossanova_V1_ContentKeyWrap] {
    var wraps: [Bossanova_V1_ContentKeyWrap] = []
    var seenTokens: Set<String> = []
    var pageToken = ""
    repeat {
      guard seenTokens.insert(pageToken).inserted else {
        throw ContentKeyError.repeatedPageToken
      }
      let page = try await service.contentKeyWraps(
        recipientDeviceID: recipientDeviceID,
        scope: scope,
        pageToken: pageToken
      )
      wraps.append(contentsOf: page.wraps)
      pageToken = page.nextPageToken
    } while !pageToken.isEmpty
    return wraps
  }

  private func validatedReference(for wrap: Bossanova_V1_ContentKeyWrap) throws -> KeyRef {
    guard wrap.hasKeyRef else {
      throw ContentKeyError.invalidWrap
    }
    let protoRef = wrap.keyRef
    let scopeKind: ContentKeyScopeKind
    switch protoRef.scopeKind {
    case .user:
      scopeKind = .user
    case .organization:
      scopeKind = .organization
    case .unspecified, .UNRECOGNIZED:
      throw ContentKeyError.invalidWrap
    }
    guard
      !protoRef.scopeID.isEmpty,
      protoRef.keyVersion >= 1,
      wrap.recipientDeviceID == recipientDeviceID
    else {
      throw ContentKeyError.invalidWrap
    }
    return KeyRef(scopeKind: scopeKind, scopeID: protoRef.scopeID, version: protoRef.keyVersion)
  }

  private func signerRosters(
    for ref: KeyRef,
    activeRoster: VerifiedRoster,
    orgs: inout [String: VerifiedOrganizationRoster]
  ) async throws -> [VerifiedRoster] {
    switch ref.scopeKind {
    case .user:
      guard ref.scopeID == activeRoster.userScope else {
        throw ContentKeyError.otherUser
      }
      return [activeRoster]
    case .organization:
      if let existing = orgs[ref.scopeID] {
        return existing.admins
      }
      let verified = try await organizations.verifiedState(
        organizationID: ref.scopeID,
        roster: activeRoster
      )
      orgs[ref.scopeID] = verified
      return verified.admins
    case .unspecified:
      throw ContentKeyError.invalidWrap
    }
  }

  private static func authorizeSigner(
    _ signerDeviceID: String,
    in rosters: [VerifiedRoster]
  ) throws -> Curve25519.Signing.PublicKey {
    guard
      let device = rosters
        .lazy
        .flatMap(\.devices)
        .first(where: { $0.id == signerDeviceID && $0.isActive && $0.kind != .hostedService }),
      device.signingPub.count == signingKeySize,
      let publicKey = try? Curve25519.Signing.PublicKey(rawRepresentation: device.signingPub)
    else {
      throw ContentKeyError.unauthorizedSigner
    }
    return publicKey
  }

  private static func remember(
    key: SymmetricKey,
    for ref: KeyRef,
    in map: inout [KeyRef: SymmetricKey]
  ) throws {
    if let existing = map[ref], existing != key {
      throw ContentKeyError.conflictingWraps
    }
    map[ref] = key
  }

  private func awaitInFlightRefresh() async throws -> Bool {
    guard let task = refreshingTask else {
      return true
    }
    do {
      try await task.value
      return true
    } catch {
      if isUnknownRosterEntryKind(error) {
        throw error
      }
      return false
    }
  }

  private func tryRefresh() async throws -> Bool {
    do {
      try await refresh()
      return true
    } catch {
      if isUnknownRosterEntryKind(error) {
        throw error
      }
      return false
    }
  }

  private func hasKey(for scopeKind: ContentKeyScopeKind, scopeID: String) -> Bool {
    keys.keys.contains { $0.scopeKind == scopeKind && $0.scopeID == scopeID }
  }

  private func hasHeldScope(scopeKind: ContentKeyScopeKind, scopeID: String) -> Bool {
    let held = HeldScope(
      userScope: initialRoster.userScope,
      scopeKind: scopeKind,
      scopeID: scopeID
    )
    if hasKey(for: scopeKind, scopeID: scopeID) || heldScopesCache.contains(held) {
      return true
    }
    do {
      if try heldScopesStore.contains(held) {
        heldScopesCache.insert(held)
        return true
      }
      return false
    } catch {
      return true
    }
  }

  private func latestForScope(
    scopeKind: ContentKeyScopeKind,
    scopeID: String
  ) -> (ref: KeyRef, key: SymmetricKey)? {
    var best: (ref: KeyRef, key: SymmetricKey)?
    for (ref, key) in keys where ref.scopeKind == scopeKind && ref.scopeID == scopeID {
      if let current = best {
        if ref.version > current.ref.version {
          best = (ref, key)
        }
      } else {
        best = (ref, key)
      }
    }
    return best
  }

  private func hasVerifiedTeamOrganization(
    organizationID: String,
    roster: VerifiedRoster
  ) async throws -> Bool {
    if orgRosters[organizationID] != nil
      || hasHeldScope(scopeKind: .organization, scopeID: organizationID)
    {
      return true
    }
    if try await organizations.hasPinnedHead(
      organizationID: organizationID,
      userScope: roster.userScope
    ) {
      return true
    }
    return orgRosters[organizationID] != nil
      || hasHeldScope(scopeKind: .organization, scopeID: organizationID)
  }

  private func classifyOrganization(
    organizationID: String,
    roster: VerifiedRoster
  ) async throws -> OrganizationKind {
    if try await hasVerifiedTeamOrganization(organizationID: organizationID, roster: roster) {
      return .team
    }
    if personalOrganizationID == organizationID {
      return .personal
    }
    var isPersonal = organizationClassifications[organizationID]
    if isPersonal == nil {
      let genBefore = generation
      let listed = try await service.organizations()
      guard let activeRoster = self.roster else {
        return .unknown
      }
      if try await hasVerifiedTeamOrganization(
        organizationID: organizationID,
        roster: activeRoster
      ) {
        return .team
      }
      var matched: Bool?
      for org in listed where org.id == organizationID {
        matched = org.isPersonal
      }
      if generation == genBefore {
        for org in listed {
          organizationClassifications[org.id] = org.isPersonal
          if org.isPersonal, personalOrganizationID == nil {
            personalOrganizationID = org.id
          }
        }
      }
      isPersonal = matched
    }
    guard let isPersonal else {
      return .unknown
    }
    return isPersonal ? .personal : .team
  }

  private func revokedOrgDevices(organizationID: String) async throws -> Set<String>? {
    while true {
      if let cached = orgRosters[organizationID] {
        return cached.revokedDeviceIDs
      }
      guard let currentRoster = roster else {
        return nil
      }
      let genBefore = generation
      do {
        let verified = try await organizations.verifiedState(
          organizationID: organizationID,
          roster: currentRoster
        )
        if generation == genBefore {
          orgRosters[organizationID] = verified
          return verified.revokedDeviceIDs
        }
        if !hasKey(for: .organization, scopeID: organizationID) {
          return nil
        }
      } catch {
        if isUnknownRosterEntryKind(error) {
          throw error
        }
        return nil
      }
    }
  }

  private func anyRevokedHoldsVersion(
    scope: ContentKeyScopeFilter,
    revokedDeviceIDs: [String],
    version: UInt32
  ) async throws -> Bool {
    for deviceID in revokedDeviceIDs {
      let wraps = try await wrapPages(recipientDeviceID: deviceID, scope: scope)
      if wraps.contains(where: { $0.hasKeyRef && $0.keyRef.keyVersion == version }) {
        return true
      }
    }
    return false
  }

  private func verifyPersonalKey(
    scope: ContentKeyScopeFilter,
    initial: (ref: KeyRef, key: SymmetricKey)
  ) async throws -> SealingKey {
    var latest = initial
    var checkedRevoked: Set<String> = []
    var rotatedOnce = false
    while true {
      guard let activeRoster = roster, keys[latest.ref] == latest.key else {
        return .rotationPending
      }
      let currentRevoked = Set(activeRoster.devices.filter { !$0.isActive }.map(\.id))
      let unchecked = currentRevoked.subtracting(checkedRevoked).sorted()
      if unchecked.isEmpty {
        return .ready(key: latest.key, ref: latest.ref)
      }
      let held = try await anyRevokedHoldsVersion(
        scope: scope,
        revokedDeviceIDs: unchecked,
        version: latest.ref.version
      )
      guard roster != nil, keys[latest.ref] == latest.key else {
        return .rotationPending
      }
      if held {
        guard !rotatedOnce, try await tryRefresh() else {
          return .rotationPending
        }
        rotatedOnce = true
        guard
          let rotated = latestForScope(scopeKind: .user, scopeID: scope.scopeID),
          rotated.ref.version > latest.ref.version
        else {
          return .rotationPending
        }
        latest = rotated
        checkedRevoked.removeAll()
        continue
      }
      checkedRevoked.formUnion(unchecked)
    }
  }

  private func personalSealingKey(
    roster initialCallRoster: VerifiedRoster,
    organizationID: String
  ) async throws -> SealingKey {
    let scope = ContentKeyScopeFilter(scopeKind: .user, scopeID: initialCallRoster.userScope)
    var latest = latestForScope(scopeKind: .user, scopeID: initialCallRoster.userScope)
    if latest == nil {
      guard try await tryRefresh(), let activeRoster = roster else {
        return .rotationPending
      }
      if try await hasVerifiedTeamOrganization(
        organizationID: organizationID,
        roster: activeRoster
      ) {
        return try await teamSealingKey(organizationID: organizationID)
      }
      latest = latestForScope(scopeKind: .user, scopeID: activeRoster.userScope)
      guard latest != nil else {
        return .rotationPending
      }
    }
    guard roster != nil, let latest else {
      return .rotationPending
    }
    return try await verifyPersonalKey(scope: scope, initial: latest)
  }

  private func resolveUserKey(roster initialCallRoster: VerifiedRoster) async throws -> SealingKey {
    let scope = ContentKeyScopeFilter(scopeKind: .user, scopeID: initialCallRoster.userScope)
    var latest = latestForScope(scopeKind: .user, scopeID: initialCallRoster.userScope)
    if latest == nil {
      guard try await tryRefresh(), let activeRoster = roster else {
        return .rotationPending
      }
      latest = latestForScope(scopeKind: .user, scopeID: activeRoster.userScope)
      guard latest != nil else {
        return .rotationPending
      }
    }
    guard roster != nil, let latest else {
      return .rotationPending
    }
    return try await verifyPersonalKey(scope: scope, initial: latest)
  }

  private func teamSealingKey(organizationID: String) async throws -> SealingKey {
    let state = try await service.contentKeyRotationState(organizationID: organizationID)
    if state.isRotationDue || state.latestVersion == 0 {
      return .rotationPending
    }
    var latest = latestForScope(scopeKind: .organization, scopeID: organizationID)
    if (latest?.ref.version ?? 0) < state.latestVersion {
      guard try await tryRefresh() else {
        return .rotationPending
      }
      latest = latestForScope(scopeKind: .organization, scopeID: organizationID)
    }
    guard let latest, latest.ref.version == state.latestVersion else {
      return .rotationPending
    }
    let scope = ContentKeyScopeFilter(scopeKind: .organization, scopeID: organizationID)
    var checkedRevoked: Set<String> = []
    while true {
      guard roster != nil, keys[latest.ref] == latest.key else {
        return .rotationPending
      }
      guard let revoked = try await revokedOrgDevices(organizationID: organizationID) else {
        return .rotationPending
      }
      guard roster != nil, keys[latest.ref] == latest.key else {
        return .rotationPending
      }
      let unchecked = revoked.subtracting(checkedRevoked).sorted()
      if unchecked.isEmpty {
        return .ready(key: latest.key, ref: latest.ref)
      }
      if try await anyRevokedHoldsVersion(
        scope: scope,
        revokedDeviceIDs: unchecked,
        version: latest.ref.version
      ) {
        return .rotationPending
      }
      checkedRevoked.formUnion(unchecked)
    }
  }
}

func isUnknownRosterEntryKind(_ error: Error) -> Bool {
  if let rosterError = error as? RosterError, rosterError == .unknownEntryKind {
    return true
  }
  if let orgError = error as? OrgRosterError, orgError.rule == .unknownEntryKind {
    return true
  }
  return false
}
