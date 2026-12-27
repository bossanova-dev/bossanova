import BossCore
import BossCrypto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

/// Custody inputs a sealed terminal attach requires without coupling to Keychain or roster storage.
public protocol SealedAttachCustody: Sendable {
  var viewerDeviceID: String { get }
  func viewerKey() throws -> Curve25519.KeyAgreement.PrivateKey
  func daemonIdentity(daemonID: String) async throws -> Curve25519.Signing.PublicKey
}

/// Why a sealed terminal or upload could not open: each failed check before the connection, by name.
public enum SealedAttachCustodyError: Error, Sendable, Equatable, LocalizedError {
  /// This device is not on the roster. Every other case can stop an approved one.
  case deviceNotApproved
  case daemonNotOnRoster
  case daemonRemoved
  /// Nothing this device trusts vouches for the computer.
  case daemonUnconfirmed
  /// The computer's key is not the one confirmed here.
  case daemonKeyChanged
  case rosterUpgradeRequired
  case rosterResetPending
  /// A signature or a rule of the roster failed.
  case rosterUnverified
  /// The cloud answered with a roster behind, or beside, the one this device has verified.
  case rosterRolledBack
  case keysUnreadable
  case signInExpired
  /// The roster could not be read. Another try can pass.
  case checkFailed

  /// The case for `error`, thrown on the way to a connection.
  public init(_ error: any Error) {
    self =
      switch error {
      case let known as Self: known
      case let refused as BackendError where refused == .deviceNotApproved: .deviceNotApproved
      case let refused as BackendError where refused.kind == .unauthenticated: .signInExpired
      case RosterError.unknownEntryKind: .rosterUpgradeRequired
      case RosterError.storageChanged: .checkFailed
      case RosterError.rollback: .rosterRolledBack
      case is RosterError: .rosterUnverified
      default: .checkFailed
      }
  }

  /// The cloud refused the token for a connection until the person acts, so another try ends the same.
  var refusesToken: Bool { self == .signInExpired || self == .deviceNotApproved }

  /// Where the app confirms a computer.
  static var confirmPage: String {
    #if os(iOS)
    "Settings › Devices"
    #else
    "Settings › Security & access"
    #endif
  }

  public var errorDescription: String? {
    switch self {
    case .daemonNotOnRoster:
      "This computer isn’t one of your devices yet. It asks to join by itself: approve it on another of your devices, or on the web under Settings › Devices."
    case .deviceNotApproved:
      "Approve \(ThisDevice.words) under Settings › Security & access to open this computer's encrypted content."
    case .daemonRemoved:
      "This computer was removed from your devices. It can’t join again with its current key, so its files and terminals don’t open here."
    case .daemonUnconfirmed:
      "\(ThisDevice.subject) is approved, but hasn’t confirmed this computer yet. Confirm it once under \(Self.confirmPage)."
    case .daemonKeyChanged:
      "This computer’s key changed since \(ThisDevice.words) confirmed it. Check it under \(Self.confirmPage)."
    case .rosterUpgradeRequired:
      RosterError.unknownEntryKind.errorDescription
    case .rosterResetPending:
      "Your account’s devices were reset. Open Settings → Security & access to check the reset."
    case .rosterUnverified:
      "Your list of devices failed its security check: its signatures are wrong. Nothing was opened. Try again. If it keeps happening, contact support@bossanova.dev."
    case .rosterRolledBack:
      "Bossanova Cloud sent an older list of your devices than \(ThisDevice.words) has already checked, so nothing was opened. Try again. If it keeps happening, contact support@bossanova.dev."
    case .keysUnreadable:
      "\(ThisDevice.subject) couldn’t read its keys. Unlock it, then try again."
    case .signInExpired:
      "Your sign-in has expired. Sign in again, then try again."
    case .checkFailed:
      "Couldn’t check this computer against your devices. Try again."
    }
  }
}

/// How a computer's daemon refuses a device it does not know. This device found itself on the
/// verified roster before it connected, so the computer is the one to look at.
enum UnknownDeviceRefusal {
  static let reasons: Set<String> = [
    "viewer device is not approved on this daemon",
    "cloud terminals are limited to approved devices on this machine",
  ]
  static let message =
    "\(ThisDevice.subject) is approved, but this computer doesn’t know it yet, or is signed in to another account. Check on that computer that Bossanova is signed in to this account, then try again."
}

/// Resolves viewer sealing custody and anchored daemon identity from an enrolled Mac's local state.
public struct EnrolledDeviceCustody: SealedAttachCustody {
  public let enrolment: DeviceEnrolment
  public let keyStore: any DeviceKeyStore
  public let joinAnchorStore: any DeviceJoinAnchorStore
  public let pinStore: any ComputerPinStore
  public let environment: CloudEnvironment
  public let accountScope: String
  private let readRoster: @Sendable () async throws -> RosterRead

  public init(
    enrolment: DeviceEnrolment,
    keyStore: any DeviceKeyStore,
    joinAnchorStore: any DeviceJoinAnchorStore,
    pinStore: any ComputerPinStore = MemoryComputerPinStore(),
    environment: CloudEnvironment,
    accountScope: String,
    readRoster: @escaping @Sendable () async throws -> RosterRead
  ) {
    self.enrolment = enrolment
    self.keyStore = keyStore
    self.joinAnchorStore = joinAnchorStore
    self.pinStore = pinStore
    self.environment = environment
    self.accountScope = accountScope
    self.readRoster = readRoster
  }

  public var viewerDeviceID: String { enrolment.deviceID }

  public func viewerKey() throws -> Curve25519.KeyAgreement.PrivateKey { try deviceKeys().sealingPrivateKey }

  private func deviceKeys() throws -> DeviceKeys {
    let stored: DeviceKeys?
    do { stored = try keyStore.load() } catch { throw SealedAttachCustodyError.keysUnreadable }
    guard let stored, stored.deviceID == enrolment.deviceID else { throw SealedAttachCustodyError.deviceNotApproved }
    return stored
  }

  public func daemonIdentity(daemonID: String) async throws -> Curve25519.Signing.PublicKey {
    let keys = try deviceKeys()
    let read: RosterRead
    do {
      read = try await readRoster()
    } catch {
      if Self.isTransientTransportError(error) {
        throw error
      }
      throw SealedAttachCustodyError(error)
    }
    let roster: VerifiedRoster
    switch read {
    case .verified(let verified): roster = verified
    case .pendingReset: throw SealedAttachCustodyError.rosterResetPending
    case .empty: throw SealedAttachCustodyError.deviceNotApproved
    }

    guard
      let thisDevice = roster.devices.first(where: {
        $0.id == enrolment.deviceID
          && $0.isActive
          && $0.signingPub == keys.signingPublicKey
          && $0.sealingPub == keys.sealingPublicKey
          && ($0.kind == .mac || $0.kind == .browser)
      })
    else {
      throw SealedAttachCustodyError.deviceNotApproved
    }

    let candidates = roster.devices.filter {
      $0.kind == .daemon && !$0.cloudID.isEmpty && $0.cloudID == daemonID
    }
    guard let daemon = candidates.first(where: \.isActive) else {
      throw candidates.isEmpty ? SealedAttachCustodyError.daemonNotOnRoster : .daemonRemoved
    }
    let trust: ComputerTrust
    do {
      trust = try ComputerTrust.of(
        daemon, in: roster, for: thisDevice, joinAnchor: joinAnchorStore.load(environment: environment, accountScope: accountScope),
        pin: { try pinStore.load(computer: $0, environment: environment, accountScope: accountScope) })
    } catch { throw SealedAttachCustodyError.keysUnreadable }
    switch trust {
    case .trusted: break
    case .unconfirmed: throw SealedAttachCustodyError.daemonUnconfirmed
    case .changed: throw SealedAttachCustodyError.daemonKeyChanged
    }
    guard let identity = try? Curve25519.Signing.PublicKey(rawRepresentation: daemon.signingPub) else {
      throw SealedAttachCustodyError.rosterUnverified
    }
    return identity
  }

  static func isTransientTransportError(_ error: any Error) -> Bool {
    if let backendError = error as? BackendError {
      return backendError.kind == .offline
    }
    if let connectError = error as? ConnectError {
      if let exception = connectError.exception {
        if isTransientURLError(exception) {
          return true
        }
        if isURLError(exception) {
          return false
        }
        if isTransientTransportError(exception) {
          return true
        }
      }
      return connectError.code == .unavailable || connectError.code == .deadlineExceeded
    }
    return isTransientURLError(error)
  }

  static func isURLError(_ error: any Error) -> Bool {
    if error is URLError {
      return true
    }
    return (error as NSError).domain == NSURLErrorDomain
  }

  private static func isTransientURLError(_ error: any Error, depth: Int = 0) -> Bool {
    guard depth < 4 else { return false }
    if let urlError = error as? URLError {
      return isTransientURLErrorCode(urlError.code)
    }
    let nsError = error as NSError
    if nsError.domain == NSURLErrorDomain {
      return isTransientURLErrorCode(URLError.Code(rawValue: nsError.code))
    }
    if let underlying = nsError.userInfo[NSUnderlyingErrorKey] as? any Error {
      return isTransientURLError(underlying, depth: depth + 1)
    }
    return false
  }

  private static func isTransientURLErrorCode(_ code: URLError.Code) -> Bool {
    switch code {
    case .timedOut,
      .cannotFindHost,
      .cannotConnectToHost,
      .networkConnectionLost,
      .dnsLookupFailed,
      .notConnectedToInternet,
      .internationalRoamingOff,
      .callIsActive,
      .dataNotAllowed,
      .cannotLoadFromNetwork:
      return true
    default:
      return false
    }
  }
}

/// Fail-closed protocol error for a sealed terminal attach socket.
public enum SealedAttachError: Error, Sendable, Equatable {
  case encryptionFailed
}

/// Per-socket end-to-end sealing state for a `/ws/attach` terminal connection.
///
/// Any protocol or cryptographic failure permanently latches `failed = true` and drops the session
/// keys so the socket can never fall back to plaintext or reuse compromised state.
public struct SealedAttach: Sendable {
  private static let sealedKeyBoxBytes = 80
  private static let sealedKeySignatureBytes = 64
  private static let sealedKeyPayloadBytes = 4 + sealedKeyBoxBytes + sealedKeySignatureBytes
  private static let minSealedDataBytes = 8 + 16

  private let daemonID: String
  private let chatID: String
  private let viewerDeviceID: String
  private let viewerKey: Curve25519.KeyAgreement.PrivateKey
  private let daemonIdentity: Curve25519.Signing.PublicKey
  private let nonce: String

  private var opener: FrameOpener?
  private var sealer: FrameSealer?
  private var uploadSealer: FrameSealer?

  public private(set) var attachID: String?
  public private(set) var failed = false

  public var hasContext: Bool { attachID != nil }
  public var isKeyOpen: Bool { !failed && uploadSealer != nil }
  public var isReady: Bool { !failed && opener != nil && sealer != nil && uploadSealer != nil }

  public init(
    daemonID: String,
    chatID: String,
    viewerDeviceID: String,
    viewerKey: Curve25519.KeyAgreement.PrivateKey,
    daemonIdentity: Curve25519.Signing.PublicKey,
    nonce: String
  ) {
    self.daemonID = daemonID
    self.chatID = chatID
    self.viewerDeviceID = viewerDeviceID
    self.viewerKey = viewerKey
    self.daemonIdentity = daemonIdentity
    self.nonce = nonce
  }

  public mutating func context(attachID: String) throws {
    guard !failed, self.attachID == nil, !nonce.isEmpty else {
      throw fail()
    }
    let suffix = "." + nonce
    guard attachID.count > suffix.count, attachID.hasSuffix(suffix) else {
      throw fail()
    }
    self.attachID = attachID
  }

  public mutating func receive(kind: UInt8, payload: Data) throws -> Data? {
    guard !failed else {
      throw fail()
    }
    switch kind {
    case AttachFrame.Kind.sealedKey.rawValue:
      try openKey(payload)
      return nil
    case AttachFrame.Kind.sealedData.rawValue:
      return try openData(payload)
    case AttachFrame.Kind.data.rawValue:
      throw fail()
    default:
      return nil
    }
  }

  public mutating func sealInput(_ bytes: Data) throws -> Data? {
    guard !failed else {
      throw fail()
    }
    guard sealer != nil else {
      return nil
    }
    do {
      guard let sealed = try sealer?.seal(bytes) else {
        return nil
      }
      return AttachFrame.u64(sealed.counter) + sealed.ciphertext
    } catch {
      throw fail()
    }
  }

  public static func uploadPlaintext(
    uploadID: String,
    seq: UInt64,
    totalSize: UInt64,
    bytes: Data
  ) throws -> Data {
    let idBytes = Data(uploadID.utf8)
    guard !idBytes.isEmpty, idBytes.count <= Int(UInt8.max) else {
      throw SealedAttachError.encryptionFailed
    }
    var plain = Data(capacity: 1 + idBytes.count + 8 + 8 + bytes.count)
    plain.append(UInt8(idBytes.count))
    plain.append(idBytes)
    plain.append(AttachFrame.u64(seq))
    plain.append(AttachFrame.u64(totalSize))
    plain.append(bytes)
    return plain
  }

  public static func sealedChunkOverhead(uploadID: String) -> Int {
    8 + 16 + 1 + uploadID.utf8.count + 8 + 8
  }

  public mutating func sealUpload(
    uploadID: String,
    seq: UInt64,
    totalSize: UInt64,
    bytes: Data
  ) throws -> Data {
    guard !failed, uploadSealer != nil else {
      throw fail()
    }
    do {
      let plain = try Self.uploadPlaintext(
        uploadID: uploadID,
        seq: seq,
        totalSize: totalSize,
        bytes: bytes
      )
      guard let sealed = try uploadSealer?.seal(plain) else {
        throw fail()
      }
      return AttachFrame.u64(sealed.counter) + sealed.ciphertext
    } catch {
      throw fail()
    }
  }

  private mutating func openKey(_ payload: Data) throws {
    guard
      let attachID,
      opener == nil,
      sealer == nil,
      uploadSealer == nil,
      payload.count == Self.sealedKeyPayloadBytes
    else {
      throw fail()
    }
    let start = payload.startIndex
    let boxLen = Self.readUInt32(payload, at: start)
    guard boxLen == UInt32(Self.sealedKeyBoxBytes) else {
      throw fail()
    }
    let boxStart = start + 4
    let sigStart = boxStart + Self.sealedKeyBoxBytes
    let box = Data(payload[boxStart..<sigStart])
    let signature = Data(payload[sigStart..<(sigStart + Self.sealedKeySignatureBytes)])
    let context = AttachContext(
      daemonID: daemonID,
      viewerDeviceID: viewerDeviceID,
      attachID: attachID,
      chatID: chatID
    )
    do {
      let attachKey = try AttachKey.open(
        box: box,
        signature: signature,
        viewer: viewerKey,
        daemonIdentity: daemonIdentity,
        context: context
      )
      let newOpener = try FrameOpener(attachKey: attachKey, direction: .daemonToViewer, attachID: attachID)
      let newSealer = try FrameSealer(attachKey: attachKey, direction: .viewerToDaemon, attachID: attachID)
      let newUploadSealer = try FrameSealer(
        attachKey: attachKey,
        direction: .viewerUploadToDaemon,
        attachID: attachID
      )
      opener = newOpener
      sealer = newSealer
      uploadSealer = newUploadSealer
    } catch {
      throw fail()
    }
  }

  private mutating func openData(_ payload: Data) throws -> Data {
    guard opener != nil, payload.count >= Self.minSealedDataBytes else {
      throw fail()
    }
    let start = payload.startIndex
    let counter = Self.readUInt64(payload, at: start)
    let ciphertext = Data(payload[(start + 8)...])
    do {
      guard let plain = try opener?.open(counter: counter, ciphertext: ciphertext) else {
        throw fail()
      }
      return plain
    } catch {
      throw fail()
    }
  }

  private mutating func fail() -> SealedAttachError {
    failed = true
    opener = nil
    sealer = nil
    uploadSealer = nil
    return .encryptionFailed
  }

  private static func readUInt32(_ data: Data, at index: Data.Index) -> UInt32 {
    (UInt32(data[index]) << 24)
      | (UInt32(data[index + 1]) << 16)
      | (UInt32(data[index + 2]) << 8)
      | UInt32(data[index + 3])
  }

  private static func readUInt64(_ data: Data, at index: Data.Index) -> UInt64 {
    var value: UInt64 = 0
    for offset in 0..<8 {
      value = (value << 8) | UInt64(data[index + offset])
    }
    return value
  }
}
