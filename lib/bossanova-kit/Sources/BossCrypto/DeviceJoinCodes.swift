#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

public struct DeviceJoinPayload: Sendable, Equatable {
  public var version: UInt8
  public var requestID: String
  public var deviceKind: RosterDeviceKind
  public var signingPub: Data
  public var sealingPub: Data
  public var label: String

  public init(
    version: UInt8 = DeviceRoster.joinPayloadVersion,
    requestID: String,
    deviceKind: RosterDeviceKind,
    signingPub: Data,
    sealingPub: Data = Data(),
    label: String = ""
  ) {
    self.version = version
    self.requestID = requestID
    self.deviceKind = deviceKind
    self.signingPub = signingPub
    self.sealingPub = sealingPub
    self.label = label
  }
}

extension DeviceRoster {
  public static let joinPayloadVersion: UInt8 = 1

  public static let domainJoinPayload = "bossanova device join payload v1\u{0}"
  public static let domainJoinCommit = "bossanova device join commit v1\u{0}"
  public static let domainJoinSAS = "bossanova device join sas v1\u{0}"

  public static let nonceSize = 32
  private static let joinPayloadFieldCount = 6

  /// Encodes `payload` into an unpadded base64url string.
  /// A zero `version` defaults to `joinPayloadVersion` (1); any other version is rejected.
  public static func encodeJoinPayload(_ payload: DeviceJoinPayload) throws -> String {
    var normalized = payload
    if normalized.version == 0 {
      normalized.version = joinPayloadVersion
    }
    try validateJoinPayload(normalized)

    var framed = Data(domainJoinPayload.utf8)
    framed.appendField(Data([normalized.version]))
    framed.appendField(Data(normalized.requestID.utf8))
    framed.appendField(Data(normalized.deviceKind.rawValue.utf8))
    framed.appendField(normalized.signingPub)
    framed.appendField(normalized.sealingPub)
    framed.appendField(Data(normalized.label.utf8))
    return base64URLEncode(framed)
  }

  /// Strictly decodes an unpadded base64url join payload.
  public static func decodeJoinPayload(_ encoded: String) throws -> DeviceJoinPayload {
    guard let raw = base64URLDecodeStrict(encoded) else {
      throw RosterError.invalidEntry
    }
    let fields = try unframe(raw, domain: domainJoinPayload, fieldCount: joinPayloadFieldCount)
    guard fields[0].count == 1 else { throw RosterError.invalidEntry }

    guard
      let requestID = decodeUTF8(fields[1]),
      let deviceKindRaw = decodeUTF8(fields[2]),
      let deviceKind = RosterDeviceKind(rawValue: deviceKindRaw),
      let label = decodeUTF8(fields[5])
    else {
      throw RosterError.invalidEntry
    }

    let payload = DeviceJoinPayload(
      version: fields[0][fields[0].startIndex],
      requestID: requestID,
      deviceKind: deviceKind,
      signingPub: fields[3],
      sealingPub: fields[4],
      label: label
    )
    try validateJoinPayload(payload)
    return payload
  }

  /// Computes the SHA-256 commitment for a 32-byte join nonce.
  public static func joinCommit(nonce: Data) throws -> Data {
    guard nonce.count == nonceSize else { throw RosterError.invalidEntry }
    var hasher = SHA256()
    hasher.update(data: Data(domainJoinCommit.utf8))
    hasher.update(data: nonce)
    return Data(hasher.finalize())
  }

  /// Checks `commit` against `nonce` in constant time.
  public static func verifyJoinCommit(_ commit: Data, nonce: Data) -> Bool {
    guard commit.count == hashSize, let expected = try? joinCommit(nonce: nonce) else {
      return false
    }
    var diff: UInt8 = 0
    for (lhs, rhs) in zip(commit, expected) {
      diff |= lhs ^ rhs
    }
    return diff == 0
  }

  /// Derives the zero-padded 6-digit short authentication string for a join handshake.
  public static func joinSAS(
    requestID: String,
    approverSigningPub: Data,
    requesterSigningPub: Data,
    requesterSealingPub: Data = Data(),
    nonceA: Data,
    nonceB: Data
  ) throws -> String {
    guard !requestID.isEmpty else { throw RosterError.invalidEntry }
    guard approverSigningPub.count == keySize else { throw RosterError.invalidEntry }
    guard requesterSigningPub.count == keySize else { throw RosterError.invalidEntry }
    guard requesterSealingPub.isEmpty || requesterSealingPub.count == keySize else {
      throw RosterError.invalidEntry
    }
    guard nonceA.count == nonceSize, nonceB.count == nonceSize else {
      throw RosterError.invalidEntry
    }

    var framed = Data(domainJoinSAS.utf8)
    framed.appendField(Data(requestID.utf8))
    framed.appendField(approverSigningPub)
    framed.appendField(requesterSigningPub)
    framed.appendField(requesterSealingPub)
    framed.appendField(nonceA)
    framed.appendField(nonceB)

    let digest = Data(SHA256.hash(data: framed))
    let prefix =
      (UInt32(digest[0]) << 24)
      | (UInt32(digest[1]) << 16)
      | (UInt32(digest[2]) << 8)
      | UInt32(digest[3])
    let digits = String(prefix % 1_000_000)
    return String(repeating: "0", count: max(0, 6 - digits.count)) + digits
  }

  private static func validateJoinPayload(_ payload: DeviceJoinPayload) throws {
    guard payload.version == joinPayloadVersion else { throw RosterError.invalidEntry }
    guard !payload.requestID.isEmpty else { throw RosterError.invalidEntry }
    guard payload.signingPub.count == keySize else { throw RosterError.invalidEntry }
    guard payload.sealingPub.isEmpty || payload.sealingPub.count == keySize else {
      throw RosterError.invalidEntry
    }
  }

  private static func base64URLEncode(_ data: Data) -> String {
    let alphabet = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_".utf8)
    var out: [UInt8] = []
    out.reserveCapacity((data.count * 4 + 2) / 3)
    var index = data.startIndex
    let end = data.endIndex
    while index < end {
      let b0 = data[index]
      let i1 = data.index(after: index)
      let has1 = i1 < end
      let b1: UInt8 = has1 ? data[i1] : 0
      let i2 = has1 ? data.index(after: i1) : end
      let has2 = i2 < end
      let b2: UInt8 = has2 ? data[i2] : 0

      out.append(alphabet[Int(b0 >> 2)])
      out.append(alphabet[Int(((b0 & 0x03) << 4) | (b1 >> 4))])
      if has1 {
        out.append(alphabet[Int(((b1 & 0x0F) << 2) | (b2 >> 6))])
      }
      if has2 {
        out.append(alphabet[Int(b2 & 0x3F)])
      }
      index = has2 ? data.index(after: i2) : end
    }
    return String(decoding: out, as: UTF8.self)
  }

  private static func base64URLValue(_ byte: UInt8) -> UInt8? {
    switch byte {
    case UInt8(ascii: "A")...UInt8(ascii: "Z"): byte - UInt8(ascii: "A")
    case UInt8(ascii: "a")...UInt8(ascii: "z"): byte - UInt8(ascii: "a") + 26
    case UInt8(ascii: "0")...UInt8(ascii: "9"): byte - UInt8(ascii: "0") + 52
    case UInt8(ascii: "-"): 62
    case UInt8(ascii: "_"): 63
    default: nil
    }
  }

  private static func base64URLDecodeStrict(_ encoded: String) -> Data? {
    let bytes = Array(encoded.utf8)
    guard !bytes.isEmpty, bytes.count % 4 != 1 else { return nil }
    var out = Data()
    out.reserveCapacity((bytes.count * 3) / 4)
    var i = 0
    while i + 4 <= bytes.count {
      guard
        let v0 = base64URLValue(bytes[i]),
        let v1 = base64URLValue(bytes[i + 1]),
        let v2 = base64URLValue(bytes[i + 2]),
        let v3 = base64URLValue(bytes[i + 3])
      else {
        return nil
      }
      out.append((v0 << 2) | (v1 >> 4))
      out.append(((v1 & 0x0F) << 4) | (v2 >> 2))
      out.append(((v2 & 0x03) << 6) | v3)
      i += 4
    }
    let remainder = bytes.count - i
    if remainder == 2 {
      guard let v0 = base64URLValue(bytes[i]), let v1 = base64URLValue(bytes[i + 1]) else {
        return nil
      }
      guard (v1 & 0x0F) == 0 else { return nil }
      out.append((v0 << 2) | (v1 >> 4))
    } else if remainder == 3 {
      guard
        let v0 = base64URLValue(bytes[i]),
        let v1 = base64URLValue(bytes[i + 1]),
        let v2 = base64URLValue(bytes[i + 2])
      else {
        return nil
      }
      guard (v2 & 0x03) == 0 else { return nil }
      out.append((v0 << 2) | (v1 >> 4))
      out.append(((v1 & 0x0F) << 4) | (v2 >> 2))
    }
    return out
  }
}
