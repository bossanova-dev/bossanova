import Foundation
import Testing

@testable import BossCrypto

@Suite struct DeviceJoinVectorTests {
  struct Vectors: Decodable {
    struct JoinPayloadFields: Decodable {
      var version: UInt8
      var requestID: String
      var deviceKind: String
      var signingPub: String
      var sealingPub: String
      var label: String
    }

    struct JoinPayloadVector: Decodable, CustomTestStringConvertible {
      var name: String
      var payload: JoinPayloadFields
      var encoded: String
      var testDescription: String { name }
    }

    struct SASVector: Decodable, CustomTestStringConvertible {
      var name: String
      var requestID: String
      var approverSigningPub: String
      var requesterSigningPub: String
      var requesterSealingPub: String
      var nonceA: String
      var nonceB: String
      var commitA: String
      var code: String
      var testDescription: String { name }
    }

    var version: Int
    var sas: [SASVector]
    var joinPayloads: [JoinPayloadVector]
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

  static func loadVectors() -> Vectors {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/contract/cloud/deviceroster/testdata/vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }

  static let vectors = loadVectors()

  static func makePayload(_ f: Vectors.JoinPayloadFields) throws -> DeviceJoinPayload {
    let kind = try #require(RosterDeviceKind(rawValue: f.deviceKind))
    return DeviceJoinPayload(
      version: f.version,
      requestID: f.requestID,
      deviceKind: kind,
      signingPub: hex(f.signingPub),
      sealingPub: hex(f.sealingPub),
      label: f.label
    )
  }

  private static func rawBase64URL(_ data: Data) -> String {
    data.base64EncodedString()
      .replacingOccurrences(of: "+", with: "-")
      .replacingOccurrences(of: "/", with: "_")
      .replacingOccurrences(of: "=", with: "")
  }

  private static func frameFields(_ domain: String, _ fields: [Data]) -> Data {
    var d = Data(domain.utf8)
    for field in fields {
      d.appendField(field)
    }
    return d
  }

  @Test func vectorCountsMatchContract() {
    #expect(Self.vectors.version == 1)
    #expect(Self.vectors.joinPayloads.count == 3)
    #expect(Self.vectors.sas.count == 3)
  }

  @Test(arguments: Self.vectors.joinPayloads)
  func joinPayloadMatchesVector(_ tc: Vectors.JoinPayloadVector) throws {
    let expected = try Self.makePayload(tc.payload)

    let encoded = try DeviceRoster.encodeJoinPayload(expected)
    #expect(encoded == tc.encoded)
    #expect(!encoded.contains("="))

    var zeroVersion = expected
    zeroVersion.version = 0
    #expect(try DeviceRoster.encodeJoinPayload(zeroVersion) == tc.encoded)

    let decoded = try DeviceRoster.decodeJoinPayload(tc.encoded)
    #expect(decoded == expected)
  }

  @Test(arguments: Self.vectors.sas)
  func sasAndCommitMatchVector(_ tc: Vectors.SASVector) throws {
    let nonceA = Self.hex(tc.nonceA)
    let nonceB = Self.hex(tc.nonceB)
    let wantCommit = Self.hex(tc.commitA)

    let commit = try DeviceRoster.joinCommit(nonce: nonceA)
    #expect(commit == wantCommit)
    #expect(DeviceRoster.verifyJoinCommit(wantCommit, nonce: nonceA))

    let code = try DeviceRoster.joinSAS(
      requestID: tc.requestID,
      approverSigningPub: Self.hex(tc.approverSigningPub),
      requesterSigningPub: Self.hex(tc.requesterSigningPub),
      requesterSealingPub: Self.hex(tc.requesterSealingPub),
      nonceA: nonceA,
      nonceB: nonceB
    )
    #expect(code == tc.code)
  }

  @Test func decodeJoinPayloadRejectsTamperedAndMalformedInputs() throws {
    let sample = try #require(Self.vectors.joinPayloads.first)
    let encoded = sample.encoded
    let signingPub = Self.hex(sample.payload.signingPub)
    let sealingPub = Self.hex(sample.payload.sealingPub)

    let validRaw = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [
        Data([1]),
        Data(sample.payload.requestID.utf8),
        Data(sample.payload.deviceKind.utf8),
        signingPub,
        sealingPub,
        Data(sample.payload.label.utf8),
      ]
    )
    #expect(Self.rawBase64URL(validRaw) == encoded)

    var withTrailing = validRaw
    withTrailing.append(0x00)

    var wrongDomain = validRaw
    wrongDomain[0] ^= 0x01

    let wrongVersion = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [Data([2]), Data("r".utf8), Data("cli".utf8), signingPub, Data(), Data()]
    )
    let wrongVersionLen = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [Data([1, 0]), Data("r".utf8), Data("cli".utf8), signingPub, Data(), Data()]
    )
    let unknownKind = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [Data([1]), Data("r".utf8), Data("unknown".utf8), signingPub, Data(), Data()]
    )
    let emptyRequestID = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [Data([1]), Data(), Data("cli".utf8), signingPub, Data(), Data()]
    )
    let invalidUTF8Label = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [Data([1]), Data("r".utf8), Data("cli".utf8), signingPub, Data(), Data([0xFF])]
    )
    let shortSigningKey = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [Data([1]), Data("r".utf8), Data("cli".utf8), Data(repeating: 1, count: 31), Data(), Data()]
    )
    let badSealingKey = Self.frameFields(
      DeviceRoster.domainJoinPayload,
      [Data([1]), Data("r".utf8), Data("browser".utf8), signingPub, Data(repeating: 2, count: 16), Data()]
    )

    let unaligned = try DeviceRoster.encodeJoinPayload(
      DeviceJoinPayload(requestID: "req_1", deviceKind: .cli, signingPub: signingPub, label: "a")
    )
    let unalignedB = try DeviceRoster.encodeJoinPayload(
      DeviceJoinPayload(requestID: "req_1", deviceKind: .cli, signingPub: signingPub, label: "ab")
    )
    let paddedTarget = unaligned.count % 4 != 0 ? unaligned : unalignedB
    #expect(paddedTarget.count % 4 == 2 || paddedTarget.count % 4 == 3)
    let alphabet = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_".utf8)
    var nonCanonical = Array(paddedTarget.utf8)
    let lastValue = try #require(alphabet.firstIndex(of: nonCanonical[nonCanonical.count - 1]))
    nonCanonical[nonCanonical.count - 1] = alphabet[lastValue ^ 1]
    let nonCanonicalEncoded = String(decoding: nonCanonical, as: UTF8.self)

    let standardBase64 = encoded
      .replacingOccurrences(of: "-", with: "+")
      .replacingOccurrences(of: "_", with: "/")
    #expect(standardBase64 != encoded)

    let badInputs: [String] = [
      "",
      encoded + "=",
      encoded + "==",
      encoded + "\n",
      standardBase64,
      "not*valid*base64url",
      "A",
      nonCanonicalEncoded,
      Self.rawBase64URL(withTrailing),
      Self.rawBase64URL(Data(validRaw.dropLast())),
      Self.rawBase64URL(Data(validRaw.prefix(DeviceRoster.domainJoinPayload.utf8.count + 2))),
      Self.rawBase64URL(wrongDomain),
      Self.rawBase64URL(wrongVersion),
      Self.rawBase64URL(wrongVersionLen),
      Self.rawBase64URL(unknownKind),
      Self.rawBase64URL(emptyRequestID),
      Self.rawBase64URL(invalidUTF8Label),
      Self.rawBase64URL(shortSigningKey),
      Self.rawBase64URL(badSealingKey),
    ]

    for bad in badInputs {
      #expect(throws: RosterError.invalidEntry) {
        try DeviceRoster.decodeJoinPayload(bad)
      }
    }
  }

  @Test func encodeJoinPayloadRejectsInvalidFields() {
    let pub = Data(repeating: 0x44, count: 32)
    let badPayloads: [DeviceJoinPayload] = [
      DeviceJoinPayload(version: 2, requestID: "r", deviceKind: .cli, signingPub: pub),
      DeviceJoinPayload(version: 1, requestID: "", deviceKind: .cli, signingPub: pub),
      DeviceJoinPayload(version: 1, requestID: "r", deviceKind: .cli, signingPub: Data(repeating: 1, count: 31)),
      DeviceJoinPayload(
        version: 1,
        requestID: "r",
        deviceKind: .browser,
        signingPub: pub,
        sealingPub: Data(repeating: 2, count: 33)
      ),
    ]
    for payload in badPayloads {
      #expect(throws: RosterError.invalidEntry) {
        try DeviceRoster.encodeJoinPayload(payload)
      }
    }
  }

  @Test func commitAndSASRejectInvalidInputsAndBindAllFields() throws {
    let approverPub = Data(repeating: 0x11, count: 32)
    let requesterPub = Data(repeating: 0x22, count: 32)
    let requesterSeal = Data(repeating: 0x33, count: 32)
    let nonceA = Data(repeating: 0xAA, count: 32)
    let nonceB = Data(repeating: 0xBB, count: 32)

    let commit = try DeviceRoster.joinCommit(nonce: nonceA)
    #expect(DeviceRoster.verifyJoinCommit(commit, nonce: nonceA))

    var flippedCommit = commit
    flippedCommit[0] ^= 0x01
    #expect(!DeviceRoster.verifyJoinCommit(flippedCommit, nonce: nonceA))

    var flippedNonce = nonceA
    flippedNonce[31] ^= 0x01
    #expect(!DeviceRoster.verifyJoinCommit(commit, nonce: flippedNonce))
    #expect(!DeviceRoster.verifyJoinCommit(Data(commit.prefix(31)), nonce: nonceA))
    #expect(!DeviceRoster.verifyJoinCommit(commit, nonce: Data(nonceA.prefix(31))))

    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinCommit(nonce: Data(repeating: 0xAA, count: 31))
    }
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinCommit(nonce: Data(repeating: 0xAA, count: 33))
    }

    let base = try DeviceRoster.joinSAS(
      requestID: "req_123",
      approverSigningPub: approverPub,
      requesterSigningPub: requesterPub,
      requesterSealingPub: requesterSeal,
      nonceA: nonceA,
      nonceB: nonceB
    )
    #expect(base.count == 6)
    let isSixDigits = base.allSatisfy { $0.isASCII && $0.isNumber }
    #expect(isSixDigits)

    let withoutSeal = try DeviceRoster.joinSAS(
      requestID: "req_123",
      approverSigningPub: approverPub,
      requesterSigningPub: requesterPub,
      nonceA: nonceA,
      nonceB: nonceB
    )
    #expect(withoutSeal != base)

    let swappedKeys = try DeviceRoster.joinSAS(
      requestID: "req_123",
      approverSigningPub: requesterPub,
      requesterSigningPub: approverPub,
      requesterSealingPub: requesterSeal,
      nonceA: nonceA,
      nonceB: nonceB
    )
    #expect(swappedKeys != base)

    let swappedNonces = try DeviceRoster.joinSAS(
      requestID: "req_123",
      approverSigningPub: approverPub,
      requesterSigningPub: requesterPub,
      requesterSealingPub: requesterSeal,
      nonceA: nonceB,
      nonceB: nonceA
    )
    #expect(swappedNonces != base)

    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinSAS(
        requestID: "",
        approverSigningPub: approverPub,
        requesterSigningPub: requesterPub,
        requesterSealingPub: requesterSeal,
        nonceA: nonceA,
        nonceB: nonceB
      )
    }
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinSAS(
        requestID: "req_123",
        approverSigningPub: Data(approverPub.prefix(31)),
        requesterSigningPub: requesterPub,
        requesterSealingPub: requesterSeal,
        nonceA: nonceA,
        nonceB: nonceB
      )
    }
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinSAS(
        requestID: "req_123",
        approverSigningPub: approverPub,
        requesterSigningPub: Data(requesterPub.prefix(31)),
        requesterSealingPub: requesterSeal,
        nonceA: nonceA,
        nonceB: nonceB
      )
    }
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinSAS(
        requestID: "req_123",
        approverSigningPub: approverPub,
        requesterSigningPub: requesterPub,
        requesterSealingPub: Data(requesterSeal.prefix(31)),
        nonceA: nonceA,
        nonceB: nonceB
      )
    }
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinSAS(
        requestID: "req_123",
        approverSigningPub: approverPub,
        requesterSigningPub: requesterPub,
        requesterSealingPub: requesterSeal,
        nonceA: Data(nonceA.prefix(31)),
        nonceB: nonceB
      )
    }
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.joinSAS(
        requestID: "req_123",
        approverSigningPub: approverPub,
        requesterSigningPub: requesterPub,
        requesterSealingPub: requesterSeal,
        nonceA: nonceA,
        nonceB: Data(nonceB.prefix(31))
      )
    }
  }
}
