#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

/// Verification or encoding error returned by the organization roster contract.
public struct OrgRosterError: Error, Equatable, Sendable, CustomStringConvertible, LocalizedError {
  public enum Rule: String, Equatable, Sendable {
    case emptyChain = "empty_chain"
    case invalidEntry = "invalid_entry"
    /// A non-empty entry kind this verifier does not recognize; the app must be upgraded.
    case unknownEntryKind = "unknown_entry_kind"
    case wrongOrganization = "wrong_organization"
    case badSequence = "bad_sequence"
    case badPrevHash = "bad_prev_hash"
    case badSignature = "bad_signature"
    case invalidFound = "invalid_found"
    case unauthorizedSigner = "unauthorized_signer"
    case signerNotAdmin = "signer_not_admin"
    case signerRemoved = "signer_removed"
    case signerDeviceRevoked = "signer_device_revoked"
    case rosterUnavailable = "roster_unavailable"
    case memberAlreadyExists = "member_already_exists"
    case memberNotFound = "member_not_found"
    case lastAdmin = "last_admin"
    case rollback = "rollback"
    case fork = "fork"
    case invalidRefound = "invalid_refound"
    case untrustedRefound = "untrusted_refound"
  }

  public let rule: Rule
  public let seq: UInt64
  public let detail: String

  public init(rule: Rule, seq: UInt64 = 0, detail: String = "") {
    self.rule = rule
    self.seq = seq
    self.detail = detail
  }

  public var description: String {
    if rule == .unknownEntryKind {
      let headline =
        "Upgrade Bossanova on this machine: your organization roster uses a newer format"
      if detail.isEmpty {
        return "\(headline) (seq \(seq))"
      }
      return "\(headline) (seq \(seq): \(detail))"
    }
    if detail.isEmpty {
      return "orgroster: \(rule.rawValue) (seq \(seq))"
    }
    return "orgroster: \(rule.rawValue) (seq \(seq): \(detail))"
  }

  public var errorDescription: String? {
    description
  }
}

/// Pure cryptographic contract for per-organization signed member rosters,
/// ported from `lib/bossalib/contract/cloud/orgroster/orgroster.go`.
public enum OrgRoster {
  public static let domainEntry = Data("bossanova org roster v1\u{0}".utf8)
  public static let entryVersion: UInt8 = 1

  private static let hashSize = 32
  private static let signatureSize = 64
  private static let entryFieldCount = 11

  public enum Kind: String, Equatable, Hashable, Sendable, Codable {
    case found
    case addMember = "add_member"
    case setRole = "set_role"
    case removeMember = "remove_member"
    /// Re-founds the roster of an organization whose only member reset their device roster.
    case refound
  }

  public enum Role: String, Equatable, Hashable, Sendable, Codable {
    case admin
    case member
  }

  public struct Subject: Equatable, Sendable {
    public var userID: String
    public var role: Role?
    public var rosterRoot: Data

    public init(userID: String, role: Role? = nil, rosterRoot: Data = Data()) {
      self.userID = userID
      self.role = role
      self.rosterRoot = rosterRoot
    }
  }

  public struct Entry: Equatable, Sendable {
    public var version: UInt8
    public var organizationID: String
    public var seq: UInt64
    public var prevHash: Data
    public var kind: String
    public var subject: Subject
    public var createdAt: UInt64
    public var signerUserID: String
    public var signerDeviceID: String

    public init(
      version: UInt8 = OrgRoster.entryVersion,
      organizationID: String,
      seq: UInt64,
      prevHash: Data = Data(),
      kind: String,
      subject: Subject,
      createdAt: UInt64,
      signerUserID: String,
      signerDeviceID: String
    ) {
      self.version = version
      self.organizationID = organizationID
      self.seq = seq
      self.prevHash = prevHash
      self.kind = kind
      self.subject = subject
      self.createdAt = createdAt
      self.signerUserID = signerUserID
      self.signerDeviceID = signerDeviceID
    }

    public init(
      version: UInt8 = OrgRoster.entryVersion,
      organizationID: String,
      seq: UInt64,
      prevHash: Data = Data(),
      kind: Kind,
      subject: Subject,
      createdAt: UInt64,
      signerUserID: String,
      signerDeviceID: String
    ) {
      self.init(
        version: version,
        organizationID: organizationID,
        seq: seq,
        prevHash: prevHash,
        kind: kind.rawValue,
        subject: subject,
        createdAt: createdAt,
        signerUserID: signerUserID,
        signerDeviceID: signerDeviceID
      )
    }
  }

  public struct Record: Equatable, Sendable, Codable {
    public var entry: Data
    public var signature: Data

    public init(entry: Data, signature: Data) {
      self.entry = entry
      self.signature = signature
    }
  }

  public struct Head: Equatable, Sendable, Codable {
    public var seq: UInt64
    public var hash: Data

    public init(seq: UInt64, hash: Data) {
      self.seq = seq
      self.hash = hash
    }
  }

  public struct Member: Equatable, Sendable {
    public var userID: String
    public var role: Role
    public var rosterRoot: Data

    public init(userID: String, role: Role, rosterRoot: Data) {
      self.userID = userID
      self.role = role
      self.rosterRoot = rosterRoot
    }
  }

  /// The latest refound on a verified roster. Entries before it were signed by devices a reset
  /// revoked, so only their links and rules are replayed. It is valid only when the organization
  /// had exactly one active member who signs it as subject and admin from a device of their
  /// latest trusted reset, so a shared organization is never re-founded.
  public struct Refound: Equatable, Sendable {
    public var seq: UInt64
    public var hash: Data
    public var createdAt: UInt64
    public var userID: String
    public var deviceID: String
    /// The verifier's pinned head is below the refound: the roster projects no members until the
    /// new epoch is trusted.
    public var isPending: Bool

    public var head: Head { Head(seq: seq, hash: hash) }
  }

  public struct Roster: Equatable, Sendable {
    public let organizationID: String
    public let head: Head
    public let members: [Member]
    /// The latest refound when the verifier's pinned head has not trusted it.
    public let pendingRefound: Refound?
    private let membersByID: [String: Member]

    public init(organizationID: String, head: Head, members: [Member]) {
      var byID: [String: Member] = [:]
      byID.reserveCapacity(members.count)
      for member in members {
        byID[member.userID] = member
      }
      self.init(organizationID: organizationID, head: head, membersByID: byID)
    }

    fileprivate init(
      organizationID: String,
      head: Head,
      membersByID: [String: Member],
      pendingRefound: Refound? = nil
    ) {
      self.organizationID = organizationID
      self.head = head
      self.pendingRefound = pendingRefound
      // Nobody is a member of an epoch the verifier has not trusted.
      self.membersByID = pendingRefound == nil ? membersByID : [:]
      self.members = self.membersByID.values.sorted {
        $0.userID.utf8.lexicographicallyPrecedes($1.userID.utf8)
      }
    }

    public func role(of userID: String) -> (Role, Data)? {
      membersByID[userID].map { ($0.role, $0.rosterRoot) }
    }
  }

  /// Serializes `entry` into its canonical domain-separated framed bytes.
  /// A zero `version` defaults to `entryVersion` (1); any other non-current version is rejected.
  public static func encode(_ entry: Entry) throws -> Data {
    var normalized = entry
    if normalized.version == 0 {
      normalized.version = entryVersion
    }
    try validateEntry(normalized)

    var seqBytes = Data()
    seqBytes.appendUInt64(normalized.seq)
    var createdAtBytes = Data()
    createdAtBytes.appendUInt64(normalized.createdAt)

    let parts: [Data] = [
      Data([normalized.version]),
      Data(normalized.organizationID.utf8),
      seqBytes,
      normalized.prevHash,
      Data(normalized.kind.utf8),
      Data(normalized.subject.userID.utf8),
      Data((normalized.subject.role?.rawValue ?? "").utf8),
      normalized.subject.rosterRoot,
      createdAtBytes,
      Data(normalized.signerUserID.utf8),
      Data(normalized.signerDeviceID.utf8),
    ]

    var total = domainEntry.count
    for part in parts {
      guard UInt32(exactly: part.count) != nil else {
        throw OrgRosterError(rule: .invalidEntry, detail: "field length exceeds uint32")
      }
      total += 4 + part.count
    }

    var out = Data()
    out.reserveCapacity(total)
    out.append(domainEntry)
    for part in parts {
      out.appendField(part)
    }
    return out
  }

  /// Parses canonical organization roster entry bytes and validates common fields (plus operation
  /// fields for known kinds), deferring unknown-kind rejection until linkage and signatures verify.
  private static func decodeAllowingUnknownKind(_ raw: Data) throws -> Entry {
    let parts = try readFramedFields(raw)

    guard parts[0].count == 1 else {
      throw OrgRosterError(
        rule: .invalidEntry,
        detail: "version field length \(parts[0].count), want 1"
      )
    }
    let seq = try readUInt64(parts[2], fieldName: "seq")
    let createdAt = try readUInt64(parts[8], fieldName: "created_at")

    guard let organizationID = decodeUTF8(parts[1]) else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid organization_id")
    }
    guard let kindRaw = decodeUTF8(parts[4]) else {
      throw OrgRosterError(rule: .invalidEntry, detail: "unknown kind")
    }
    guard let subjectUserID = decodeUTF8(parts[5]) else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid subject user_id")
    }
    guard let roleRaw = decodeUTF8(parts[6]) else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid role")
    }
    guard let signerUserID = decodeUTF8(parts[9]) else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid signer_user_id")
    }
    guard let signerDeviceID = decodeUTF8(parts[10]) else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid signer_device_id")
    }

    let role: Role?
    if roleRaw.isEmpty {
      role = nil
    } else if let parsed = Role(rawValue: roleRaw) {
      role = parsed
    } else if !kindRaw.isEmpty, Kind(rawValue: kindRaw) == nil {
      role = nil
    } else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid role \(roleRaw)")
    }

    let entry = Entry(
      version: parts[0][parts[0].startIndex],
      organizationID: organizationID,
      seq: seq,
      prevHash: parts[3],
      kind: kindRaw,
      subject: Subject(userID: subjectUserID, role: role, rosterRoot: parts[7]),
      createdAt: createdAt,
      signerUserID: signerUserID,
      signerDeviceID: signerDeviceID
    )
    try validateCommonFields(entry)
    guard !entry.kind.isEmpty else {
      throw OrgRosterError(rule: .invalidEntry, detail: "empty kind")
    }
    if Kind(rawValue: entry.kind) != nil {
      try validateEntry(entry)
    }
    return entry
  }

  /// Strictly parses canonical organization roster entry bytes into an `Entry`.
  public static func decode(_ raw: Data) throws -> Entry {
    let entry = try decodeAllowingUnknownKind(raw)
    guard Kind(rawValue: entry.kind) != nil else {
      throw OrgRosterError(rule: .unknownEntryKind, detail: "unknown kind \(entry.kind)")
    }
    return entry
  }

  /// Returns the SHA-256 digest of an entry's canonical encoded bytes.
  public static func entryHash(_ canonical: Data) -> Data {
    Data(SHA256.hash(data: canonical))
  }

  /// Replays and cryptographically verifies an organization's member roster chain.
  ///
  /// When `pinned` is non-nil, the chain must reach `pinned.seq` and hash-chain to `pinned.hash`
  /// before entries at or below `pinned.seq` are replayed without re-checking user device rosters
  /// or Ed25519 signatures. Every entry after `pinned.seq` (or every entry when `pinned` is nil)
  /// is verified against `userRoster` and its Ed25519 signature.
  public static func verify(
    organizationID: String,
    records: [Record],
    pinned: Head? = nil,
    userRoster: (String, Data) throws -> VerifiedRoster?
  ) throws -> Roster {
    try verify(
      organizationID: organizationID,
      records: records,
      pinned: pinned,
      enforceRefoundSigner: false,
      trustRefoundBy: nil,
      userRoster: userRoster
    )
  }

  private static func verify(
    organizationID: String,
    records: [Record],
    pinned: Head?,
    enforceRefoundSigner: Bool,
    trustRefoundBy: String?,
    userRoster: (String, Data) throws -> VerifiedRoster?
  ) throws -> Roster {
    guard !organizationID.isEmpty else {
      throw OrgRosterError(rule: .wrongOrganization, seq: 0, detail: "empty organization_id")
    }
    if records.isEmpty {
      if let pinned {
        throw OrgRosterError(
          rule: .rollback,
          seq: 0,
          detail: "empty chain below pinned seq \(pinned.seq)"
        )
      }
      throw OrgRosterError(rule: .emptyChain, seq: 0, detail: "no records")
    }

    var state = VerifyState(
      capacity: records.count,
      rejectUntrustedRefound: pinned != nil && enforceRefoundSigner,
      trustRefoundBy: trustRefoundBy
    )
    var prevHash = Data()
    var startIndex = 0

    if let pinned {
      guard UInt64(records.count) > pinned.seq else {
        throw OrgRosterError(
          rule: .rollback,
          seq: UInt64(records.count),
          detail: "chain length \(records.count) does not reach pinned seq \(pinned.seq)"
        )
      }
      let pinnedEnd = Int(pinned.seq)
      let (pinnedEntries, pinnedHash) = try verifyPinnedPrefix(
        organizationID: organizationID,
        prefix: records[0...pinnedEnd],
        pinned: pinned
      )
      let emptyRecord = Record(entry: Data(), signature: Data())
      for entry in pinnedEntries {
        try state.apply(entry: entry, record: emptyRecord, userRoster: { _, _ in nil }, mode: .pinnedPrefix)
      }
      prevHash = pinnedHash
      startIndex = pinnedEnd + 1
    }

    // Entries before the latest refound belong to an earlier epoch whose signing devices a reset
    // revoked; they are replayed for their links and rules only. If any earlier record before the
    // refound fails decoding or has an unknown kind, verification will abort before reaching the
    // refound, so do not skip preceding signature checks.
    var epoch = (startIndex..<records.count).last { index in
      (try? decode(records[index].entry))?.kind == Kind.refound.rawValue
    }
    if let refoundIndex = epoch {
      let hasUnreachablePredecessor = (startIndex..<refoundIndex).contains { index in
        guard let decoded = try? decodeAllowingUnknownKind(records[index].entry) else {
          return true
        }
        return Kind(rawValue: decoded.kind) == nil
      }
      if hasUnreachablePredecessor {
        epoch = nil
      }
    }
    for index in startIndex..<records.count {
      let seq = UInt64(index)
      let record = records[index]
      let entry = try decodeAndCheckLink(
        organizationID: organizationID,
        seq: seq,
        prevHash: prevHash,
        record: record
      )
      let mode: ApplyMode = epoch.map { index >= $0 ? .verify : .replayOnly } ?? .verify
      try state.apply(entry: entry, record: record, userRoster: userRoster, mode: mode)
      prevHash = entryHash(record.entry)
      if index == epoch, pinned != nil {
        let trusted = trustRefoundBy.map { !$0.isEmpty && $0 == entry.signerUserID } ?? false
        if !trusted {
          state.pendingRefound = Refound(
            seq: seq,
            hash: prevHash,
            createdAt: entry.createdAt,
            userID: entry.signerUserID,
            deviceID: entry.signerDeviceID,
            isPending: true
          )
        }
      }
    }

    return Roster(
      organizationID: organizationID,
      head: Head(seq: UInt64(records.count - 1), hash: prevHash),
      membersByID: state.active,
      pendingRefound: state.pendingRefound
    )
  }

  /// Verifies the roster as `memberUserID`'s own client does. A refound past the pin is the same
  /// pending epoch as the device roster reset behind it: the member trusts it only when they signed
  /// it, which `verify` accepted only from a device of their own trusted reset. A refound by anyone
  /// else stays untrusted.
  public static func verifyAsMember(
    organizationID: String,
    records: [Record],
    pinned: Head? = nil,
    memberUserID: String,
    userRoster: (String, Data) throws -> VerifiedRoster?
  ) throws -> Roster {
    let roster = try verify(
      organizationID: organizationID,
      records: records,
      pinned: pinned,
      enforceRefoundSigner: true,
      trustRefoundBy: memberUserID,
      userRoster: userRoster
    )
    if let pending = roster.pendingRefound {
      throw OrgRosterError(
        rule: .untrustedRefound,
        seq: pending.seq,
        detail: "re-founded by \(pending.userID)"
      )
    }
    return roster
  }

  private static func verifyPinnedPrefix(
    organizationID: String,
    prefix: ArraySlice<Record>,
    pinned: Head
  ) throws -> ([Entry], Data) {
    var entries: [Entry] = []
    entries.reserveCapacity(prefix.count)
    var prevHash = Data()

    for (offset, record) in prefix.enumerated() {
      let seq = UInt64(offset)
      let entry = try decodeAndCheckLink(
        organizationID: organizationID,
        seq: seq,
        prevHash: prevHash,
        record: record
      )
      entries.append(entry)
      prevHash = entryHash(record.entry)
    }

    guard prevHash == pinned.hash else {
      throw OrgRosterError(
        rule: .fork,
        seq: pinned.seq,
        detail: "entry hash at pinned seq does not match pinned hash"
      )
    }
    return (entries, prevHash)
  }

  private static func decodeAndCheckLink(
    organizationID: String,
    seq: UInt64,
    prevHash: Data,
    record: Record
  ) throws -> Entry {
    let entry: Entry
    do {
      entry = try decodeAllowingUnknownKind(record.entry)
    } catch let error as OrgRosterError {
      throw OrgRosterError(rule: error.rule, seq: seq, detail: error.detail)
    }

    guard entry.organizationID == organizationID else {
      throw OrgRosterError(
        rule: .wrongOrganization,
        seq: seq,
        detail: "got \(entry.organizationID), want \(organizationID)"
      )
    }
    guard entry.seq == seq else {
      throw OrgRosterError(
        rule: .badSequence,
        seq: seq,
        detail: "got seq \(entry.seq), want \(seq)"
      )
    }
    if seq == 0 {
      guard entry.prevHash.isEmpty else {
        throw OrgRosterError(rule: .badPrevHash, seq: seq, detail: "found prev_hash must be empty")
      }
    } else {
      guard entry.prevHash == prevHash else {
        throw OrgRosterError(rule: .badPrevHash, seq: seq, detail: "prev_hash mismatch")
      }
    }
    guard record.signature.count == signatureSize else {
      throw OrgRosterError(
        rule: .badSignature,
        seq: seq,
        detail: "signature length \(record.signature.count), want \(signatureSize)"
      )
    }
    return entry
  }

  private static func verifySignerDevice(
    seq: UInt64,
    userRoster: (String, Data) throws -> VerifiedRoster?,
    userID: String,
    rosterRoot: Data,
    deviceID: String,
    record: Record
  ) throws -> (VerifiedRoster, RosterDevice) {
    let resolved: VerifiedRoster?
    do {
      resolved = try userRoster(userID, rosterRoot)
    } catch RosterError.unknownEntryKind {
      throw RosterError.unknownEntryKind
    } catch {
      throw OrgRosterError(
        rule: .rosterUnavailable,
        seq: seq,
        detail: "user \(userID) roster lookup failed: \(error)"
      )
    }

    guard let roster = resolved else {
      throw OrgRosterError(
        rule: .rosterUnavailable,
        seq: seq,
        detail: "user \(userID) roster returned nil"
      )
    }
    guard roster.userScope == userID else {
      throw OrgRosterError(
        rule: .rosterUnavailable,
        seq: seq,
        detail: "user \(userID) roster has scope \(roster.userScope)"
      )
    }
    guard roster.genesisHash == rosterRoot else {
      throw OrgRosterError(
        rule: .rosterUnavailable,
        seq: seq,
        detail: "user \(userID) roster genesis hash mismatch"
      )
    }

    let device: RosterDevice
    if let active = roster.devices.first(where: { $0.id == deviceID && $0.isActive }) {
      device = active
    } else if roster.devices.contains(where: { $0.id == deviceID && $0.isPending }) {
      throw OrgRosterError(
        rule: .unauthorizedSigner,
        seq: seq,
        detail: "device \(deviceID) of user \(userID) was added by a reset this verifier has not trusted"
      )
    } else if roster.devices.contains(where: { $0.id == deviceID && !$0.isActive }) {
      throw OrgRosterError(
        rule: .signerDeviceRevoked,
        seq: seq,
        detail: "device \(deviceID) of user \(userID) is revoked"
      )
    } else {
      throw OrgRosterError(
        rule: .unauthorizedSigner,
        seq: seq,
        detail: "device \(deviceID) not found on roster of user \(userID)"
      )
    }

    guard device.canSign else {
      throw OrgRosterError(
        rule: .unauthorizedSigner,
        seq: seq,
        detail: "device \(deviceID) of user \(userID) cannot sign organization roster entries"
      )
    }

    guard
      let pubKey = try? Curve25519.Signing.PublicKey(rawRepresentation: device.signingPub),
      pubKey.isValidSignature(record.signature, for: record.entry)
    else {
      throw OrgRosterError(
        rule: .badSignature,
        seq: seq,
        detail: "invalid signature by \(userID) device \(deviceID)"
      )
    }
    return (roster, device)
  }

  private enum ApplyMode {
    case verify
    case pinnedPrefix
    case replayOnly
  }

  private struct VerifyState {
    var active: [String: Member]
    var removed: Set<String> = []
    var adminCount = 0
    var pendingRefound: Refound?
    let rejectUntrustedRefound: Bool
    let trustRefoundBy: String?

    init(
      capacity: Int,
      rejectUntrustedRefound: Bool = false,
      trustRefoundBy: String? = nil
    ) {
      active = Dictionary(minimumCapacity: capacity)
      self.rejectUntrustedRefound = rejectUntrustedRefound
      self.trustRefoundBy = trustRefoundBy
    }

    mutating func apply(
      entry: Entry,
      record: Record,
      userRoster: (String, Data) throws -> VerifiedRoster?,
      mode: ApplyMode
    ) throws {
      let checkSig = (mode == .verify)
      switch Kind(rawValue: entry.kind) {
      case .found:
        try applyFound(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      case .addMember:
        try applyAddMember(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      case .setRole:
        try applySetRole(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      case .removeMember:
        try applyRemoveMember(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      case .refound:
        try applyRefound(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      case nil:
        if entry.kind.isEmpty {
          throw OrgRosterError(rule: .invalidEntry, seq: entry.seq, detail: "empty kind")
        }
        guard entry.seq > 0 else {
          throw OrgRosterError(
            rule: .invalidFound,
            seq: entry.seq,
            detail: "first entry kind \(entry.kind), want found"
          )
        }
        if let pending = pendingRefound, pending.isPending {
          throw OrgRosterError(
            rule: .untrustedRefound,
            seq: pending.seq,
            detail: "re-founded by \(pending.userID)"
          )
        }
        try authorizeAdminSigner(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
        guard mode != .replayOnly else {
          throw OrgRosterError(
            rule: .invalidEntry,
            seq: entry.seq,
            detail: "unverified unknown kind \(entry.kind)"
          )
        }
        throw OrgRosterError(rule: .unknownEntryKind, seq: entry.seq, detail: "unknown kind \(entry.kind)")
      }
    }

    private mutating func applyRefound(
      entry: Entry,
      record: Record,
      userRoster: (String, Data) throws -> VerifiedRoster?,
      checkSig: Bool
    ) throws {
      guard entry.subject.role == .admin, entry.signerUserID == entry.subject.userID else {
        throw OrgRosterError(
          rule: .invalidRefound,
          seq: entry.seq,
          detail: "a refound names its own signer as admin"
        )
      }
      guard active.count == 1, active[entry.signerUserID] != nil else {
        throw OrgRosterError(
          rule: .invalidRefound,
          seq: entry.seq,
          detail: "signer \(entry.signerUserID) is not the organization's only member"
        )
      }
      let root = entry.subject.rosterRoot
      if checkSig {
        if rejectUntrustedRefound {
          let trusted = trustRefoundBy.map { !$0.isEmpty && $0 == entry.signerUserID } ?? false
          if !trusted {
            throw OrgRosterError(
              rule: .untrustedRefound,
              seq: entry.seq,
              detail: "re-founded by \(entry.signerUserID)"
            )
          }
        }
        let (roster, device) = try OrgRoster.verifySignerDevice(
          seq: entry.seq,
          userRoster: userRoster,
          userID: entry.signerUserID,
          rosterRoot: root,
          deviceID: entry.signerDeviceID,
          record: record
        )
        let epoch = roster.resets.last(where: { !$0.isPending })?.seq ?? 0
        guard epoch > 0, device.addedSeq >= epoch else {
          throw OrgRosterError(
            rule: .invalidRefound,
            seq: entry.seq,
            detail: "device \(entry.signerDeviceID) was not added by or after a trusted reset"
          )
        }
      }
      active = [entry.subject.userID: Member(userID: entry.subject.userID, role: .admin, rosterRoot: root)]
      adminCount = 1
    }

    private mutating func applyFound(
      entry: Entry,
      record: Record,
      userRoster: (String, Data) throws -> VerifiedRoster?,
      checkSig: Bool
    ) throws {
      guard entry.seq == 0 else {
        throw OrgRosterError(rule: .invalidFound, seq: entry.seq, detail: "found must be at seq 0")
      }
      guard entry.subject.role == .admin else {
        throw OrgRosterError(rule: .invalidFound, seq: entry.seq, detail: "founder role must be admin")
      }
      guard entry.signerUserID == entry.subject.userID else {
        throw OrgRosterError(
          rule: .invalidFound,
          seq: entry.seq,
          detail: "founder signer \(entry.signerUserID) must equal subject \(entry.subject.userID)"
        )
      }
      let root = entry.subject.rosterRoot
      if checkSig {
        _ = try OrgRoster.verifySignerDevice(
          seq: entry.seq,
          userRoster: userRoster,
          userID: entry.signerUserID,
          rosterRoot: root,
          deviceID: entry.signerDeviceID,
          record: record
        )
      }
      active[entry.subject.userID] = Member(
        userID: entry.subject.userID,
        role: .admin,
        rosterRoot: root
      )
      adminCount = 1
    }

    private mutating func applyAddMember(
      entry: Entry,
      record: Record,
      userRoster: (String, Data) throws -> VerifiedRoster?,
      checkSig: Bool
    ) throws {
      try authorizeAdminSigner(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      guard active[entry.subject.userID] == nil else {
        throw OrgRosterError(
          rule: .memberAlreadyExists,
          seq: entry.seq,
          detail: "user \(entry.subject.userID) is already active"
        )
      }
      guard let role = entry.subject.role else {
        throw OrgRosterError(rule: .invalidEntry, seq: entry.seq, detail: "invalid role")
      }
      active[entry.subject.userID] = Member(
        userID: entry.subject.userID,
        role: role,
        rosterRoot: entry.subject.rosterRoot
      )
      removed.remove(entry.subject.userID)
      if role == .admin {
        adminCount += 1
      }
    }

    private mutating func applySetRole(
      entry: Entry,
      record: Record,
      userRoster: (String, Data) throws -> VerifiedRoster?,
      checkSig: Bool
    ) throws {
      try authorizeAdminSigner(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      guard var member = active[entry.subject.userID] else {
        throw OrgRosterError(
          rule: .memberNotFound,
          seq: entry.seq,
          detail: "user \(entry.subject.userID) is not an active member"
        )
      }
      guard let newRole = entry.subject.role else {
        throw OrgRosterError(rule: .invalidEntry, seq: entry.seq, detail: "invalid role")
      }
      if member.role == .admin && newRole == .member {
        guard adminCount > 1 else {
          throw OrgRosterError(
            rule: .lastAdmin,
            seq: entry.seq,
            detail: "cannot demote last admin \(entry.subject.userID)"
          )
        }
        adminCount -= 1
      } else if member.role == .member && newRole == .admin {
        adminCount += 1
      }
      member.role = newRole
      active[entry.subject.userID] = member
    }

    private mutating func applyRemoveMember(
      entry: Entry,
      record: Record,
      userRoster: (String, Data) throws -> VerifiedRoster?,
      checkSig: Bool
    ) throws {
      try authorizeAdminSigner(entry: entry, record: record, userRoster: userRoster, checkSig: checkSig)
      guard let member = active[entry.subject.userID] else {
        throw OrgRosterError(
          rule: .memberNotFound,
          seq: entry.seq,
          detail: "user \(entry.subject.userID) is not an active member"
        )
      }
      if member.role == .admin {
        guard adminCount > 1 else {
          throw OrgRosterError(
            rule: .lastAdmin,
            seq: entry.seq,
            detail: "cannot remove last admin \(entry.subject.userID)"
          )
        }
        adminCount -= 1
      }
      active.removeValue(forKey: entry.subject.userID)
      removed.insert(entry.subject.userID)
    }

    private func authorizeAdminSigner(
      entry: Entry,
      record: Record,
      userRoster: (String, Data) throws -> VerifiedRoster?,
      checkSig: Bool
    ) throws {
      guard let signer = active[entry.signerUserID] else {
        if removed.contains(entry.signerUserID) {
          throw OrgRosterError(
            rule: .signerRemoved,
            seq: entry.seq,
            detail: "signer \(entry.signerUserID) was removed"
          )
        }
        throw OrgRosterError(
          rule: .unauthorizedSigner,
          seq: entry.seq,
          detail: "unknown signer \(entry.signerUserID)"
        )
      }
      guard signer.role == .admin else {
        throw OrgRosterError(
          rule: .signerNotAdmin,
          seq: entry.seq,
          detail: "signer \(entry.signerUserID) holds role \(signer.role.rawValue)"
        )
      }
      guard checkSig else { return }
      _ = try OrgRoster.verifySignerDevice(
        seq: entry.seq,
        userRoster: userRoster,
        userID: entry.signerUserID,
        rosterRoot: signer.rosterRoot,
        deviceID: entry.signerDeviceID,
        record: record
      )
    }
  }

  private static func decodeUTF8(_ data: Data) -> String? {
    String(validating: data, as: UTF8.self)
  }

  private static func readUInt64(_ data: Data, fieldName: String) throws -> UInt64 {
    guard data.count == 8 else {
      throw OrgRosterError(
        rule: .invalidEntry,
        detail: "\(fieldName) field length \(data.count), want 8"
      )
    }
    var value: UInt64 = 0
    for byte in data {
      value = (value << 8) | UInt64(byte)
    }
    return value
  }

  private static func readFramedFields(_ raw: Data) throws -> [Data] {
    guard raw.count >= domainEntry.count, raw.prefix(domainEntry.count) == domainEntry else {
      throw OrgRosterError(rule: .invalidEntry, detail: "wrong domain prefix")
    }
    var offset = raw.startIndex + domainEntry.count
    let end = raw.endIndex
    var parts: [Data] = []
    parts.reserveCapacity(entryFieldCount)

    for idx in 0..<entryFieldCount {
      guard end - offset >= 4 else {
        throw OrgRosterError(rule: .invalidEntry, detail: "truncated length for field \(idx)")
      }
      let size =
        (UInt64(raw[offset]) << 24)
        | (UInt64(raw[offset + 1]) << 16)
        | (UInt64(raw[offset + 2]) << 8)
        | UInt64(raw[offset + 3])
      offset += 4
      guard size <= UInt64(end - offset) else {
        throw OrgRosterError(rule: .invalidEntry, detail: "truncated payload for field \(idx)")
      }
      let count = Int(size)
      parts.append(Data(raw[offset..<(offset + count)]))
      offset += count
    }

    guard offset == end else {
      throw OrgRosterError(rule: .invalidEntry, detail: "\(end - offset) trailing bytes")
    }
    return parts
  }

  private static func validateEntry(_ entry: Entry) throws {
    try validateCommonFields(entry)
    switch Kind(rawValue: entry.kind) {
    case .found:
      guard entry.seq == 0 else {
        throw OrgRosterError(rule: .invalidEntry, detail: "found must have seq 0")
      }
      try validateMemberRoleAndRoot(entry.subject)
    case .addMember:
      guard entry.seq > 0 else {
        throw OrgRosterError(rule: .invalidEntry, detail: "add_member must have seq > 0")
      }
      try validateMemberRoleAndRoot(entry.subject)
    case .refound:
      guard entry.seq > 0 else {
        throw OrgRosterError(rule: .invalidEntry, detail: "refound must have seq > 0")
      }
      try validateMemberRoleAndRoot(entry.subject)
    case .setRole:
      guard entry.seq > 0 else {
        throw OrgRosterError(rule: .invalidEntry, detail: "set_role must have seq > 0")
      }
      guard entry.subject.role != nil else {
        throw OrgRosterError(rule: .invalidEntry, detail: "invalid role")
      }
      guard entry.subject.rosterRoot.isEmpty else {
        throw OrgRosterError(rule: .invalidEntry, detail: "set_role must leave roster_root empty")
      }
    case .removeMember:
      guard entry.seq > 0 else {
        throw OrgRosterError(rule: .invalidEntry, detail: "remove_member must have seq > 0")
      }
      guard entry.subject.role == nil && entry.subject.rosterRoot.isEmpty else {
        throw OrgRosterError(
          rule: .invalidEntry,
          detail: "remove_member must leave role and roster_root empty"
        )
      }
    case nil:
      if entry.kind.isEmpty {
        throw OrgRosterError(rule: .invalidEntry, detail: "empty kind")
      }
      throw OrgRosterError(rule: .unknownEntryKind, detail: "unknown kind \(entry.kind)")
    }
  }

  private static func validateCommonFields(_ entry: Entry) throws {
    guard entry.version == entryVersion else {
      throw OrgRosterError(rule: .invalidEntry, detail: "unsupported version \(entry.version)")
    }
    guard !entry.organizationID.isEmpty else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid organization_id")
    }
    guard !entry.subject.userID.isEmpty else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid subject user_id")
    }
    guard !entry.signerUserID.isEmpty else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid signer_user_id")
    }
    guard !entry.signerDeviceID.isEmpty else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid signer_device_id")
    }
    if entry.seq == 0 {
      guard entry.prevHash.isEmpty else {
        throw OrgRosterError(rule: .invalidEntry, detail: "found prev_hash must be empty")
      }
    } else {
      guard entry.prevHash.count == hashSize else {
        throw OrgRosterError(
          rule: .invalidEntry,
          detail: "prev_hash length \(entry.prevHash.count), want \(hashSize)"
        )
      }
    }
  }

  private static func validateMemberRoleAndRoot(_ subject: Subject) throws {
    guard subject.role != nil else {
      throw OrgRosterError(rule: .invalidEntry, detail: "invalid role")
    }
    guard subject.rosterRoot.count == hashSize else {
      throw OrgRosterError(
        rule: .invalidEntry,
        detail: "roster_root length \(subject.rosterRoot.count), want \(hashSize)"
      )
    }
  }
}
