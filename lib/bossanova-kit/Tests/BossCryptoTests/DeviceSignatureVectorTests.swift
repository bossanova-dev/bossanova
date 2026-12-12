#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

@Suite struct DeviceSignatureVectorTests {
  struct Vectors: Decodable {
    struct Key: Decodable {
      var seedHex: String
      var publicKeyHex: String
      var pkcs8Base64: String
    }

    struct OriginCase: Decodable {
      var input: String
      var canonical: String?
    }

    struct VectorRequest: Decodable {
      var origin: String
      var method: String
      var procedure: String
      var bodySha256Hex: String
      var deviceId: String
      var signedAt: Int64
      var nonceHex: String

      func toRequest() -> DeviceSignature.Request {
        DeviceSignature.Request(
          origin: origin,
          method: method,
          procedure: procedure,
          bodySHA256: bodySha256Hex.isEmpty ? Data() : DeviceSignatureVectorTests.hex(bodySha256Hex),
          deviceID: deviceId,
          signedAt: signedAt,
          nonce: DeviceSignatureVectorTests.hex(nonceHex)
        )
      }
    }

    struct Case: Decodable {
      var name: String
      var description: String
      var signingDomain: String?
      var signRequest: VectorRequest
      var verifyRequest: VectorRequest
      var messageHex: String
      var signatureHex: String
      var headers: [String: String]
      var expectedError: String
    }

    var version: Int
    var domain: String
    var encoding: String
    var now: Int64
    var key: Key
    var originCases: [OriginCase]
    var cases: [Case]
  }

  static func hex(_ s: String) -> Data {
    var d = Data()
    d.reserveCapacity(s.count / 2)
    var i = s.startIndex
    while i < s.endIndex {
      let j = s.index(i, offsetBy: 2)
      d.append(UInt8(s[i..<j], radix: 16)!)
      i = j
    }
    return d
  }

  static func loadVectors() throws -> Vectors {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/contract/cloud/devicesig/testdata/vectors.json")
    return try JSONDecoder().decode(Vectors.self, from: Data(contentsOf: url))
  }

  @Test func canonicalOriginsMatchGoVectors() throws {
    let v = try Self.loadVectors()
    var validCount = 0
    var invalidCount = 0

    for tc in v.originCases {
      if let expected = tc.canonical {
        validCount += 1
        let got = try DeviceSignature.canonicalOrigin(tc.input)
        #expect(got == expected, "input: \(tc.input)")
      } else {
        invalidCount += 1
        #expect(throws: DeviceSignatureError.malformedOrigin, "input: \(tc.input)") {
          try DeviceSignature.canonicalOrigin(tc.input)
        }
      }
    }

    #expect(validCount > 0)
    #expect(invalidCount > 0)

    #expect(try DeviceSignature.canonicalOrigin("https://[::7f00:1]") == "https://[::7f00:1]")
  }

  @Test func requestSignatureCasesMatchGoVectors() throws {
    let v = try Self.loadVectors()
    #expect(v.domain == DeviceSignature.domain)

    let seed = Self.hex(v.key.seedHex)
    let privateKey = try Curve25519.Signing.PrivateKey(rawRepresentation: seed)
    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: Self.hex(v.key.publicKeyHex))
    #expect(privateKey.publicKey.rawRepresentation == publicKey.rawRepresentation)

    let verifierSideRejected: Set<String> = ["stale", "future_beyond_skew", "short_nonce"]
    let signatureRejected: Set<String> = [
      "altered_body",
      "altered_procedure",
      "signed_for_other_origin",
      "wrong_domain",
    ]
    var seen: Set<String> = []

    for tc in v.cases {
      seen.insert(tc.name)
      let signReq = tc.signRequest.toRequest()
      let verifyReq = tc.verifyRequest.toRequest()
      let wantMessage = Self.hex(tc.messageHex)
      let wantSignature = Self.hex(tc.signatureHex)

      let defaultSignMessage = DeviceSignature.message(signReq)
      if let signingDomain = tc.signingDomain, !signingDomain.isEmpty {
        #expect(defaultSignMessage != wantMessage, "\(tc.name): default domain must differ")
        let customMessage = DeviceSignature.message(signReq, domain: signingDomain)
        #expect(customMessage == wantMessage, "\(tc.name): custom domain message mismatch")
      } else {
        #expect(defaultSignMessage == wantMessage, "\(tc.name): message mismatch")
      }

      let encodedHeaders = DeviceSignature.headers(for: signReq, signature: wantSignature)
      #expect(encodedHeaders == tc.headers, "\(tc.name): headers mismatch")

      if tc.name == "default_port_explicit" || tc.name == "uppercase_host" {
        #expect(try DeviceSignature.canonicalOrigin(signReq.origin) == verifyReq.origin)
        #expect(DeviceSignature.message(signReq) == DeviceSignature.message(verifyReq))
      }

      let verifyMessage = DeviceSignature.message(verifyReq)
      if tc.expectedError.isEmpty {
        #expect(
          publicKey.isValidSignature(wantSignature, for: verifyMessage),
          "\(tc.name): vector signature must verify"
        )
        let swiftSig = try privateKey.signature(for: defaultSignMessage)
        #expect(
          publicKey.isValidSignature(swiftSig, for: verifyMessage),
          "\(tc.name): fresh Swift signature must verify"
        )
      } else if signatureRejected.contains(tc.name) {
        #expect(
          !publicKey.isValidSignature(wantSignature, for: verifyMessage),
          "\(tc.name): signature must not verify"
        )
      } else if verifierSideRejected.contains(tc.name) {
        continue
      } else {
        Issue.record("Unexpected failing vector case: \(tc.name) (\(tc.expectedError))")
      }
    }

    let required: Set<String> = [
      "valid_unary",
      "valid_streaming",
      "signed_for_other_origin",
      "default_port_explicit",
      "uppercase_host",
      "altered_body",
      "altered_procedure",
      "stale",
      "future_beyond_skew",
      "short_nonce",
      "wrong_domain",
    ]
    #expect(required.isSubset(of: seen))
  }

  @Test func messagePreventsFieldAliasingAndPreservesUnparseableOrigin() {
    let base = DeviceSignature.Request(
      origin: "https://cloud.bossanova.dev",
      method: "POST/",
      procedure: "x",
      bodySHA256: Data(),
      deviceID: "dev_01testdevice",
      signedAt: 1_700_000_000,
      nonce: Data(0..<16)
    )
    var shifted = base
    shifted.method = "POST"
    shifted.procedure = "/x"
    #expect(DeviceSignature.message(base) != DeviceSignature.message(shifted))

    var unparseable = base
    unparseable.origin = "not a valid origin"
    let msg = DeviceSignature.message(unparseable)
    #expect(msg.range(of: Data("not a valid origin".utf8)) != nil)
  }
}
