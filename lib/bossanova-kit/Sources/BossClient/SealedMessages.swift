import BossCrypto
import Foundation
import SwiftProtobuf

extension SwiftProtobuf.Message {
  /// Seals this message's body fields into `sealed_body`, binding its configured identity header
  /// fields into the envelope AAD, and returns the sealed message.
  public func sealed(
    key: Data,
    ref: KeyRef,
    salt: Data? = nil,
    idempotencyKey: String? = nil,
    schema: SealSchema = .bundled
  ) throws -> Self {
    let wireBytes = try serializedData()
    let sealedBytes = try SealedEnvelope.seal(
      type: Self.protoMessageName,
      message: wireBytes,
      key: key,
      ref: ref,
      salt: salt,
      idempotencyKey: idempotencyKey,
      schema: schema
    )
    return try Self(serializedBytes: sealedBytes)
  }

  /// Recursively opens sealed fields in this message, failing closed per sealed root when a key
  /// is unavailable or authentication fails.
  public func openedSealed(
    schema: SealSchema = .bundled,
    lookup: (KeyRef) -> Data?
  ) -> Self {
    guard let wireBytes = try? serializedData() else {
      return Self()
    }
    let openedBytes = SealedEnvelope.open(
      type: Self.protoMessageName,
      message: wireBytes,
      schema: schema,
      lookup: lookup
    )
    if let decoded = try? Self(serializedBytes: openedBytes) {
      return decoded
    }
    let failClosedBytes = SealedEnvelope.open(
      type: Self.protoMessageName,
      message: wireBytes,
      schema: schema,
      lookup: { _ in nil }
    )
    return (try? Self(serializedBytes: failClosedBytes)) ?? Self()
  }
}
