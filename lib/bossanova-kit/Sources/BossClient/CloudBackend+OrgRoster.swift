import BossCrypto
import BossProto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Synchronization

/// Verified organization admin rosters and revoked device identifiers projected from a
/// cryptographically verified organization roster chain and its member device rosters.
public struct VerifiedOrganizationRoster: Sendable, Equatable {
  /// Verified device rosters of active organization admins, sorted by `userScope` in UTF-8 byte order.
  public var admins: [VerifiedRoster]
  /// Device identifiers that are revoked on an active member's roster or belong to a non-member,
  /// subject to the shared hosted-service key consistency rule.
  public var revokedDeviceIDs: Set<String>

  public init(admins: [VerifiedRoster], revokedDeviceIDs: Set<String>) {
    self.admins = admins
    self.revokedDeviceIDs = revokedDeviceIDs
  }
}

/// Persists pinned organization roster heads with compare-and-swap semantics so concurrent readers
/// cannot overwrite each other's verified heads.
public protocol OrgRosterPinStore: Sendable {
  func load(_ key: String) async throws -> OrgRoster.Head?
  /// Writes `new` only if the stored value still equals `expected`; returns `false` on a lost race.
  func compareAndSwap(_ key: String, expected: OrgRoster.Head?, new: OrgRoster.Head) async throws -> Bool
}

/// File-backed organization roster pin store. Stores one JSON file per pin key under `directory`,
/// scoped by cloud environment name and guarded by a mutex.
public final class FileOrgRosterPinStore: OrgRosterPinStore, Sendable {
  public static var defaultDirectory: URL {
    FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("Bossanova", isDirectory: true)
      .appendingPathComponent("org-roster", isDirectory: true)
  }

  private let directory: URL
  private let environmentName: String
  private let lock = Mutex(())

  public init(
    directory: URL = FileOrgRosterPinStore.defaultDirectory,
    environment: CloudEnvironment = .production
  ) {
    self.directory = directory
    self.environmentName = environment.name
  }

  public init(
    directory: URL = FileOrgRosterPinStore.defaultDirectory,
    environmentName: String
  ) {
    self.directory = directory
    self.environmentName = environmentName
  }

  /// Resolves the storage file URL for `key`.
  public func fileURL(for key: String) -> URL {
    Self.fileURL(in: directory, environmentName: environmentName, key: key)
  }

  static func fileURL(in directory: URL, environmentName: String, key: String) -> URL {
    let filename = "\(safePathComponent(environmentName))-\(safePathComponent(key)).json"
    return directory.appendingPathComponent(filename, isDirectory: false)
  }

  public func load(_ key: String) async throws -> OrgRoster.Head? {
    let url = fileURL(for: key)
    let raw = try lock.withLock { _ in try Self.readRawBytes(at: url) }
    guard let raw else { return nil }
    return try Self.decodeHead(raw)
  }

  public func compareAndSwap(
    _ key: String,
    expected: OrgRoster.Head?,
    new: OrgRoster.Head
  ) async throws -> Bool {
    let url = fileURL(for: key)
    let encoded = try Self.encodeHead(new)
    return try lock.withLock { _ in
      let currentBytes = try Self.readRawBytes(at: url)
      let currentHead = try currentBytes.map(Self.decodeHead)
      guard currentHead == expected else {
        return false
      }
      if encoded != currentBytes {
        try FileManager.default.createDirectory(
          at: url.deletingLastPathComponent(),
          withIntermediateDirectories: true
        )
        try encoded.write(to: url, options: .atomic)
      }
      return true
    }
  }

  private static func readRawBytes(at url: URL) throws -> Data? {
    do {
      return try Data(contentsOf: url)
    } catch let error as NSError
      where (error.domain == NSCocoaErrorDomain && error.code == NSFileReadNoSuchFileError)
      || (error.domain == NSPOSIXErrorDomain && error.code == Int(ENOENT))
    {
      return nil
    }
  }

  private static func encodeHead(_ head: OrgRoster.Head) throws -> Data {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys]
    return try encoder.encode(head)
  }

  private static func decodeHead(_ data: Data) throws -> OrgRoster.Head {
    let head = try JSONDecoder().decode(OrgRoster.Head.self, from: data)
    guard head.hash.count == 32 else {
      throw OrgRosterError(
        rule: .invalidEntry,
        seq: head.seq,
        detail: "stored pin hash length \(head.hash.count), want 32"
      )
    }
    return head
  }

  private static func safePathComponent(_ value: String) -> String {
    let digest = SHA256.hash(data: Data(value.utf8))
    return digest.map { String(format: "%02x", $0) }.joined()
  }
}

/// Actor-backed in-memory pin store for tests, including injecting concurrent racers between
/// `load` and `compareAndSwap`.
public actor InMemoryOrgRosterPinStore: OrgRosterPinStore {
  private var heads: [String: OrgRoster.Head]
  private var beforeCompareAndSwap: (@Sendable (_ key: String) async -> Void)?

  public init(initial: [String: OrgRoster.Head] = [:]) {
    self.heads = initial
    self.beforeCompareAndSwap = nil
  }

  public func set(_ head: OrgRoster.Head?, forKey key: String) {
    heads[key] = head
  }

  /// Registers a hook awaited at the start of `compareAndSwap` (before checking `expected`),
  /// allowing tests to simulate a concurrent writer updating the pin after `load`.
  public func setBeforeCompareAndSwap(_ hook: (@Sendable (_ key: String) async -> Void)?) {
    beforeCompareAndSwap = hook
  }

  public func load(_ key: String) -> OrgRoster.Head? {
    heads[key]
  }

  public func compareAndSwap(
    _ key: String,
    expected: OrgRoster.Head?,
    new: OrgRoster.Head
  ) async -> Bool {
    if let hook = beforeCompareAndSwap {
      await hook(key)
    }
    guard heads[key] == expected else {
      return false
    }
    heads[key] = new
    return true
  }
}

/// Fetches an organization's roster chain and its members' device rosters, cryptographically
/// verifies both against persisted pins, and returns verified admins and revoked device IDs.
public struct OrganizationRosterReader: Sendable {
  /// Reader-level response and consistency failures distinct from `OrgRosterError` and `RosterError`.
  public enum Failure: Error, Equatable, Sendable {
    case missingOrganizationHead
    case organizationHeadMismatch
    case missingMemberHead(userID: String)
    case memberHeadMismatch(userID: String)
    case duplicateMemberRoster(userID: String)
    case memberRosterUnavailable(userID: String)
    case ownUserNotMember
    case pinCompareAndSwapFailed
  }

  public var listEntries: @Sendable (String) async throws -> Bossanova_V1_ListOrganizationRosterEntriesResponse
  public var listMemberRosters: @Sendable (String) async throws -> Bossanova_V1_ListOrganizationMemberRostersResponse
  public var pins: any OrgRosterPinStore
  public var memberRosters: @Sendable (_ userID: String) -> RosterStore

  public init(
    listEntries: @escaping @Sendable (String) async throws -> Bossanova_V1_ListOrganizationRosterEntriesResponse,
    listMemberRosters: @escaping @Sendable (String) async throws -> Bossanova_V1_ListOrganizationMemberRostersResponse,
    pins: any OrgRosterPinStore,
    memberRosters: @escaping @Sendable (_ userID: String) -> RosterStore
  ) {
    self.listEntries = listEntries
    self.listMemberRosters = listMemberRosters
    self.pins = pins
    self.memberRosters = memberRosters
  }

  /// Local storage key for an organization roster pin, matching the web's `content-org:<user>:<org>`.
  public static func pinKey(ownUserScope: String, organizationID: String) -> String {
    "content-org:\(ownUserScope):\(organizationID)"
  }

  /// Local storage key for a member's device roster, matching the web's `content:<org>:<user>`.
  public static func memberRosterKey(organizationID: String, userID: String) -> String {
    "content:\(organizationID):\(userID)"
  }

  /// Fetches, verifies, projects and persists the organization roster state, failing closed at
  /// every step.
  public func state(own: VerifiedRoster, organizationID: String) async throws -> VerifiedOrganizationRoster {
    async let entriesResponse = listEntries(organizationID)
    async let memberRostersResponse = listMemberRosters(organizationID)
    let (orgResponse, membersResponse) = try await (entriesResponse, memberRostersResponse)

    enum MemberCandidate {
      case single(Bossanova_V1_OrganizationMemberRoster)
      case duplicate
    }
    var candidates: [String: MemberCandidate] = [:]
    candidates.reserveCapacity(membersResponse.rosters.count)
    for user in membersResponse.rosters where user.userID != own.userScope {
      if candidates[user.userID] != nil {
        candidates[user.userID] = .duplicate
      } else {
        candidates[user.userID] = .single(user)
      }
    }

    var rosters: [String: VerifiedRoster] = [own.userScope: own]
    var verifiedNonOwn:
      [(
        userID: String,
        genesisHash: Data,
        storeSubject: String,
        store: RosterStore,
        records: [RosterRecord],
        head: RosterHead
      )] = []
    verifiedNonOwn.reserveCapacity(membersResponse.rosters.count)
    var memberLookupError: Error?
    let hasUnknownOrgKind = orgResponse.entries.contains { entry in
      do {
        _ = try OrgRoster.decode(entry.entry)
        return false
      } catch let error as OrgRosterError where error.rule == .unknownEntryKind {
        return true
      } catch {
        return false
      }
    }

    func verifyMember(_ userID: String, expectedRoot: Data) throws -> VerifiedRoster? {
      if userID == own.userScope {
        return own.genesisHash == expectedRoot ? own : nil
      }
      if let cached = rosters[userID] {
        return cached.genesisHash == expectedRoot ? cached : nil
      }
      guard let candidate = candidates[userID] else {
        return nil
      }
      let user: Bossanova_V1_OrganizationMemberRoster
      switch candidate {
      case .duplicate:
        let error = Failure.duplicateMemberRoster(userID: userID)
        memberLookupError = memberLookupError ?? error
        throw error
      case .single(let value):
        user = value
      }
      guard user.hasHead else {
        let error = Failure.missingMemberHead(userID: user.userID)
        memberLookupError = memberLookupError ?? error
        throw error
      }
      guard let firstEntry = user.entries.first else {
        return nil
      }
      // Bind the member's genesis to the organization-pinned root before running RosterVerifier
      // so an unbound or substituted roster cannot spoof RosterError.unknownEntryKind.
      guard DeviceRoster.entryHash(firstEntry.entry) == expectedRoot else {
        return nil
      }
      let store = memberRosters(user.userID)
      let storeSubject = Self.memberRosterKey(organizationID: organizationID, userID: user.userID)
      do {
        let saved = try store.load(userSubject: storeSubject)
        if let saved, saved.roster.userScope != user.userID {
          throw RosterError.wrongUserScope
        }
        let records = user.entries.map { RosterRecord(entry: $0.entry, signature: $0.signature) }
        var verified: VerifiedRoster
        if let saved {
          verified = try RosterVerifier.verify(
            userScope: user.userID,
            records: records,
            pinned: saved.roster.head
          )
        } else {
          // Pin to the organization-bound genesis first so a server-appended self-signed reset
          // followed by an unknown entry kind fails closed instead of throwing unknownEntryKind.
          let genesisPin = RosterHead(seq: 0, hash: expectedRoot)
          verified = try RosterVerifier.verify(
            userScope: user.userID,
            records: records,
            pinned: genesisPin
          )
          if !hasUnknownOrgKind, verified.pendingReset != nil {
            verified = try RosterVerifier.verify(
              userScope: user.userID,
              records: records,
              pinned: nil
            )
          }
        }
        // A member's reset past this device's pin stays untrusted until that member's devices
        // re-trust it; sealing to its pending devices would trust it for them.
        guard verified.pendingReset == nil else { throw RosterError.untrustedReset }
        let servedHead = RosterHead(seq: user.head.seq, hash: user.head.entryHash)
        guard verified.head == servedHead else {
          throw Failure.memberHeadMismatch(userID: user.userID)
        }
        guard verified.genesisHash == expectedRoot else {
          return nil
        }
        rosters[user.userID] = verified
        verifiedNonOwn.append((user.userID, verified.genesisHash, storeSubject, store, records, servedHead))
        return verified
      } catch {
        memberLookupError = memberLookupError ?? error
        throw error
      }
    }

    let pinKey = Self.pinKey(ownUserScope: own.userScope, organizationID: organizationID)
    let previousPin = try await pins.load(pinKey)
    guard orgResponse.hasHead else {
      throw Failure.missingOrganizationHead
    }
    guard orgResponse.head.organizationID == organizationID else {
      throw Failure.organizationHeadMismatch
    }
    let orgRecords = orgResponse.entries.map { OrgRoster.Record(entry: $0.entry, signature: $0.signature) }
    // This person trusts their own refound once they trusted the reset behind it.
    let verifiedOrg: OrgRoster.Roster
    do {
      verifiedOrg = try OrgRoster.verifyAsMember(
        organizationID: organizationID,
        records: orgRecords,
        pinned: previousPin,
        memberUserID: own.userScope
      ) { userID, root in
        try verifyMember(userID, expectedRoot: root)
      }
    } catch let error as OrgRosterError where error.rule == .rosterUnavailable {
      if let memberLookupError {
        throw memberLookupError
      }
      throw error
    }
    guard
      orgResponse.head.seq == verifiedOrg.head.seq,
      orgResponse.head.entryHash == verifiedOrg.head.hash
    else {
      throw Failure.organizationHeadMismatch
    }
    guard verifiedOrg.role(of: own.userScope) != nil else {
      throw Failure.ownUserNotMember
    }

    for member in verifiedOrg.members {
      _ = try verifyMember(member.userID, expectedRoot: member.rosterRoot)
    }
    var historicalRoots: [String: [Data]] = [:]
    for record in orgRecords {
      let entry = try OrgRoster.decode(record.entry)
      switch OrgRoster.Kind(rawValue: entry.kind) {
      case .found, .addMember, .refound:
        historicalRoots[entry.subject.userID, default: []].append(entry.subject.rosterRoot)
      case .setRole, .removeMember, .none:
        break
      }
    }
    for (userID, roots) in historicalRoots where verifiedOrg.role(of: userID) == nil {
      guard let candidate = candidates[userID] else { continue }
      switch candidate {
      case .duplicate:
        throw Failure.duplicateMemberRoster(userID: userID)
      case .single(let user):
        guard let firstEntry = user.entries.first else { continue }
        let genesisHash = DeviceRoster.entryHash(firstEntry.entry)
        if let matchedRoot = roots.first(where: { $0 == genesisHash }) {
          _ = try verifyMember(userID, expectedRoot: matchedRoot)
        }
      }
    }

    let projected = try Self.project(org: verifiedOrg, rosters: rosters, own: own)

    for item in verifiedNonOwn {
      guard
        let (_, rosterRoot) = verifiedOrg.role(of: item.userID),
        item.genesisHash == rosterRoot
      else {
        continue
      }
      _ = try item.store.accept(
        userSubject: item.storeSubject,
        records: item.records,
        expectedHead: item.head
      )
    }
    let swapped = try await pins.compareAndSwap(
      pinKey,
      expected: previousPin,
      new: verifiedOrg.head
    )
    guard swapped else {
      throw Failure.pinCompareAndSwapFailed
    }
    return projected
  }

  private struct HostedDeviceKey {
    let signingPub: Data
    let sealingPub: Data

    func matches(_ other: HostedDeviceKey) -> Bool {
      !signingPub.isEmpty
        && !sealingPub.isEmpty
        && signingPub == other.signingPub
        && sealingPub == other.sealingPub
    }
  }

  private enum ActiveHostedState {
    case consistent(HostedDeviceKey)
    case conflicting
  }

  private struct OrgDeviceSets {
    var activeHosted: [String: ActiveHostedState] = [:]
    var revokedHosted: [String: [HostedDeviceKey]] = [:]
    var revoked: Set<String> = []
  }

  private static func recordActiveHosted(
    _ sets: inout OrgDeviceSets,
    id: String,
    key: HostedDeviceKey
  ) {
    switch sets.activeHosted[id] {
    case .none:
      sets.activeHosted[id] = .consistent(key)
    case .some(.consistent(let previous)) where previous.matches(key):
      break
    case .some(.consistent), .some(.conflicting):
      sets.activeHosted[id] = .conflicting
    }
  }

  private static func recordRevokedHosted(
    _ sets: inout OrgDeviceSets,
    id: String,
    key: HostedDeviceKey
  ) {
    sets.revokedHosted[id, default: []].append(key)
  }

  private static func recordMemberDevices(
    _ roster: VerifiedRoster,
    memberActive: Bool,
    sets: inout OrgDeviceSets
  ) {
    for device in roster.devices {
      let isHosted = device.kind == .hostedService
      let key = HostedDeviceKey(signingPub: device.signingPub, sealingPub: device.sealingPub)
      if memberActive && device.isActive {
        if isHosted {
          recordActiveHosted(&sets, id: device.id, key: key)
        }
        continue
      }
      if isHosted {
        recordRevokedHosted(&sets, id: device.id, key: key)
      } else {
        sets.revoked.insert(device.id)
      }
    }
  }

  private static func project(
    org: OrgRoster.Roster,
    rosters: [String: VerifiedRoster],
    own: VerifiedRoster
  ) throws -> VerifiedOrganizationRoster {
    guard org.role(of: own.userScope) != nil else {
      throw Failure.ownUserNotMember
    }

    var admins: [VerifiedRoster] = []
    var sets = OrgDeviceSets()

    for member in org.members {
      guard let roster = rosters[member.userID], roster.genesisHash == member.rosterRoot else {
        throw Failure.memberRosterUnavailable(userID: member.userID)
      }
      if member.role == .admin {
        admins.append(roster)
      }
      recordMemberDevices(roster, memberActive: true, sets: &sets)
    }

    for (userID, roster) in rosters where org.role(of: userID) == nil {
      recordMemberDevices(roster, memberActive: false, sets: &sets)
    }

    for (id, revokedKeys) in sets.revokedHosted {
      guard case .some(.consistent(let activeKey)) = sets.activeHosted[id] else {
        sets.revoked.insert(id)
        continue
      }
      if revokedKeys.contains(where: { !activeKey.matches($0) }) {
        sets.revoked.insert(id)
      }
    }

    return VerifiedOrganizationRoster(admins: admins, revokedDeviceIDs: sets.revoked)
  }
}

extension CloudBackend {
  private var rosterEnvironmentName: String {
    if orchestrator == CloudEnvironment.production.orchestratorURL {
      return CloudEnvironment.production.name
    }
    if orchestrator == CloudEnvironment.staging.orchestratorURL {
      return CloudEnvironment.staging.name
    }
    return orchestrator.absoluteString
  }

  /// Creates an `OrganizationRosterReader` wired to `ListOrganizationRosterEntries` (with
  /// `sinceSeq = 0`) and `ListOrganizationMemberRosters`, persisting member rosters and the
  /// organization pin under `directory` scoped to this backend's environment.
  public func organizationRosterReader(
    organizationID: String,
    pins: (any OrgRosterPinStore)? = nil,
    directory: URL = FileOrgRosterPinStore.defaultDirectory
  ) -> OrganizationRosterReader {
    let envName = rosterEnvironmentName
    let pinStore = pins ?? FileOrgRosterPinStore(directory: directory, environmentName: envName)
    let memberStores = Mutex<[URL: RosterStore]>([:])
    return OrganizationRosterReader(
      listEntries: { orgID in
        var req = Bossanova_V1_ListOrganizationRosterEntriesRequest()
        req.organizationID = orgID
        req.sinceSeq = 0
        return try call(await client.listOrganizationRosterEntries(request: req, headers: [:]))
      },
      listMemberRosters: { orgID in
        var req = Bossanova_V1_ListOrganizationMemberRostersRequest()
        req.organizationID = orgID
        return try call(await client.listOrganizationMemberRosters(request: req, headers: [:]))
      },
      pins: pinStore,
      memberRosters: { userID in
        let url = FileOrgRosterPinStore.fileURL(
          in: directory,
          environmentName: envName,
          key: OrganizationRosterReader.memberRosterKey(organizationID: organizationID, userID: userID)
        )
        return memberStores.withLock { stores in
          if let existing = stores[url] {
            return existing
          }
          let store = RosterStore(fileURL: url)
          stores[url] = store
          return store
        }
      }
    )
  }
}
