#if canImport(Glibc)
import Glibc
#elseif canImport(Musl)
import Musl
#elseif canImport(Darwin)
import Darwin
#endif
import Foundation

public enum DeviceSignatureError: Error, Equatable, Sendable {
  case malformedOrigin
}

/// Origin-bound Ed25519 request signature byte contract, ported from
/// `lib/bossalib/contract/cloud/devicesig/devicesig.go`.
///
/// Pure: no clock, no randomness, no keys.
public enum DeviceSignature {
  /// Domain separation string for cloud request signatures.
  public static let domain = "bossanova.cloud-request.v1"

  /// Exact byte length required for `Request.nonce`.
  public static let nonceSize = 16

  /// Maximum byte length of `Request.deviceID`.
  public static let maxDeviceIDLength = 64

  /// HTTP header carrying the signing device identifier.
  public static let headerDeviceID = "Bossanova-Device-Id"
  /// HTTP header carrying the decimal Unix seconds signing timestamp.
  public static let headerSignedAt = "Bossanova-Device-Signed-At"
  /// HTTP header carrying the unpadded base64url-encoded 16-byte nonce.
  public static let headerNonce = "Bossanova-Device-Nonce"
  /// HTTP header carrying the unpadded base64url-encoded 64-byte signature.
  public static let headerSignature = "Bossanova-Device-Signature"

  public struct Request: Sendable, Equatable {
    public var origin: String
    public var method: String
    public var procedure: String
    public var bodySHA256: Data
    public var deviceID: String
    public var signedAt: Int64
    public var nonce: Data

    public init(
      origin: String,
      method: String,
      procedure: String,
      bodySHA256: Data = Data(),
      deviceID: String,
      signedAt: Int64,
      nonce: Data
    ) {
      self.origin = origin
      self.method = method
      self.procedure = procedure
      self.bodySHA256 = bodySHA256
      self.deviceID = deviceID
      self.signedAt = signedAt
      self.nonce = nonce
    }
  }

  /// Normalizes `raw` to a lower-cased ASCII `scheme://host[:port]` origin with default ports
  /// elided (`443` for `https`, `80` for `http`).
  ///
  /// Matches Go's `devicesig.CanonicalOrigin`: only `http` and `https` origins with printable
  /// ASCII characters are accepted; any missing host, userinfo, path, query, fragment, whitespace,
  /// control/non-ASCII byte, or invalid port throws `DeviceSignatureError.malformedOrigin`.
  public static func canonicalOrigin(_ raw: String) throws -> String {
    guard !raw.isEmpty, !hasDisallowedOriginByte(raw) else {
      throw DeviceSignatureError.malformedOrigin
    }
    guard let sepRange = raw.range(of: "://") else {
      throw DeviceSignatureError.malformedOrigin
    }

    let scheme = asciiLowercased(raw[..<sepRange.lowerBound])
    guard scheme == "http" || scheme == "https" else {
      throw DeviceSignatureError.malformedOrigin
    }

    let rest = raw[sepRange.upperBound...]
    guard !rest.isEmpty, !containsDisallowedAuthorityByte(rest) else {
      throw DeviceSignatureError.malformedOrigin
    }

    let host: String
    var port: String
    if rest.utf8.first == UInt8(ascii: "[") {
      (host, port) = try parseIPv6Authority(rest)
    } else {
      (host, port) = try parseHostAuthority(rest)
    }

    if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
      port = ""
    }
    if !port.isEmpty {
      return "\(scheme)://\(host):\(port)"
    }
    return "\(scheme)://\(host)"
  }

  /// Returns the exact domain-separated byte sequence signed for `request`:
  ///
  /// `domain || 0x00 || field(origin) || field(method) || field(procedure) ||
  ///  field(bodySHA256) || field(deviceID) || field(decimal(signedAt)) || field(nonce)`
  ///
  /// Each field is framed with `Data.appendField` (big-endian uint32 byte length followed by raw
  /// bytes). If `canonicalOrigin(request.origin)` succeeds, the canonicalized origin is encoded;
  /// otherwise `request.origin` is encoded verbatim so `message` stays pure and never throws.
  public static func message(_ request: Request, domain: String = Self.domain) -> Data {
    let origin = (try? canonicalOrigin(request.origin)) ?? request.origin
    var out = Data()
    out.append(contentsOf: domain.utf8)
    out.append(0x00)
    out.appendField(Data(origin.utf8))
    out.appendField(Data(request.method.utf8))
    out.appendField(Data(request.procedure.utf8))
    out.appendField(request.bodySHA256)
    out.appendField(Data(request.deviceID.utf8))
    out.appendField(Data(String(request.signedAt).utf8))
    out.appendField(request.nonce)
    return out
  }

  /// Builds the four HTTP headers carrying a signed request's device id, decimal Unix timestamp,
  /// unpadded base64url nonce, and unpadded base64url signature.
  public static func headers(for request: Request, signature: Data) -> [String: String] {
    [
      headerDeviceID: request.deviceID,
      headerSignedAt: String(request.signedAt),
      headerNonce: base64URLEncode(request.nonce),
      headerSignature: base64URLEncode(signature),
    ]
  }

  /// Encodes `data` as RFC 4648 unpadded base64url.
  public static func base64URLEncode(_ data: Data) -> String {
    data.base64EncodedString()
      .replacingOccurrences(of: "+", with: "-")
      .replacingOccurrences(of: "/", with: "_")
      .replacingOccurrences(of: "=", with: "")
  }

  private static func hasDisallowedOriginByte(_ raw: String) -> Bool {
    for b in raw.utf8 {
      if b <= 0x20 || b >= 0x7f {
        return true
      }
    }
    return false
  }

  private static func containsDisallowedAuthorityByte(_ rest: Substring) -> Bool {
    for b in rest.utf8 {
      switch b {
      case UInt8(ascii: "/"), UInt8(ascii: "?"), UInt8(ascii: "#"),
        UInt8(ascii: "@"), UInt8(ascii: "\\"):
        return true
      default:
        break
      }
    }
    return false
  }

  private static func asciiLowercased(_ s: Substring) -> String {
    String(
      decoding: s.utf8.map { b in
        (b >= UInt8(ascii: "A") && b <= UInt8(ascii: "Z")) ? (b + 32) : b
      },
      as: UTF8.self
    )
  }

  private static func parseIPv6Authority(_ rest: Substring) throws -> (String, String) {
    guard let closeIdx = rest.firstIndex(of: "]") else {
      throw DeviceSignatureError.malformedOrigin
    }
    let innerStart = rest.index(after: rest.startIndex)
    guard closeIdx > innerStart else {
      throw DeviceSignatureError.malformedOrigin
    }
    let inner = rest[innerStart..<closeIdx]
    guard !inner.utf8.contains(UInt8(ascii: "%")) else {
      throw DeviceSignatureError.malformedOrigin
    }
    // Darwin's inet_pton accepts leading zeros in an embedded IPv4 tail (e.g. ::ffff:01.02.03.04),
    // whereas Go's netip.ParseAddr rejects them. Validate the embedded IPv4 tail explicitly.
    if inner.utf8.contains(UInt8(ascii: ".")) {
      guard isValidEmbeddedIPv4Tail(inner) else {
        throw DeviceSignatureError.malformedOrigin
      }
    }

    var addr = in6_addr()
    let parsed = String(inner).withCString { cstr in
      inet_pton(AF_INET6, cstr, &addr)
    }
    guard parsed == 1 else {
      throw DeviceSignatureError.malformedOrigin
    }

    let after = rest[rest.index(after: closeIdx)...]
    let port: String
    if !after.isEmpty {
      guard after.utf8.first == UInt8(ascii: ":") else {
        throw DeviceSignatureError.malformedOrigin
      }
      port = try parsePort(after.dropFirst())
    } else {
      port = ""
    }

    let rawBytes = Swift.withUnsafeBytes(of: &addr) { Array($0) }
    guard rawBytes.count == 16 else {
      throw DeviceSignatureError.malformedOrigin
    }
    return ("[\(formatIPv6RFC5952(rawBytes))]", port)
  }

  private static func isValidEmbeddedIPv4Tail(_ inner: Substring) -> Bool {
    guard let lastColon = inner.lastIndex(of: ":") else {
      return false
    }
    let prefix = inner[..<lastColon]
    if prefix.utf8.contains(UInt8(ascii: ".")) {
      return false
    }
    let tail = inner[inner.index(after: lastColon)...]
    let octets = tail.split(separator: ".", omittingEmptySubsequences: false)
    guard octets.count == 4 else {
      return false
    }
    for octet in octets {
      guard !octet.isEmpty else { return false }
      if octet.utf8.count > 1 && octet.utf8.first == UInt8(ascii: "0") {
        return false
      }
      for b in octet.utf8 {
        guard b >= UInt8(ascii: "0") && b <= UInt8(ascii: "9") else {
          return false
        }
      }
      guard let value = Int(octet), value >= 0 && value <= 255 else {
        return false
      }
    }
    return true
  }

  private static func formatIPv6RFC5952(_ bytes: [UInt8]) -> String {
    var groups = [UInt16](repeating: 0, count: 8)
    for i in 0..<8 {
      groups[i] = (UInt16(bytes[2 * i]) << 8) | UInt16(bytes[2 * i + 1])
    }

    var bestStart = -1
    var bestLen = 0
    var curStart = -1
    var curLen = 0
    for i in 0..<8 {
      if groups[i] == 0 {
        if curStart == -1 {
          curStart = i
          curLen = 1
        } else {
          curLen += 1
        }
        if curLen >= 2 && curLen > bestLen {
          bestStart = curStart
          bestLen = curLen
        }
      } else {
        curStart = -1
        curLen = 0
      }
    }

    var out = ""
    var i = 0
    while i < 8 {
      if i == bestStart {
        out += "::"
        i += bestLen
      } else {
        if !out.isEmpty && !out.hasSuffix(":") {
          out += ":"
        }
        out += String(groups[i], radix: 16, uppercase: false)
        i += 1
      }
    }
    return out
  }

  private static func parseHostAuthority(_ rest: Substring) throws -> (String, String) {
    var colonCount = 0
    for b in rest.utf8 {
      if b == UInt8(ascii: "[") || b == UInt8(ascii: "]") {
        throw DeviceSignatureError.malformedOrigin
      }
      if b == UInt8(ascii: ":") {
        colonCount += 1
        if colonCount > 1 {
          throw DeviceSignatureError.malformedOrigin
        }
      }
    }

    let hostPart: Substring
    let port: String
    if let colonIdx = rest.firstIndex(of: ":") {
      hostPart = rest[..<colonIdx]
      port = try parsePort(rest[rest.index(after: colonIdx)...])
    } else {
      hostPart = rest
      port = ""
    }

    guard !hostPart.isEmpty else {
      throw DeviceSignatureError.malformedOrigin
    }
    for b in hostPart.utf8 {
      switch b {
      case UInt8(ascii: "%"), UInt8(ascii: "<"), UInt8(ascii: ">"), UInt8(ascii: "^"),
        UInt8(ascii: "|"), UInt8(ascii: "\""), UInt8(ascii: "'"), UInt8(ascii: "`"):
        throw DeviceSignatureError.malformedOrigin
      default:
        break
      }
    }
    return (asciiLowercased(hostPart), port)
  }

  private static func parsePort(_ raw: Substring) throws -> String {
    guard let first = raw.utf8.first, first != UInt8(ascii: "0") else {
      throw DeviceSignatureError.malformedOrigin
    }
    for b in raw.utf8 {
      guard b >= UInt8(ascii: "0") && b <= UInt8(ascii: "9") else {
        throw DeviceSignatureError.malformedOrigin
      }
    }
    guard let value = Int(raw), value >= 1 && value <= 65535 else {
      throw DeviceSignatureError.malformedOrigin
    }
    return String(raw)
  }
}
