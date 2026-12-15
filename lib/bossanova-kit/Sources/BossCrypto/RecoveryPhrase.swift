#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

/// A freshly made recovery phrase: thirteen base32 groups of an Ed25519 seed and a checksum group,
/// the same encoding `boss devices recovery setup` prints. The private key stays in this process;
/// only `publicKey` leaves it.
public struct RecoveryPhrase: Sendable {
  public let text: String
  public let publicKey: Data

  /// Makes a phrase from 32 random bytes.
  public static func generate() throws -> RecoveryPhrase {
    let key = Curve25519.Signing.PrivateKey()
    return try RecoveryPhrase(seed: key.rawRepresentation)
  }

  /// Makes the phrase for a 32-byte Ed25519 seed.
  public init(seed: Data) throws {
    guard seed.count == 32 else { throw RosterError.invalidEntry }
    let key = try Curve25519.Signing.PrivateKey(rawRepresentation: seed)
    text = Self.encode(seed: seed)
    publicKey = key.publicKey.rawRepresentation
  }

  /// The group a person types back to confirm they saved the phrase.
  public var lastGroup: String { text.split(separator: " ").last.map(String.init) ?? "" }

  /// Whether `input` is the last group, ignoring case and surrounding space.
  public func confirms(_ input: String) -> Bool {
    input.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() == lastGroup
  }

  static func encode(seed: Data) -> String {
    let encoded = Array(Fingerprint.base32(seed))
    var groups = stride(from: 0, to: encoded.count, by: 4).map { String(encoded[$0..<min($0 + 4, encoded.count)]) }
    var h = SHA256()
    h.update(data: Data("bossanova-device-recovery-v1\u{0}".utf8))
    h.update(data: seed)
    groups.append(Fingerprint.base32(Data(h.finalize()).prefix(4)))
    return groups.joined(separator: " ")
  }
}
