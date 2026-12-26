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

/// Custody failures raised before a sealed terminal attach opens.
public enum SealedAttachCustodyError: Error, Sendable, Equatable, LocalizedError {
  case daemonNotOnRoster
  case daemonNotTrusted
  case rosterUpgradeRequired

  public var errorDescription: String? {
    switch self {
    case .daemonNotOnRoster:
      "This computer isn't on your devices yet. Run boss devices request on it, then approve it."
    case .daemonNotTrusted:
      "Approve \(ThisDevice.words) on your Devices page to open this machine's encrypted terminal."
    case .rosterUpgradeRequired:
      RosterError.unknownEntryKind.errorDescription
    }
  }
}

/// Resolves viewer sealing custody and anchored daemon identity from an enrolled Mac's local state.
public struct EnrolledDeviceCustody: SealedAttachCustody {
  public let enrolment: DeviceEnrolment
  public let keyStore: any DeviceKeyStore
  public let joinAnchorStore: any DeviceJoinAnchorStore
  public let environment: CloudEnvironment
  public let accountScope: String
  private let readRoster: @Sendable () async throws -> RosterRead

  public init(
    enrolment: DeviceEnrolment,
    keyStore: any DeviceKeyStore,
    joinAnchorStore: any DeviceJoinAnchorStore,
    environment: CloudEnvironment,
    accountScope: String,
    readRoster: @escaping @Sendable () async throws -> RosterRead
  ) {
    self.enrolment = enrolment
    self.keyStore = keyStore
    self.joinAnchorStore = joinAnchorStore
    self.environment = environment
    self.accountScope = accountScope
    self.readRoster = readRoster
  }

  public var viewerDeviceID: String { enrolment.deviceID }

  public func viewerKey() throws -> Curve25519.KeyAgreement.PrivateKey {
    guard let keys = try? keyStore.load(), keys.deviceID == enrolment.deviceID else {
      throw SealedAttachCustodyError.daemonNotTrusted
    }
    return keys.sealingPrivateKey
  }

  public func daemonIdentity(daemonID: String) async throws -> Curve25519.Signing.PublicKey {
    guard
      let keys = try? keyStore.load(),
      keys.deviceID == enrolment.deviceID,
      let anchorKey = joinAnchorStore.load(environment: environment, accountScope: accountScope),
      anchorKey.count == 32
    else {
      throw SealedAttachCustodyError.daemonNotTrusted
    }

    let read: RosterRead
    do {
      read = try await readRoster()
    } catch RosterError.unknownEntryKind {
      throw SealedAttachCustodyError.rosterUpgradeRequired
    } catch {
      if Self.isTransientTransportError(error) {
        throw error
      }
      throw SealedAttachCustodyError.daemonNotTrusted
    }
    guard case .verified(let roster) = read else {
      throw SealedAttachCustodyError.daemonNotTrusted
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
      throw SealedAttachCustodyError.daemonNotTrusted
    }

    let anchored = roster.anchoredDevices(from: thisDevice, authenticated: [anchorKey])
    let candidates = roster.devices.filter {
      $0.kind == .daemon && !$0.cloudID.isEmpty && $0.cloudID == daemonID
    }
    guard let daemon = candidates.first(where: \.isActive) else {
      if candidates.isEmpty {
        throw SealedAttachCustodyError.daemonNotOnRoster
      }
      throw SealedAttachCustodyError.daemonNotTrusted
    }
    guard daemon.signingPub.count == 32, anchored.contains(daemon.id) else {
      throw SealedAttachCustodyError.daemonNotTrusted
    }
    do {
      return try Curve25519.Signing.PublicKey(rawRepresentation: daemon.signingPub)
    } catch {
      throw SealedAttachCustodyError.daemonNotTrusted
    }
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
