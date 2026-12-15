#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

/// Error codes returned by roster encoding, verification and client-side consistency checks.
public enum RosterError: String, Error, Equatable, Sendable {
  case emptyChain = "empty_chain"
  case invalidEntry = "invalid_entry"
  case wrongUserScope = "wrong_user_scope"
  case badSequence = "bad_sequence"
  case badPrevHash = "bad_prev_hash"
  case badSignature = "bad_signature"
  case invalidGenesis = "invalid_genesis"
  case unauthorizedSigner = "unauthorized_signer"
  case signerRevoked = "signer_revoked"
  case recoveryNotAllowed = "recovery_not_allowed"
  case noRecoveryKey = "no_recovery_key"
  case deviceIDMismatch = "device_id_mismatch"
  case duplicateDevice = "duplicate_device"
  case duplicateCloudID = "duplicate_cloud_id"
  case deviceNotFound = "device_not_found"
  case alreadyRevoked = "already_revoked"
  case rollback = "rollback"
  case sealingKeyAlreadySet = "sealing_key_already_set"
  case headMismatch = "head_mismatch"
  case storageChanged = "storage_changed"
  case deviceKeyMismatch = "device_key_mismatch"
}

/// The operation performed by a single roster log entry.
public enum RosterEntryKind: String, Sendable, Equatable, Hashable, Codable {
  case genesis
  case add
  case revoke
  case setRecovery = "set_recovery"
  /// Publishes the sealing key of an active device whose entry has none, signed by that device.
  case setSealing = "set_sealing"
}

/// The platform or role of a device on the roster.
public enum RosterDeviceKind: String, Sendable, Equatable, Hashable, Codable {
  case daemon
  case browser
  case cli
  case mac
  case hostedService = "hosted-service"

  /// Whether devices of this kind are permitted to hold signing authority.
  public var canSign: Bool {
    self != .hostedService
  }
}

/// The decoded form of a single canonical roster log entry.
public struct RosterEntry: Sendable, Equatable {
  public var version: UInt8
  public var userScope: String
  public var seq: UInt64
  public var prevHash: Data
  public var kind: RosterEntryKind
  public var deviceID: String
  public var deviceKind: RosterDeviceKind?
  public var label: String
  public var signingPub: Data
  public var sealingPub: Data
  public var cloudID: String
  public var recoveryPub: Data
  public var createdAt: UInt64
  public var signer: String

  public init(
    version: UInt8 = DeviceRoster.entryVersion,
    userScope: String,
    seq: UInt64,
    prevHash: Data = Data(),
    kind: RosterEntryKind,
    deviceID: String = "",
    deviceKind: RosterDeviceKind? = nil,
    label: String = "",
    signingPub: Data = Data(),
    sealingPub: Data = Data(),
    cloudID: String = "",
    recoveryPub: Data = Data(),
    createdAt: UInt64,
    signer: String
  ) {
    self.version = version
    self.userScope = userScope
    self.seq = seq
    self.prevHash = prevHash
    self.kind = kind
    self.deviceID = deviceID
    self.deviceKind = deviceKind
    self.label = label
    self.signingPub = signingPub
    self.sealingPub = sealingPub
    self.cloudID = cloudID
    self.recoveryPub = recoveryPub
    self.createdAt = createdAt
    self.signer = signer
  }
}

/// A canonical encoded entry paired with its detached Ed25519 signature.
public struct RosterRecord: Sendable, Equatable, Codable {
  public var entry: Data
  public var signature: Data

  public init(entry: Data, signature: Data) {
    self.entry = entry
    self.signature = signature
  }
}

/// A specific sequence position and entry hash in a roster chain.
public struct RosterHead: Sendable, Equatable, Codable {
  public var seq: UInt64
  public var hash: Data

  public init(seq: UInt64, hash: Data) {
    self.seq = seq
    self.hash = hash
  }
}

/// Projected state of a device on a verified roster.
public struct RosterDevice: Sendable, Equatable {
  public var id: String
  public var kind: RosterDeviceKind
  public var label: String
  public var signingPub: Data
  public var sealingPub: Data
  public var cloudID: String
  public var isActive: Bool
  public var addedSeq: UInt64
  public var addedAt: UInt64
  public var revokedSeq: UInt64?
  public var addedBy: String

  public init(
    id: String,
    kind: RosterDeviceKind,
    label: String,
    signingPub: Data,
    sealingPub: Data,
    cloudID: String,
    isActive: Bool,
    addedSeq: UInt64,
    addedAt: UInt64,
    revokedSeq: UInt64? = nil,
    addedBy: String
  ) {
    self.id = id
    self.kind = kind
    self.label = label
    self.signingPub = signingPub
    self.sealingPub = sealingPub
    self.cloudID = cloudID
    self.isActive = isActive
    self.addedSeq = addedSeq
    self.addedAt = addedAt
    self.revokedSeq = revokedSeq
    self.addedBy = addedBy
  }

  /// Whether this device is active, holds a 32-byte Ed25519 signing key, and has a signing-capable kind.
  public var canSign: Bool {
    isActive && kind.canSign && signingPub.count == DeviceRoster.keySize
  }
}

/// Verified projection of a user's signed device roster chain.
public struct VerifiedRoster: Sendable, Equatable {
  public let userScope: String
  public let genesisHash: Data
  public let head: RosterHead
  public let devices: [RosterDevice]
  public let recoveryPub: Data

  public init(
    userScope: String,
    genesisHash: Data,
    head: RosterHead,
    devices: [RosterDevice],
    recoveryPub: Data = Data()
  ) {
    self.userScope = userScope
    self.genesisHash = genesisHash
    self.head = head
    self.devices = devices
    self.recoveryPub = recoveryPub
  }

  /// The device whose signature admitted `device` to the roster, when a signing device signed it.
  public func admittingDevice(for device: RosterDevice) -> RosterDevice? {
    guard let signer = devices.first(where: { $0.id == device.addedBy }),
      signer.signingPub.count == DeviceRoster.keySize
    else {
      return nil
    }
    return signer
  }

  /// The roster device IDs trusted from `thisDevice` through its own admission.
  ///
  /// Empty unless `thisDevice` is active with kind `.mac` or `.browser`, and the device that signed
  /// its add entry is active and holds a signing public key in `authenticated`. That admitter starts
  /// the set; walking devices in `addedSeq` order, a device joins when its `addedBy` is in the set
  /// and still active. The recovery key never anchors.
  public func anchoredDevices(from thisDevice: RosterDevice?, authenticated: [Data]) -> Set<String> {
    guard let thisDevice, thisDevice.isActive,
      thisDevice.kind == .mac || thisDevice.kind == .browser
    else {
      return []
    }
    guard let admitter = admittingDevice(for: thisDevice),
      admitter.isActive,
      authenticated.contains(admitter.signingPub)
    else {
      return []
    }
    var trusted: Set<String> = [admitter.id]
    let active = Set(devices.filter(\.isActive).map(\.id))
    for device in devices.sorted(by: { $0.addedSeq < $1.addedSeq }) {
      if trusted.contains(device.addedBy) && active.contains(device.addedBy) {
        trusted.insert(device.id)
      }
    }
    return trusted
  }

  /// Looks up this device on the roster by its signing and sealing public keys.
  ///
  /// Returns `nil` when absent. Throws `RosterError.deviceKeyMismatch` if a `.mac` or `.browser`
  /// device with the derived ID exists on the roster with a different signing key or a non-empty
  /// sealing key that does not match `sealingPublicKey`.
  public func device(signingPublicKey: Data, sealingPublicKey: Data) throws -> RosterDevice? {
    let id = try DeviceRoster.deviceID(signingPublicKey)
    guard
      let found = devices.first(where: {
        $0.id == id && ($0.kind == .mac || $0.kind == .browser)
      })
    else {
      return nil
    }
    guard found.signingPub == signingPublicKey else {
      throw RosterError.deviceKeyMismatch
    }
    if !found.sealingPub.isEmpty, found.sealingPub != sealingPublicKey {
      throw RosterError.deviceKeyMismatch
    }
    return found
  }
}

/// Canonical encoding, hashing and identifier derivation for the device roster contract.
public enum DeviceRoster {
  public static let entryVersion: UInt8 = 1
  public static let recoverySigner = "recovery"

  public static let domainDeviceID = "bossanova device id v1\u{0}"
  public static let domainLegacyDeviceID = "bossanova legacy device id v1\u{0}"
  public static let domainFingerprint = "bossanova device v1\u{0}"
  public static let domainEntry = "bossanova device roster v1\u{0}"

  static let keySize = 32
  static let hashSize = 32
  static let signatureSize = 64
  private static let entryFieldCount = 14

  /// Derives the canonical device identifier (`dev_...`) from a 32-byte Ed25519 signing public key.
  public static func deviceID(_ signingPublicKey: Data) throws -> String {
    guard signingPublicKey.count == keySize else { throw RosterError.invalidEntry }
    return formatDeviceID(domain: domainDeviceID, key: signingPublicKey)
  }

  /// Derives the legacy device identifier (`dev_...`) from a 32-byte X25519 sealing public key.
  public static func legacyDeviceID(_ sealingPublicKey: Data) throws -> String {
    guard sealingPublicKey.count == keySize else { throw RosterError.invalidEntry }
    return formatDeviceID(domain: domainLegacyDeviceID, key: sealingPublicKey)
  }

  /// Returns the SHA-256 digest of a canonical encoded entry.
  public static func entryHash(_ canonical: Data) -> Data {
    Data(SHA256.hash(data: canonical))
  }

  /// Serializes `entry` into its canonical framed byte representation.
  /// A zero `version` defaults to `entryVersion` (1); any other non-current version is rejected.
  public static func encode(_ entry: RosterEntry) throws -> Data {
    var normalized = entry
    if normalized.version == 0 {
      normalized.version = entryVersion
    }
    try validateEntry(normalized)

    var seqBytes = Data()
    seqBytes.appendUInt64(normalized.seq)
    var createdAtBytes = Data()
    createdAtBytes.appendUInt64(normalized.createdAt)

    var framed = Data(domainEntry.utf8)
    framed.appendField(Data([normalized.version]))
    framed.appendField(Data(normalized.userScope.utf8))
    framed.appendField(seqBytes)
    framed.appendField(normalized.prevHash)
    framed.appendField(Data(normalized.kind.rawValue.utf8))
    framed.appendField(Data(normalized.deviceID.utf8))
    framed.appendField(Data((normalized.deviceKind?.rawValue ?? "").utf8))
    framed.appendField(Data(normalized.label.utf8))
    framed.appendField(normalized.signingPub)
    framed.appendField(normalized.sealingPub)
    framed.appendField(Data(normalized.cloudID.utf8))
    framed.appendField(normalized.recoveryPub)
    framed.appendField(createdAtBytes)
    framed.appendField(Data(normalized.signer.utf8))
    return framed
  }

  /// Strictly parses canonical roster entry bytes into a validated `RosterEntry`.
  public static func decode(_ raw: Data) throws -> RosterEntry {
    let fields = try unframe(raw, domain: domainEntry, fieldCount: entryFieldCount)
    guard fields[0].count == 1 else { throw RosterError.invalidEntry }
    let seq = try readUInt64(fields[2])
    let createdAt = try readUInt64(fields[12])

    guard
      let userScope = decodeUTF8(fields[1]),
      let kindRaw = decodeUTF8(fields[4]),
      let kind = RosterEntryKind(rawValue: kindRaw),
      let deviceID = decodeUTF8(fields[5]),
      let deviceKindRaw = decodeUTF8(fields[6]),
      let label = decodeUTF8(fields[7]),
      let cloudID = decodeUTF8(fields[10]),
      let signer = decodeUTF8(fields[13])
    else {
      throw RosterError.invalidEntry
    }

    let deviceKind: RosterDeviceKind?
    if deviceKindRaw.isEmpty {
      deviceKind = nil
    } else if let parsed = RosterDeviceKind(rawValue: deviceKindRaw) {
      deviceKind = parsed
    } else {
      throw RosterError.invalidEntry
    }

    let entry = RosterEntry(
      version: fields[0][fields[0].startIndex],
      userScope: userScope,
      seq: seq,
      prevHash: fields[3],
      kind: kind,
      deviceID: deviceID,
      deviceKind: deviceKind,
      label: label,
      signingPub: fields[8],
      sealingPub: fields[9],
      cloudID: cloudID,
      recoveryPub: fields[11],
      createdAt: createdAt,
      signer: signer
    )
    try validateEntry(entry)
    return entry
  }

  private static func formatDeviceID(domain: String, key: Data) -> String {
    var hasher = SHA256()
    hasher.update(data: Data(domain.utf8))
    hasher.update(data: key)
    let digest = Data(hasher.finalize())
    return "dev_" + Fingerprint.base32(Data(digest.prefix(16))).lowercased()
  }

  static func decodeUTF8(_ data: Data) -> String? {
    String(validating: data, as: UTF8.self)
  }

  private static func readUInt64(_ data: Data) throws -> UInt64 {
    guard data.count == 8 else { throw RosterError.invalidEntry }
    var value: UInt64 = 0
    for byte in data {
      value = (value << 8) | UInt64(byte)
    }
    return value
  }

  static func unframe(_ raw: Data, domain: String, fieldCount: Int) throws -> [Data] {
    let prefix = Data(domain.utf8)
    guard raw.count >= prefix.count, raw.prefix(prefix.count) == prefix else {
      throw RosterError.invalidEntry
    }
    var offset = raw.startIndex + prefix.count
    let end = raw.endIndex
    var fields: [Data] = []
    fields.reserveCapacity(fieldCount)
    for _ in 0..<fieldCount {
      guard end - offset >= 4 else { throw RosterError.invalidEntry }
      let length =
        (UInt64(raw[offset]) << 24)
        | (UInt64(raw[offset + 1]) << 16)
        | (UInt64(raw[offset + 2]) << 8)
        | UInt64(raw[offset + 3])
      offset += 4
      guard length <= UInt64(end - offset) else { throw RosterError.invalidEntry }
      let count = Int(length)
      fields.append(Data(raw[offset..<(offset + count)]))
      offset += count
    }
    guard offset == end else { throw RosterError.invalidEntry }
    return fields
  }

  private static func validateEntry(_ entry: RosterEntry) throws {
    try validateCommonFields(entry)
    switch entry.kind {
    case .genesis:
      try validateGenesisFields(entry)
    case .add:
      try validateAddFields(entry)
    case .revoke:
      try validateRevokeFields(entry)
    case .setRecovery:
      try validateSetRecoveryFields(entry)
    case .setSealing:
      try validateSetSealingFields(entry)
    }
  }

  private static func validateCommonFields(_ e: RosterEntry) throws {
    guard e.version == entryVersion else { throw RosterError.invalidEntry }
    guard !e.userScope.isEmpty else { throw RosterError.invalidEntry }
    guard !e.signer.isEmpty else { throw RosterError.invalidEntry }
    if e.seq == 0 {
      guard e.prevHash.isEmpty else { throw RosterError.invalidEntry }
    } else {
      guard e.prevHash.count == hashSize else { throw RosterError.invalidEntry }
    }
    guard e.signingPub.isEmpty || e.signingPub.count == keySize else { throw RosterError.invalidEntry }
    guard e.sealingPub.isEmpty || e.sealingPub.count == keySize else { throw RosterError.invalidEntry }
    guard e.recoveryPub.isEmpty || e.recoveryPub.count == keySize else { throw RosterError.invalidEntry }
  }

  private static func validateGenesisFields(_ e: RosterEntry) throws {
    guard e.seq == 0 else { throw RosterError.invalidEntry }
    guard !e.deviceID.isEmpty, let deviceKind = e.deviceKind, deviceKind.canSign else {
      throw RosterError.invalidEntry
    }
    guard e.signingPub.count == keySize else { throw RosterError.invalidEntry }
    guard e.recoveryPub.isEmpty else { throw RosterError.invalidEntry }
  }

  private static func validateAddFields(_ e: RosterEntry) throws {
    guard e.seq > 0 else { throw RosterError.invalidEntry }
    guard !e.deviceID.isEmpty, let deviceKind = e.deviceKind else {
      throw RosterError.invalidEntry
    }
    guard e.recoveryPub.isEmpty else { throw RosterError.invalidEntry }
    let hasSigning = e.signingPub.count == keySize
    let isLegacyBrowser = e.signingPub.isEmpty && deviceKind == .browser && e.sealingPub.count == keySize
    guard hasSigning || isLegacyBrowser else { throw RosterError.invalidEntry }
  }

  private static func validateRevokeFields(_ e: RosterEntry) throws {
    guard e.seq > 0 else { throw RosterError.invalidEntry }
    guard !e.deviceID.isEmpty else { throw RosterError.invalidEntry }
    guard e.deviceKind == nil, e.label.isEmpty, e.signingPub.isEmpty,
      e.sealingPub.isEmpty, e.cloudID.isEmpty, e.recoveryPub.isEmpty
    else {
      throw RosterError.invalidEntry
    }
  }

  private static func validateSetSealingFields(_ e: RosterEntry) throws {
    guard e.seq > 0 else { throw RosterError.invalidEntry }
    guard !e.deviceID.isEmpty else { throw RosterError.invalidEntry }
    guard e.sealingPub.count == keySize else { throw RosterError.invalidEntry }
    guard e.deviceKind == nil, e.label.isEmpty, e.signingPub.isEmpty,
      e.cloudID.isEmpty, e.recoveryPub.isEmpty
    else {
      throw RosterError.invalidEntry
    }
  }

  private static func validateSetRecoveryFields(_ e: RosterEntry) throws {
    guard e.seq > 0 else { throw RosterError.invalidEntry }
    guard e.recoveryPub.count == keySize else { throw RosterError.invalidEntry }
    guard e.deviceID.isEmpty, e.deviceKind == nil, e.label.isEmpty,
      e.signingPub.isEmpty, e.sealingPub.isEmpty, e.cloudID.isEmpty
    else {
      throw RosterError.invalidEntry
    }
  }
}

extension Fingerprint {
  /// Computes the unified `XXXX-XXXX-XXXX-XXXX` device fingerprint over an optional Ed25519 signing
  /// key and an optional X25519 sealing key. At least one key must be present, and any non-empty
  /// key must be 32 bytes.
  public static func device(signingPublicKey: Data = Data(), sealingPublicKey: Data = Data()) throws -> String {
    guard !signingPublicKey.isEmpty || !sealingPublicKey.isEmpty else {
      throw RosterError.invalidEntry
    }
    guard signingPublicKey.isEmpty || signingPublicKey.count == DeviceRoster.keySize else {
      throw RosterError.invalidEntry
    }
    guard sealingPublicKey.isEmpty || sealingPublicKey.count == DeviceRoster.keySize else {
      throw RosterError.invalidEntry
    }
    var framed = Data(DeviceRoster.domainFingerprint.utf8)
    framed.appendField(signingPublicKey)
    framed.appendField(sealingPublicKey)
    let digest = Data(SHA256.hash(data: framed))
    let encoded = Array(base32(Data(digest.prefix(10))))
    return [0, 4, 8, 12].map { String(encoded[$0..<$0 + 4]) }.joined(separator: "-")
  }
}

/// Cryptographic chain verifier and structural append checker for device rosters.
public enum RosterVerifier {
  /// Replays and cryptographically verifies a full roster chain for `userScope`.
  /// When `pinned` is non-nil, the chain must contain `pinned.hash` at `pinned.seq` or verification
  /// throws `RosterError.rollback`.
  public static func verify(
    userScope: String,
    records: [RosterRecord],
    pinned: RosterHead? = nil
  ) throws -> VerifiedRoster {
    guard !userScope.isEmpty else { throw RosterError.wrongUserScope }
    if records.isEmpty {
      if pinned != nil { throw RosterError.rollback }
      throw RosterError.emptyChain
    }

    var state = VerifyState()
    var genesisHash = Data()
    var prevHash = Data()
    var pinnedMatched = (pinned == nil)

    for (index, record) in records.enumerated() {
      let seq = UInt64(index)
      let entry = try decodeAndCheckLink(userScope: userScope, seq: seq, prevHash: prevHash, record: record)
      try state.apply(entry: entry, record: record)
      let hash = DeviceRoster.entryHash(record.entry)
      if seq == 0 {
        genesisHash = hash
      }
      if let pinned, seq == pinned.seq {
        guard hash == pinned.hash else { throw RosterError.rollback }
        pinnedMatched = true
      }
      prevHash = hash
    }

    guard pinnedMatched else { throw RosterError.rollback }

    let devices = state.order.compactMap { state.byID[$0] }
    return VerifiedRoster(
      userScope: userScope,
      genesisHash: genesisHash,
      head: RosterHead(seq: UInt64(records.count - 1), hash: prevHash),
      devices: devices,
      recoveryPub: state.recoveryKey
    )
  }

  /// Performs a structural append check without holding or verifying signing keys.
  /// Checks entry decoding, 64-byte signature length, `userScope`, contiguous sequence ordering,
  /// genesis placement, and `prevHash` linkage.
  public static func checkNext(
    userScope: String,
    previous: RosterHead?,
    record: RosterRecord
  ) throws -> (head: RosterHead, entry: RosterEntry) {
    guard !userScope.isEmpty else { throw RosterError.wrongUserScope }
    let entry = try DeviceRoster.decode(record.entry)
    guard record.signature.count == DeviceRoster.signatureSize else { throw RosterError.badSignature }
    guard entry.userScope == userScope else { throw RosterError.wrongUserScope }
    try checkNextLink(previous: previous, entry: entry)
    return (RosterHead(seq: entry.seq, hash: DeviceRoster.entryHash(record.entry)), entry)
  }

  private static func checkNextLink(previous: RosterHead?, entry: RosterEntry) throws {
    guard let previous else {
      guard entry.seq == 0 else { throw RosterError.badSequence }
      guard entry.kind == .genesis else { throw RosterError.invalidGenesis }
      guard entry.prevHash.isEmpty else { throw RosterError.badPrevHash }
      return
    }
    guard previous.seq != UInt64.max, entry.seq == previous.seq + 1 else {
      throw RosterError.badSequence
    }
    guard entry.kind != .genesis else { throw RosterError.invalidGenesis }
    guard entry.prevHash == previous.hash else { throw RosterError.badPrevHash }
  }

  private static func decodeAndCheckLink(
    userScope: String,
    seq: UInt64,
    prevHash: Data,
    record: RosterRecord
  ) throws -> RosterEntry {
    let entry = try DeviceRoster.decode(record.entry)
    guard entry.userScope == userScope else { throw RosterError.wrongUserScope }
    guard entry.seq == seq else { throw RosterError.badSequence }
    if seq == 0 {
      guard entry.prevHash.isEmpty else { throw RosterError.badPrevHash }
    } else {
      guard entry.prevHash == prevHash else { throw RosterError.badPrevHash }
    }
    guard record.signature.count == DeviceRoster.signatureSize else { throw RosterError.badSignature }
    return entry
  }

  private static func verifySignature(publicKey: Data, record: RosterRecord) throws {
    guard let key = try? Curve25519.Signing.PublicKey(rawRepresentation: publicKey),
      key.isValidSignature(record.signature, for: record.entry)
    else {
      throw RosterError.badSignature
    }
  }

  private struct VerifyState {
    var order: [String] = []
    var byID: [String: RosterDevice] = [:]
    var activeCloudID: [String: String] = [:]
    var recoveryKey = Data()

    mutating func apply(entry: RosterEntry, record: RosterRecord) throws {
      switch entry.kind {
      case .genesis:
        try applyGenesis(entry: entry, record: record)
      case .add:
        try applyAdd(entry: entry, record: record)
      case .revoke:
        try applyRevoke(entry: entry, record: record)
      case .setRecovery:
        try applySetRecovery(entry: entry, record: record)
      case .setSealing:
        try applySetSealing(entry: entry, record: record)
      }
    }

    private mutating func applyGenesis(entry: RosterEntry, record: RosterRecord) throws {
      guard entry.seq == 0 else { throw RosterError.invalidGenesis }
      guard let wantID = try? DeviceRoster.deviceID(entry.signingPub) else {
        throw RosterError.invalidGenesis
      }
      guard entry.signer == entry.deviceID else { throw RosterError.invalidGenesis }
      try verifySignature(publicKey: entry.signingPub, record: record)
      guard entry.deviceID == wantID else { throw RosterError.deviceIDMismatch }
      try recordDevice(entry)
    }

    private mutating func applyAdd(entry: RosterEntry, record: RosterRecord) throws {
      let verifyKey = try resolveAddSigner(entry.signer)
      try verifySignature(publicKey: verifyKey, record: record)
      let wantID = try expectedSubjectID(entry)
      guard entry.deviceID == wantID else { throw RosterError.deviceIDMismatch }
      try recordDevice(entry)
    }

    private mutating func applyRevoke(entry: RosterEntry, record: RosterRecord) throws {
      let verifyKey = try resolveActiveDeviceSigner(entry.signer)
      try verifySignature(publicKey: verifyKey, record: record)
      guard var target = byID[entry.deviceID] else { throw RosterError.deviceNotFound }
      guard target.isActive else { throw RosterError.alreadyRevoked }
      target.isActive = false
      target.revokedSeq = entry.seq
      byID[entry.deviceID] = target
      if !target.cloudID.isEmpty {
        activeCloudID.removeValue(forKey: target.cloudID)
      }
    }

    private mutating func applySetRecovery(entry: RosterEntry, record: RosterRecord) throws {
      let verifyKey = try resolveActiveDeviceSigner(entry.signer)
      try verifySignature(publicKey: verifyKey, record: record)
      recoveryKey = entry.recoveryPub
    }

    /// The subject publishes its own missing sealing key; it keeps its ID and `addedSeq`.
    private mutating func applySetSealing(entry: RosterEntry, record: RosterRecord) throws {
      let verifyKey = try resolveActiveDeviceSigner(entry.signer)
      try verifySignature(publicKey: verifyKey, record: record)
      guard entry.signer == entry.deviceID, var target = byID[entry.deviceID] else {
        throw RosterError.unauthorizedSigner
      }
      guard target.sealingPub.isEmpty else { throw RosterError.sealingKeyAlreadySet }
      target.sealingPub = entry.sealingPub
      byID[entry.deviceID] = target
    }

    private func resolveAddSigner(_ signer: String) throws -> Data {
      if signer == DeviceRoster.recoverySigner {
        guard recoveryKey.count == DeviceRoster.keySize else { throw RosterError.noRecoveryKey }
        return recoveryKey
      }
      return try resolveActiveDeviceSigner(signer)
    }

    private func resolveActiveDeviceSigner(_ signer: String) throws -> Data {
      if signer == DeviceRoster.recoverySigner {
        throw RosterError.recoveryNotAllowed
      }
      guard let device = byID[signer] else { throw RosterError.unauthorizedSigner }
      guard device.isActive else { throw RosterError.signerRevoked }
      guard device.kind.canSign else { throw RosterError.unauthorizedSigner }
      guard device.signingPub.count == DeviceRoster.keySize else { throw RosterError.unauthorizedSigner }
      return device.signingPub
    }

    private mutating func recordDevice(_ entry: RosterEntry) throws {
      guard byID[entry.deviceID] == nil else { throw RosterError.duplicateDevice }
      if !entry.cloudID.isEmpty, activeCloudID[entry.cloudID] != nil {
        throw RosterError.duplicateCloudID
      }
      guard let kind = entry.deviceKind else { throw RosterError.invalidEntry }
      let device = RosterDevice(
        id: entry.deviceID,
        kind: kind,
        label: entry.label,
        signingPub: entry.signingPub,
        sealingPub: entry.sealingPub,
        cloudID: entry.cloudID,
        isActive: true,
        addedSeq: entry.seq,
        addedAt: entry.createdAt,
        revokedSeq: nil,
        addedBy: entry.signer
      )
      order.append(entry.deviceID)
      byID[entry.deviceID] = device
      if !entry.cloudID.isEmpty {
        activeCloudID[entry.cloudID] = entry.deviceID
      }
    }

    private func expectedSubjectID(_ entry: RosterEntry) throws -> String {
      if entry.signingPub.count == DeviceRoster.keySize {
        return try DeviceRoster.deviceID(entry.signingPub)
      }
      if entry.signingPub.isEmpty, entry.deviceKind == .browser, entry.sealingPub.count == DeviceRoster.keySize {
        return try DeviceRoster.legacyDeviceID(entry.sealingPub)
      }
      throw RosterError.invalidEntry
    }
  }
}
