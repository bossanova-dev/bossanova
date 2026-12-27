import BossCrypto
import BossProto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Synchronization

/// A verified roster together with the canonical records that produced it.
public struct RosterSnapshot: Sendable, Equatable {
  public let records: [RosterRecord]
  public let roster: VerifiedRoster

  public init(records: [RosterRecord], roster: VerifiedRoster) {
    self.records = records
    self.roster = roster
  }
}

/// One page returned by `ListDeviceRoster`.
public struct RosterPage: Sendable, Equatable {
  public var entries: [RosterRecord]
  public var head: RosterHead?

  public init(entries: [RosterRecord] = [], head: RosterHead? = nil) {
    self.entries = entries
    self.head = head
  }

  public init(_ response: Bossanova_V1_ListDeviceRosterResponse) {
    self.entries = response.entries.map { RosterRecord(entry: $0.entry, signature: $0.signature) }
    self.head = response.hasHead ? RosterHead(seq: response.head.seq, hash: response.head.entryHash) : nil
  }
}

/// A reset past the pinned head: the account's devices were reset somewhere else. Nothing past
/// the pin is trusted, and this device is revoked in `roster`, until a person compares `reset`'s
/// fingerprint and calls `RosterStore.trustReset`.
public struct PendingRosterReset: Sendable, Equatable {
  public let reset: RosterReset
  public let roster: VerifiedRoster
  public let records: [RosterRecord]

  public init(reset: RosterReset, roster: VerifiedRoster, records: [RosterRecord]) {
    self.reset = reset
    self.roster = roster
    self.records = records
  }

  /// The reset's signed creation time.
  public var resetAt: Date { Date(timeIntervalSince1970: TimeInterval(reset.createdAt)) }
}

/// Outcome of refreshing a user's device roster.
public enum RosterRead: Sendable, Equatable {
  case empty
  case verified(VerifiedRoster)
  case pendingReset(PendingRosterReset)
}

/// Persists a user's verified device roster and pinned head on disk so rollback and forks are
/// caught across refreshes and sign-ins. Files are intentionally kept across sign-out.
public final class RosterStore: Sendable {
  private struct StoredRoster: Codable {
    var userScope: String
    var head: RosterHead
    var records: [RosterRecord]
  }

  private enum StorageLocation: Sendable {
    case directory(URL, environmentName: String)
    case fixedFile(URL)
  }

  private enum CASOutcome {
    case committed
    case changed(Data?)
  }

  public static var defaultDirectory: URL {
    FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("Bossanova", isDirectory: true)
      .appendingPathComponent("device-roster", isDirectory: true)
  }

  public static func defaultFileURL(environment: CloudEnvironment, userSubject: String) -> URL {
    let filename = "\(safePathComponent(environment.name))-\(safePathComponent(userSubject)).json"
    return defaultDirectory.appendingPathComponent(filename, isDirectory: false)
  }

  private let location: StorageLocation
  private let lock = Mutex(())
  private let beforeWrite: (@Sendable () throws -> Void)?

  public init(directory: URL = RosterStore.defaultDirectory, environment: CloudEnvironment = .production) {
    self.location = .directory(directory, environmentName: environment.name)
    self.beforeWrite = nil
  }

  public init(fileURL: URL) {
    self.location = .fixedFile(fileURL)
    self.beforeWrite = nil
  }

  init(
    directory: URL,
    environment: CloudEnvironment,
    beforeWrite: (@Sendable () throws -> Void)?
  ) {
    self.location = .directory(directory, environmentName: environment.name)
    self.beforeWrite = beforeWrite
  }

  /// Resolves the storage file URL for `userSubject`.
  public func fileURL(for userSubject: String) -> URL {
    switch location {
    case .directory(let directory, let environmentName):
      let filename = "\(Self.safePathComponent(environmentName))-\(Self.safePathComponent(userSubject)).json"
      return directory.appendingPathComponent(filename, isDirectory: false)
    case .fixedFile(let url):
      return url
    }
  }

  /// Reads and cryptographically re-verifies the persisted roster for `userSubject`.
  /// Returns `nil` when no file exists; throws if the stored bytes are corrupt or fail verification.
  public func load(userSubject: String) throws -> RosterSnapshot? {
    let url = fileURL(for: userSubject)
    let raw = try lock.withLock { _ in try Self.readRawBytes(at: url) }
    guard let raw else { return nil }
    return try Self.decodeAndVerify(raw)
  }

  /// Verifies `records` against the previously persisted head (and optional `expectedHead`) and
  /// atomically persists the updated chain only if the file on disk still matches what was read.
  /// Only the trusted prefix is persisted: a pin at or past a pending reset would trust it on the
  /// next refresh without a person deciding to.
  public func accept(
    userSubject: String,
    records: [RosterRecord],
    expectedHead: RosterHead? = nil
  ) throws -> RosterSnapshot {
    try persist(userSubject: userSubject, records: records, expectedHead: expectedHead, trustedReset: nil)
  }

  /// Trusts a pending reset after a person compared its fingerprint: `records` must extend the
  /// stored chain, and are then verified, and pinned, at the reset's own head.
  public func trustReset(userSubject: String, records: [RosterRecord], resetHead: RosterHead) throws -> RosterSnapshot {
    try persist(userSubject: userSubject, records: records, expectedHead: nil, trustedReset: resetHead)
  }

  private func persist(
    userSubject: String,
    records: [RosterRecord],
    expectedHead: RosterHead?,
    trustedReset: RosterHead?
  ) throws -> RosterSnapshot {
    let url = fileURL(for: userSubject)
    let previousBytes = try lock.withLock { _ in try Self.readRawBytes(at: url) }
    let previous = try previousBytes.map(Self.decodeAndVerify)

    guard !records.isEmpty else {
      throw previous != nil ? RosterError.rollback : RosterError.emptyChain
    }

    let userScope: String
    if let previous {
      userScope = previous.roster.userScope
    } else {
      userScope = try DeviceRoster.decodeUserScope(records[0].entry)
    }

    var roster = try RosterVerifier.verify(
      userScope: userScope,
      records: records,
      pinned: previous?.roster.head
    )
    if let trustedReset {
      roster = try RosterVerifier.verify(userScope: userScope, records: records, pinned: trustedReset)
    }

    if let expectedHead, roster.head != expectedHead {
      throw RosterError.headMismatch
    }

    let trusted = roster.trustedHead
    let encoded = try Self.encode(
      StoredRoster(userScope: roster.userScope, head: trusted, records: Array(records.prefix(Int(trusted.seq) + 1)))
    )

    if let beforeWrite {
      try beforeWrite()
    }

    let outcome: CASOutcome = try lock.withLock { _ in
      let currentBytes = try Self.readRawBytes(at: url)
      if currentBytes == previousBytes {
        if encoded != previousBytes {
          try FileManager.default.createDirectory(
            at: url.deletingLastPathComponent(),
            withIntermediateDirectories: true
          )
          try encoded.write(to: url, options: .atomic)
        }
        return .committed
      }
      return .changed(currentBytes)
    }

    switch outcome {
    case .committed:
      return RosterSnapshot(records: records, roster: roster)
    case .changed(let currentBytes):
      guard let currentBytes else {
        throw RosterError.storageChanged
      }
      let latest = try Self.decodeAndVerify(currentBytes)
      guard latest.roster.head == trusted else {
        throw RosterError.rollback
      }
      return RosterSnapshot(records: records, roster: roster)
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

  private static func encode(_ stored: StoredRoster) throws -> Data {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys]
    return try encoder.encode(stored)
  }

  private static func decodeAndVerify(_ data: Data) throws -> RosterSnapshot {
    let stored = try JSONDecoder().decode(StoredRoster.self, from: data)
    let roster = try RosterVerifier.verify(
      userScope: stored.userScope,
      records: stored.records,
      pinned: stored.head
    )
    guard roster.head == stored.head else {
      throw RosterError.headMismatch
    }
    return RosterSnapshot(records: stored.records, roster: roster)
  }

  private static func safePathComponent(_ value: String) -> String {
    let allowed = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_")
    var out = ""
    out.reserveCapacity(value.utf8.count)
    for byte in value.utf8 {
      let scalar = UnicodeScalar(byte)
      if allowed.contains(scalar) {
        out.unicodeScalars.append(scalar)
      } else {
        out += String(format: "%%%02X", byte)
      }
    }
    if out.utf8.count > 180 {
      let digest = SHA256.hash(data: Data(value.utf8))
      return "sha256-" + digest.map { String(format: "%02x", $0) }.joined()
    }
    return out
  }
}

/// Fetches incremental roster entries from bosso and verifies them against `RosterStore`.
public struct RosterReader: Sendable {
  public let store: RosterStore
  private let list: @Sendable (UInt64) async throws -> RosterPage

  public init(
    store: RosterStore,
    list: @escaping @Sendable (UInt64) async throws -> RosterPage
  ) {
    self.store = store
    self.list = list
  }

  /// Refreshes `userSubject`'s roster:
  /// 1. Loads saved state and lists from `saved.head.seq + 1` (or `0` when nothing is saved).
  /// 2. With no head and no saved state, requires zero entries and returns `.empty`.
  /// 3. Otherwise requires a head, or throws `RosterError.rollback`.
  /// 4. Verifies `saved.records + page.entries` against the pinned and served heads before persisting.
  ///
  /// Another reader can save a newer roster while the list is on its way, which then looks rolled
  /// back beside it. Only that is read once more: with the saved head unmoved, a rollback stands.
  public func refresh(userSubject: String) async throws -> RosterRead {
    let saved = try store.load(userSubject: userSubject)
    do {
      return try await refresh(userSubject: userSubject, saved: saved)
    } catch let error as RosterError where error == .rollback || error == .storageChanged {
      let latest = try store.load(userSubject: userSubject)
      guard latest?.roster.head != saved?.roster.head else { throw error }
      return try await refresh(userSubject: userSubject, saved: latest)
    }
  }

  private func refresh(userSubject: String, saved: RosterSnapshot?) async throws -> RosterRead {
    let sinceSeq: UInt64
    if let saved {
      guard saved.roster.head.seq < UInt64.max else {
        throw RosterError.badSequence
      }
      sinceSeq = saved.roster.head.seq + 1
    } else {
      sinceSeq = 0
    }
    let page = try await list(sinceSeq)
    if page.head == nil, saved == nil {
      guard page.entries.isEmpty else {
        throw RosterError.invalidEntry
      }
      return .empty
    }
    guard let servedHead = page.head else {
      throw RosterError.rollback
    }
    let records = (saved?.records ?? []) + page.entries
    let snapshot = try store.accept(userSubject: userSubject, records: records, expectedHead: servedHead)
    if let reset = snapshot.roster.pendingReset {
      return .pendingReset(PendingRosterReset(reset: reset, roster: snapshot.roster, records: records))
    }
    return .verified(snapshot.roster)
  }

  /// Trusts `pending` once a person compared its fingerprint, and returns the roster as it now reads.
  public func trustReset(userSubject: String, pending: PendingRosterReset) throws -> RosterRead {
    let snapshot = try store.trustReset(
      userSubject: userSubject,
      records: pending.records,
      resetHead: pending.reset.head
    )
    if let reset = snapshot.roster.pendingReset {
      return .pendingReset(PendingRosterReset(reset: reset, roster: snapshot.roster, records: snapshot.records))
    }
    return .verified(snapshot.roster)
  }
}

extension CloudBackend {
  /// Lists device roster entries from `sinceSeq` onward along with the server's advertised head.
  public func listDeviceRoster(sinceSeq: UInt64 = 0) async throws -> RosterPage {
    var req = Bossanova_V1_ListDeviceRosterRequest()
    req.sinceSeq = sinceSeq
    return RosterPage(try call(await client.listDeviceRoster(request: req, headers: [:])))
  }

  /// Refreshes and verifies the user's device roster against `store`.
  public func verifiedRoster(store: RosterStore, userSubject: String) async throws -> RosterRead {
    try await RosterReader(store: store) { try await listDeviceRoster(sinceSeq: $0) }
      .refresh(userSubject: userSubject)
  }
}
