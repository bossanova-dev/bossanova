import BossCore
import BossCrypto
import BossProto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossClient

@Suite struct SealedAttachTests {
  typealias Peer = ChatUploadsTests.Peer

  private static let encryptionFailedMessage =
    "The terminal's encryption check failed, so it was closed."
  private static let oldDaemonMessage =
    "Bossanova on that computer is too old to open an encrypted terminal. Update it there."
  private static let unknownDeviceMessage =
    "This Mac is approved, but this computer doesn’t know it yet, or is signed in to another account. Check on that computer that Bossanova is signed in to this account, then try again."
  private static let approvalRequiredMessage =
    "Approve this Mac under Settings › Security & access to open this computer's encrypted content."
  private static let daemonNotOnRosterMessage =
    "This computer isn’t one of your devices yet. It asks to join by itself: approve it on another of your devices, or on the web under Settings › Devices."

  private static let uuidV4Pattern =
    #"^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$"#

  private struct FakeDaemon: Sendable {
    var daemonID: String = "daemon-1"
    var chatID: String = "chat-1"
    var viewerDeviceID: String = "dev_viewer_1"
    var viewerKey = Curve25519.KeyAgreement.PrivateKey()
    var daemonKey = Curve25519.Signing.PrivateKey()

    var daemonIdentity: Curve25519.Signing.PublicKey { daemonKey.publicKey }

    func makeSeal(nonce: String) -> SealedAttach {
      SealedAttach(
        daemonID: daemonID,
        chatID: chatID,
        viewerDeviceID: viewerDeviceID,
        viewerKey: viewerKey,
        daemonIdentity: daemonIdentity,
        nonce: nonce
      )
    }

    func contextMessage(attachID: String) -> AttachMessage {
      .text(#"{"type":"attach_context","attach_id":"\#(attachID)"}"#)
    }

    func sealedKeyPayload(
      attachID: String,
      attachKey: SymmetricKey,
      daemonID: String? = nil,
      chatID: String? = nil,
      viewerDeviceID: String? = nil,
      signingKey: Curve25519.Signing.PrivateKey? = nil,
      viewerPublicKey: Curve25519.KeyAgreement.PublicKey? = nil,
      boxLengthOverride: UInt32? = nil
    ) throws -> Data {
      let context = AttachContext(
        daemonID: daemonID ?? self.daemonID,
        viewerDeviceID: viewerDeviceID ?? self.viewerDeviceID,
        attachID: attachID,
        chatID: chatID ?? self.chatID
      )
      let sealed = try AttachKey.seal(
        key: attachKey,
        viewer: viewerPublicKey ?? viewerKey.publicKey,
        identity: signingKey ?? daemonKey,
        context: context
      )
      let boxLength = boxLengthOverride ?? UInt32(sealed.box.count)
      return Self.u32(boxLength) + sealed.box + sealed.signature
    }

    func sealedKeyFrame(
      attachID: String,
      attachKey: SymmetricKey,
      daemonID: String? = nil,
      chatID: String? = nil,
      viewerDeviceID: String? = nil,
      signingKey: Curve25519.Signing.PrivateKey? = nil,
      viewerPublicKey: Curve25519.KeyAgreement.PublicKey? = nil,
      boxLengthOverride: UInt32? = nil
    ) throws -> AttachMessage {
      let payload = try sealedKeyPayload(
        attachID: attachID,
        attachKey: attachKey,
        daemonID: daemonID,
        chatID: chatID,
        viewerDeviceID: viewerDeviceID,
        signingKey: signingKey,
        viewerPublicKey: viewerPublicKey,
        boxLengthOverride: boxLengthOverride
      )
      return .binary(AttachFrame.frame(.sealedKey, payload))
    }

    func sealedDataFrame(counter: UInt64, ciphertext: Data) -> AttachMessage {
      .binary(AttachFrame.sealedData(AttachFrame.u64(counter) + ciphertext))
    }

    func daemonSealer(attachKey: SymmetricKey, attachID: String) throws -> FrameSealer {
      try FrameSealer(attachKey: attachKey, direction: .daemonToViewer, attachID: attachID)
    }

    func viewerOpener(attachKey: SymmetricKey, attachID: String) throws -> FrameOpener {
      try FrameOpener(attachKey: attachKey, direction: .viewerToDaemon, attachID: attachID)
    }

    static func u32(_ value: UInt32) -> Data {
      withUnsafeBytes(of: value.bigEndian) { Data($0) }
    }
  }

  struct RosterChainBuilder {
    let userScope: String
    private(set) var records: [RosterRecord] = []

    func listResponseData() throws -> Data {
      let verified = try verify()
      var response = Bossanova_V1_ListDeviceRosterResponse()
      response.entries = records.map { record in
        var entry = Bossanova_V1_DeviceRosterEntry()
        entry.entry = record.entry
        entry.signature = record.signature
        return entry
      }
      var head = Bossanova_V1_DeviceRosterHead()
      head.seq = verified.head.seq
      head.entryHash = verified.head.hash
      response.head = head
      return try response.serializedData()
    }
    private var lastHash = Data()
    private var nextSeq: UInt64 = 0
    private var timestamp: UInt64 = 1_700_000_000_000

    init(userScope: String = "user_sealed_test") {
      self.userScope = userScope
    }

    mutating func appendGenesis(
      kind: RosterDeviceKind,
      signingKey: Curve25519.Signing.PrivateKey,
      sealingPub: Data = Data(),
      cloudID: String = "",
      label: String
    ) throws -> String {
      let signingPub = signingKey.publicKey.rawRepresentation
      let deviceID = try DeviceRoster.deviceID(signingPub)
      let entry = RosterEntry(
        userScope: userScope,
        seq: nextSeq,
        prevHash: lastHash,
        kind: .genesis,
        deviceID: deviceID,
        deviceKind: kind,
        label: label,
        signingPub: signingPub,
        sealingPub: sealingPub,
        cloudID: cloudID,
        createdAt: timestamp,
        signer: deviceID
      )
      try signAndAppend(entry, signer: signingKey)
      return deviceID
    }

    mutating func appendAdd(
      kind: RosterDeviceKind,
      signingPub: Data,
      sealingPub: Data = Data(),
      cloudID: String = "",
      label: String,
      signerID: String,
      signerKey: Curve25519.Signing.PrivateKey
    ) throws -> String {
      let deviceID = try DeviceRoster.deviceID(signingPub)
      let entry = RosterEntry(
        userScope: userScope,
        seq: nextSeq,
        prevHash: lastHash,
        kind: .add,
        deviceID: deviceID,
        deviceKind: kind,
        label: label,
        signingPub: signingPub,
        sealingPub: sealingPub,
        cloudID: cloudID,
        createdAt: timestamp,
        signer: signerID
      )
      try signAndAppend(entry, signer: signerKey)
      return deviceID
    }

    mutating func appendRevoke(
      deviceID: String,
      signerID: String,
      signerKey: Curve25519.Signing.PrivateKey
    ) throws {
      let entry = RosterEntry(
        userScope: userScope,
        seq: nextSeq,
        prevHash: lastHash,
        kind: .revoke,
        deviceID: deviceID,
        createdAt: timestamp,
        signer: signerID
      )
      try signAndAppend(entry, signer: signerKey)
    }

    func verify() throws -> VerifiedRoster {
      try RosterVerifier.verify(userScope: userScope, records: records)
    }

    private mutating func signAndAppend(
      _ entry: RosterEntry,
      signer: Curve25519.Signing.PrivateKey
    ) throws {
      let encoded = try DeviceRoster.encode(entry)
      let signature = try signer.signature(for: encoded)
      records.append(RosterRecord(entry: encoded, signature: signature))
      lastHash = DeviceRoster.entryHash(encoded)
      nextSeq += 1
      timestamp += 1_000
    }
  }

  private static func rawFrame(_ kind: UInt8, _ payload: Data) -> AttachMessage {
    let n = payload.count
    return .binary(Data([kind, UInt8(n >> 16 & 0xff), UInt8(n >> 8 & 0xff), UInt8(n & 0xff)]) + payload)
  }

  private static func exitFrame(reason: String) -> AttachMessage {
    struct ExitPayload: Encodable {
      var exit_code: Int
      var reason: String
    }
    let data = try! JSONEncoder().encode(ExitPayload(exit_code: 1, reason: reason))
    return .binary(AttachFrame.frame(.exit, data))
  }

  private static func peer(_ messages: [AttachMessage], closing code: Int? = nil) -> Peer {
    let p = Peer { _, _ in }
    for message in messages {
      p.deliver(message)
    }
    if let code {
      p.shut(code)
    }
    return p
  }

  private static func take(_ count: Int, from channel: AttachTerminalChannel) async -> [TerminalEvent] {
    var seen: [TerminalEvent] = []
    for await event in await channel.events() {
      seen.append(event)
      if seen.count == count { break }
    }
    await channel.close()
    return seen
  }

  private static func decodeSealedFrame(_ frame: Data) -> (kind: UInt8, counter: UInt64, ciphertext: Data)? {
    guard let (kind, payload) = AttachFrame.header(frame), payload.count >= 8 else { return nil }
    var counter: UInt64 = 0
    for offset in 0..<8 {
      counter = (counter << 8) | UInt64(payload[payload.startIndex + offset])
    }
    return (kind, counter, Data(payload[(payload.startIndex + 8)...]))
  }

  private static func matchesUUIDv4(_ value: String) -> Bool {
    value.range(of: uuidV4Pattern, options: .regularExpression) != nil
  }

  @Test func happyPathDeliversConnectedAfterKeyOpenDecryptsOutputSealsInputAndKeepsResizePlaintext() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let state = Mutex<(peer: Peer?, attachID: String?)>((nil, nil))

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let attachID = "att-happy.\(nonce)"
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let first = try sealer.seal(Data("hello ".utf8))
      let second = try sealer.seal(Data("sealed".utf8))
      #expect(first.counter == 1)
      #expect(second.counter == 2)

      let peer = Peer { _, _ in }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(.binary(AttachFrame.frame(.resync, Data())))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      peer.deliver(daemon.sealedDataFrame(counter: first.counter, ciphertext: first.ciphertext))
      peer.deliver(daemon.sealedDataFrame(counter: second.counter, ciphertext: second.ciphertext))
      state.withLock { $0 = (peer, attachID) }
      return peer
    }

    var events: [TerminalEvent] = []
    for await event in await channel.events() {
      events.append(event)
      if events.count == 4 {
        await channel.send(Data("ls -la\n".utf8))
        await channel.send(Data("pwd\n".utf8))
        await channel.resize(cols: 120, rows: 40)
        break
      }
    }
    await channel.close()

    #expect(
      events == [
        .resync,
        .connected,
        .output(Data("hello ".utf8)),
        .output(Data("sealed".utf8)),
      ]
    )

    let snapshot = state.withLock { $0 }
    let peer = try #require(snapshot.peer)
    let attachID = try #require(snapshot.attachID)
    let sent = peer.lock.withLock { peer.sent }
    #expect(sent.count == 3)

    var opener = try daemon.viewerOpener(attachKey: attachKey, attachID: attachID)
    let input1 = try #require(Self.decodeSealedFrame(sent[0]))
    let input2 = try #require(Self.decodeSealedFrame(sent[1]))
    #expect(input1.kind == AttachFrame.Kind.sealedData.rawValue)
    #expect(input1.counter == 1)
    #expect(try opener.open(counter: input1.counter, ciphertext: input1.ciphertext) == Data("ls -la\n".utf8))

    #expect(input2.kind == AttachFrame.Kind.sealedData.rawValue)
    #expect(input2.counter == 2)
    #expect(try opener.open(counter: input2.counter, ciphertext: input2.ciphertext) == Data("pwd\n".utf8))

    #expect(sent[2] == AttachFrame.resize(cols: 120, rows: 40))
    let resizeHeader = try #require(AttachFrame.header(sent[2]))
    #expect(resizeHeader.kind == AttachFrame.Kind.resize.rawValue)
  }

  @Test func socketURLAppendsSingleAttachNonceAndPreservesExistingQueryItems() throws {
    let base = try #require(URL(string: "https://cloud.bossanova.dev"))
    let unsealed = AttachFrame.socketURL(base)
    #expect(unsealed.scheme == "wss")
    #expect(unsealed.path == "/ws/attach")
    let unsealedItems = URLComponents(url: unsealed, resolvingAgainstBaseURL: false)?.queryItems ?? []
    #expect(unsealedItems.isEmpty)

    let nilNonce = AttachFrame.socketURL(base, nonce: nil)
    let nilNonceItems = URLComponents(url: nilNonce, resolvingAgainstBaseURL: false)?.queryItems ?? []
    #expect(nilNonceItems.isEmpty)

    let emptyNonce = AttachFrame.socketURL(base, nonce: "")
    let emptyNonceItems = URLComponents(url: emptyNonce, resolvingAgainstBaseURL: false)?.queryItems ?? []
    #expect(emptyNonceItems.isEmpty)

    let withQuery = try #require(URL(string: "http://127.0.0.1:8080/api?foo=bar&attach_nonce=stale"))
    let nonce = "12345678-1234-4abc-9def-0123456789ab"
    let sealed = AttachFrame.socketURL(withQuery, nonce: nonce)
    #expect(sealed.scheme == "ws")
    let components = try #require(URLComponents(url: sealed, resolvingAgainstBaseURL: false))
    let items = components.queryItems ?? []
    let nonceItems = items.filter { $0.name == "attach_nonce" }
    #expect(nonceItems == [URLQueryItem(name: "attach_nonce", value: nonce)])
    #expect(items.contains(URLQueryItem(name: "foo", value: "bar")))
  }

  @Test func connectReceivesCanonicalLowercaseUUIDv4Nonce() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let seenNonces = Mutex<[String]>([])

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      seenNonces.withLock { $0.append(nonce) }
      let attachID = "att-nonce.\(nonce)"
      return Self.peer([
        daemon.contextMessage(attachID: attachID),
        try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
      ])
    }

    let events = await Self.take(1, from: channel)
    #expect(events == [.connected])

    let nonces = seenNonces.withLock { $0 }
    #expect(nonces.count == 1)
    let nonce = try #require(nonces.first)
    #expect(Self.matchesUUIDv4(nonce), "expected canonical lowercase UUID v4, got \(nonce)")
    #expect(nonce == nonce.lowercased())
  }

  @Test func attachContextWithoutMatchingNonceSuffixFailsClosedWithoutReconnect() async throws {
    let daemon = FakeDaemon()
    let cases: [@Sendable (String) -> AttachMessage] = [
      { _ in daemon.contextMessage(attachID: "att-no-suffix") },
      { _ in daemon.contextMessage(attachID: "att-wrong.00000000-0000-4000-8000-000000000000") },
      { nonce in daemon.contextMessage(attachID: ".\(nonce)") },
      { _ in .text(#"{"type":"attach_context"}"#) },
    ]

    for makeContext in cases {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        return Self.peer([makeContext(nonce)])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }
  }

  @Test func secondAttachContextOnSameSocketFailsClosedWithoutReconnect() async throws {
    let daemon = FakeDaemon()
    let connects = Mutex(0)

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      connects.withLock { $0 += 1 }
      let nonce = try #require(nonce)
      let attachID = "att-dup.\(nonce)"
      return Self.peer([
        daemon.contextMessage(attachID: attachID),
        daemon.contextMessage(attachID: attachID),
      ])
    }

    let events = await Self.take(10, from: channel)
    #expect(events == [.ended(Self.encryptionFailedMessage)])
    #expect(connects.withLock { $0 } == 1)
  }

  @Test func malformedJSONTextFrameFailsClosedWithoutReconnect() async throws {
    let daemon = FakeDaemon()
    let connects = Mutex(0)

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { _ in
      connects.withLock { $0 += 1 }
      return Self.peer([.text("{not-valid-json")])
    }

    let events = await Self.take(10, from: channel)
    #expect(events == [.ended(Self.encryptionFailedMessage)])
    #expect(connects.withLock { $0 } == 1)
  }

  @Test func keyBoxSignedByDifferentIdentityFailsClosedWithoutOutputOrReconnect() async throws {
    let daemon = FakeDaemon()
    let imposterKey = Curve25519.Signing.PrivateKey()
    let attachKey = SymmetricKey(size: .bits256)
    let connects = Mutex(0)

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      connects.withLock { $0 += 1 }
      let nonce = try #require(nonce)
      let attachID = "att-imposter.\(nonce)"
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let frame1 = try sealer.seal(Data("never-shown".utf8))
      return Self.peer([
        daemon.contextMessage(attachID: attachID),
        try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey, signingKey: imposterKey),
        daemon.sealedDataFrame(counter: frame1.counter, ciphertext: frame1.ciphertext),
      ])
    }

    let events = await Self.take(10, from: channel)
    #expect(events == [.ended(Self.encryptionFailedMessage)])
    #expect(connects.withLock { $0 } == 1)
  }

  @Test func keyBoxSealedForWrongChatDaemonOrViewerDeviceFailsClosedWithoutOutputOrReconnect() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let mismatches: [(daemonID: String?, chatID: String?, viewerDeviceID: String?)] = [
      (nil, "other-chat", nil),
      ("other-daemon", nil, nil),
      (nil, nil, "dev_other_viewer"),
    ]

    for mismatch in mismatches {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-mismatch.\(nonce)"
        var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
        let frame1 = try sealer.seal(Data("never-shown".utf8))
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          try daemon.sealedKeyFrame(
            attachID: attachID,
            attachKey: attachKey,
            daemonID: mismatch.daemonID,
            chatID: mismatch.chatID,
            viewerDeviceID: mismatch.viewerDeviceID
          ),
          daemon.sealedDataFrame(counter: frame1.counter, ciphertext: frame1.ciphertext),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }
  }

  @Test func duplicateOrMalformedSealedKeyFrameFailsClosedWithoutReconnect() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-dupkey.\(nonce)"
        let keyFrame = try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey)
        return Self.peer([daemon.contextMessage(attachID: attachID), keyFrame, keyFrame])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.connected, .ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-shortkey.\(nonce)"
        let payload = try daemon.sealedKeyPayload(attachID: attachID, attachKey: attachKey)
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          .binary(AttachFrame.frame(.sealedKey, Data(payload.prefix(payload.count - 1)))),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-badlen.\(nonce)"
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey, boxLengthOverride: 79),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }
  }

  @Test func missingFirstFrameInteriorGapDuplicateAndTamperedTagFailClosedWithoutReconnect() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-gap0.\(nonce)"
        var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
        _ = try sealer.seal(Data("skipped".utf8))
        let second = try sealer.seal(Data("counter-2".utf8))
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
          daemon.sealedDataFrame(counter: second.counter, ciphertext: second.ciphertext),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.connected, .ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-gap1.\(nonce)"
        var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
        let first = try sealer.seal(Data("one".utf8))
        _ = try sealer.seal(Data("two".utf8))
        let third = try sealer.seal(Data("three".utf8))
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
          daemon.sealedDataFrame(counter: first.counter, ciphertext: first.ciphertext),
          daemon.sealedDataFrame(counter: third.counter, ciphertext: third.ciphertext),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.connected, .output(Data("one".utf8)), .ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-dup1.\(nonce)"
        var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
        let first = try sealer.seal(Data("one".utf8))
        let frame1 = daemon.sealedDataFrame(counter: first.counter, ciphertext: first.ciphertext)
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
          frame1,
          frame1,
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.connected, .output(Data("one".utf8)), .ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-tamper.\(nonce)"
        var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
        let first = try sealer.seal(Data("secret".utf8))
        var tampered = first.ciphertext
        tampered[tampered.index(before: tampered.endIndex)] ^= 0x01
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
          daemon.sealedDataFrame(counter: first.counter, ciphertext: tampered),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.connected, .ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }
  }

  @Test func sealedAttachFailedLatchBlocksEverySubsequentCall() throws {
    let daemon = FakeDaemon()
    let nonce = "12345678-1234-4abc-9def-0123456789ab"
    let attachID = "att-latch.\(nonce)"
    let attachKey = SymmetricKey(size: .bits256)
    let validKeyPayload = try daemon.sealedKeyPayload(attachID: attachID, attachKey: attachKey)
    var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
    let first = try sealer.seal(Data("ok".utf8))
    let second = try sealer.seal(Data("after-latch".utf8))

    var seal = daemon.makeSeal(nonce: nonce)
    #expect(!seal.isKeyOpen)
    try seal.context(attachID: attachID)
    #expect(!seal.isKeyOpen)
    #expect(try seal.receive(kind: AttachFrame.Kind.sealedKey.rawValue, payload: validKeyPayload) == nil)
    #expect(seal.isReady)
    #expect(seal.isKeyOpen)
    #expect(!seal.failed)
    #expect(
      try seal.receive(
        kind: AttachFrame.Kind.sealedData.rawValue,
        payload: AttachFrame.u64(first.counter) + first.ciphertext
      ) == Data("ok".utf8)
    )

    var bad = second.ciphertext
    bad[bad.index(before: bad.endIndex)] ^= 0xff
    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.receive(
        kind: AttachFrame.Kind.sealedData.rawValue,
        payload: AttachFrame.u64(second.counter) + bad
      )
    }

    #expect(seal.failed)
    #expect(!seal.isReady)
    #expect(!seal.isKeyOpen)

    #expect(throws: SealedAttachError.encryptionFailed) {
      try seal.context(attachID: attachID)
    }
    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.receive(
        kind: AttachFrame.Kind.sealedData.rawValue,
        payload: AttachFrame.u64(second.counter) + second.ciphertext
      )
    }
    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.receive(kind: AttachFrame.Kind.sealedKey.rawValue, payload: validKeyPayload)
    }
    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.receive(kind: AttachFrame.Kind.resync.rawValue, payload: Data())
    }
    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.sealInput(Data("never-sealed".utf8))
    }
    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.sealUpload(uploadID: "up-1", seq: 0, totalSize: 4, bytes: Data("data".utf8))
    }
  }

  @Test func uploadPlaintextFramesBigEndianFieldsAndRejectsInvalidUploadID() throws {
    let uploadID = "upload-42"
    let seq: UInt64 = 0x0102_0304_0506_0708
    let totalSize: UInt64 = 0x1112_1314_1516_1718
    let bytes = Data([0xde, 0xad, 0xbe, 0xef])

    let actual = try SealedAttach.uploadPlaintext(
      uploadID: uploadID,
      seq: seq,
      totalSize: totalSize,
      bytes: bytes
    )
    let expected =
      Data([0x09])
      + Data("upload-42".utf8)
      + Data([0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08])
      + Data([0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18])
      + Data([0xde, 0xad, 0xbe, 0xef])
    #expect(actual == expected)

    let utf8ID = "u-é"
    let utf8Plain = try SealedAttach.uploadPlaintext(
      uploadID: utf8ID,
      seq: 0,
      totalSize: 1,
      bytes: Data([0x2a])
    )
    #expect(utf8Plain.first == UInt8(utf8ID.utf8.count))
    #expect(utf8Plain.count == 1 + utf8ID.utf8.count + 8 + 8 + 1)

    let maxID = String(repeating: "a", count: Int(UInt8.max))
    let maxPlain = try SealedAttach.uploadPlaintext(
      uploadID: maxID,
      seq: 1,
      totalSize: 1,
      bytes: Data([0x01])
    )
    #expect(maxPlain.first == UInt8.max)

    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try SealedAttach.uploadPlaintext(uploadID: "", seq: 0, totalSize: 1, bytes: Data([0x01]))
    }
    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try SealedAttach.uploadPlaintext(
        uploadID: String(repeating: "a", count: Int(UInt8.max) + 1),
        seq: 0,
        totalSize: 1,
        bytes: Data([0x01])
      )
    }
  }

  @Test func sealedChunkOverheadMatchesBossoFrameBudget() {
    #expect(SealedAttach.sealedChunkOverhead(uploadID: "up-1") == 8 + 16 + 1 + 4 + 8 + 8)
    let uuid = "12345678-1234-4abc-9def-0123456789ab"
    #expect(SealedAttach.sealedChunkOverhead(uploadID: uuid) == 8 + 16 + 1 + 36 + 8 + 8)
    let utf8ID = "u-é"
    #expect(SealedAttach.sealedChunkOverhead(uploadID: utf8ID) == 8 + 16 + 1 + utf8ID.utf8.count + 8 + 8)
  }

  @Test func sealUploadThrowsBeforeKeyOpensAndLatchesFailed() throws {
    let daemon = FakeDaemon()
    let nonce = "12345678-1234-4abc-9def-0123456789ab"
    let attachID = "att-early-upload.\(nonce)"
    let attachKey = SymmetricKey(size: .bits256)
    let validKeyPayload = try daemon.sealedKeyPayload(attachID: attachID, attachKey: attachKey)

    var seal = daemon.makeSeal(nonce: nonce)
    #expect(!seal.isKeyOpen)
    #expect(!seal.isReady)
    try seal.context(attachID: attachID)
    #expect(!seal.isKeyOpen)
    #expect(!seal.isReady)

    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.sealUpload(uploadID: "up-early", seq: 0, totalSize: 5, bytes: Data("hello".utf8))
    }
    #expect(seal.failed)
    #expect(!seal.isKeyOpen)
    #expect(!seal.isReady)

    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.receive(kind: AttachFrame.Kind.sealedKey.rawValue, payload: validKeyPayload)
    }
  }

  @Test func sealUploadSealsOnDirectionThreeWithMonotonicCountersAndLatchesOnInvalidInput() throws {
    let daemon = FakeDaemon()
    let nonce = "12345678-1234-4abc-9def-0123456789ab"
    let attachID = "att-upload.\(nonce)"
    let attachKey = SymmetricKey(size: .bits256)
    let validKeyPayload = try daemon.sealedKeyPayload(attachID: attachID, attachKey: attachKey)

    var seal = daemon.makeSeal(nonce: nonce)
    try seal.context(attachID: attachID)
    #expect(try seal.receive(kind: AttachFrame.Kind.sealedKey.rawValue, payload: validKeyPayload) == nil)
    #expect(seal.isKeyOpen)
    #expect(seal.isReady)

    let chunk1 = Data("first-chunk".utf8)
    let chunk2 = Data("second-chunk".utf8)
    let sealed1 = try seal.sealUpload(uploadID: "up-1", seq: 0, totalSize: 23, bytes: chunk1)
    let sealed2 = try seal.sealUpload(uploadID: "up-2", seq: 3, totalSize: 100, bytes: chunk2)

    func split(_ payload: Data) throws -> (counter: UInt64, ciphertext: Data) {
      #expect(payload.count >= 24)
      var counter: UInt64 = 0
      for offset in 0..<8 {
        counter = (counter << 8) | UInt64(payload[payload.startIndex + offset])
      }
      return (counter, Data(payload[(payload.startIndex + 8)...]))
    }

    let part1 = try split(sealed1)
    let part2 = try split(sealed2)
    #expect(part1.counter == 1)
    #expect(part2.counter == 2)
    #expect(sealed1.count == chunk1.count + SealedAttach.sealedChunkOverhead(uploadID: "up-1"))
    #expect(sealed2.count == chunk2.count + SealedAttach.sealedChunkOverhead(uploadID: "up-2"))

    var wrongDirOpener = try FrameOpener(
      attachKey: attachKey,
      direction: .viewerToDaemon,
      attachID: attachID
    )
    #expect(throws: (any Error).self) {
      _ = try wrongDirOpener.open(counter: part1.counter, ciphertext: part1.ciphertext)
    }

    var uploadOpener = try FrameOpener(
      attachKey: attachKey,
      direction: .viewerUploadToDaemon,
      attachID: attachID
    )
    let opened1 = try uploadOpener.open(counter: part1.counter, ciphertext: part1.ciphertext)
    let opened2 = try uploadOpener.open(counter: part2.counter, ciphertext: part2.ciphertext)
    #expect(
      opened1
        == (try SealedAttach.uploadPlaintext(
          uploadID: "up-1",
          seq: 0,
          totalSize: 23,
          bytes: chunk1
        ))
    )
    #expect(
      opened2
        == (try SealedAttach.uploadPlaintext(
          uploadID: "up-2",
          seq: 3,
          totalSize: 100,
          bytes: chunk2
        ))
    )

    #expect(throws: SealedAttachError.encryptionFailed) {
      _ = try seal.sealUpload(uploadID: "", seq: 0, totalSize: 1, bytes: Data([0x01]))
    }
    #expect(seal.failed)
    #expect(!seal.isKeyOpen)
    #expect(!seal.isReady)
  }

  @Test func plaintextKindZeroOutputFailsClosedWithoutOutputOrReconnect() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-plain-early.\(nonce)"
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          Self.rawFrame(AttachFrame.Kind.data.rawValue, Data("plaintext".utf8)),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }

    do {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-plain-late.\(nonce)"
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
          Self.rawFrame(AttachFrame.Kind.data.rawValue, Data("plaintext".utf8)),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.connected, .ended(Self.encryptionFailedMessage)])
      #expect(connects.withLock { $0 } == 1)
    }
  }

  @Test func sealedDataBeforeSealedKeyFailsClosedWithoutOutputOrReconnect() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let connects = Mutex(0)

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      connects.withLock { $0 += 1 }
      let nonce = try #require(nonce)
      let attachID = "att-early13.\(nonce)"
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let frame1 = try sealer.seal(Data("too-early".utf8))
      return Self.peer([
        daemon.contextMessage(attachID: attachID),
        daemon.sealedDataFrame(counter: frame1.counter, ciphertext: frame1.ciphertext),
      ])
    }

    let events = await Self.take(10, from: channel)
    #expect(events == [.ended(Self.encryptionFailedMessage)])
    #expect(connects.withLock { $0 } == 1)
  }

  @Test func inputBeforeKeyOpensIsDroppedSilentlyAndLaterInputSealsFromCounterOne() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let state = Mutex<(peer: Peer?, attachID: String?, keyFrame: AttachMessage?)>((nil, nil, nil))

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let attachID = "att-preinput.\(nonce)"
      let keyFrame = try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey)
      let peer = Peer { _, _ in }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(.binary(AttachFrame.frame(.resync, Data())))
      state.withLock { $0 = (peer, attachID, keyFrame) }
      return peer
    }

    var events: [TerminalEvent] = []
    for await event in await channel.events() {
      events.append(event)
      if event == .resync {
        await channel.send(Data("dropped-before-key".utf8))
        let snapshot = state.withLock { $0 }
        let peer = try #require(snapshot.peer)
        #expect(peer.lock.withLock { peer.sent }.isEmpty)
        peer.deliver(try #require(snapshot.keyFrame))
      } else if event == .connected {
        await channel.send(Data("sealed-after-key".utf8))
        break
      }
    }
    await channel.close()

    #expect(events == [.resync, .connected])

    let snapshot = state.withLock { $0 }
    let peer = try #require(snapshot.peer)
    let attachID = try #require(snapshot.attachID)
    let sent = peer.lock.withLock { peer.sent }
    #expect(sent.count == 1)

    let sealed = try #require(Self.decodeSealedFrame(sent[0]))
    #expect(sealed.kind == AttachFrame.Kind.sealedData.rawValue)
    #expect(sealed.counter == 1)
    var opener = try daemon.viewerOpener(attachKey: attachKey, attachID: attachID)
    #expect(try opener.open(counter: sealed.counter, ciphertext: sealed.ciphertext) == Data("sealed-after-key".utf8))
  }

  @Test func transientClose1006ReconnectsWithFreshNonceKeyAndResetCounters() async throws {
    let daemon = FakeDaemon()
    struct Attempt {
      var nonce: String
      var attachID: String
      var attachKey: SymmetricKey
      var peer: Peer
    }
    let attempts = Mutex<[Attempt]>([])

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let index = attempts.withLock { $0.count + 1 }
      let attachID = "att-reconn-\(index).\(nonce)"
      let attachKey = SymmetricKey(size: .bits256)
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let output = try sealer.seal(Data("msg-\(index)".utf8))
      let peer = Peer { _, _ in }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      peer.deliver(daemon.sealedDataFrame(counter: output.counter, ciphertext: output.ciphertext))
      attempts.withLock {
        $0.append(Attempt(nonce: nonce, attachID: attachID, attachKey: attachKey, peer: peer))
      }
      return peer
    }

    var events: [TerminalEvent] = []
    for await event in await channel.events() {
      events.append(event)
      if event == .output(Data("msg-1".utf8)) {
        await channel.send(Data("in-1".utf8))
        let firstPeer = try #require(attempts.withLock { $0.first?.peer })
        firstPeer.shut(1006)
      } else if event == .output(Data("msg-2".utf8)) {
        await channel.send(Data("in-2".utf8))
        break
      }
    }
    await channel.close()

    #expect(
      events == [
        .connected,
        .output(Data("msg-1".utf8)),
        .reconnecting,
        .connected,
        .output(Data("msg-2".utf8)),
      ]
    )

    let recorded = attempts.withLock { $0 }
    #expect(recorded.count == 2)
    #expect(Self.matchesUUIDv4(recorded[0].nonce))
    #expect(Self.matchesUUIDv4(recorded[1].nonce))
    #expect(recorded[0].nonce != recorded[1].nonce)

    for (idx, attempt) in recorded.enumerated() {
      let sent = attempt.peer.lock.withLock { attempt.peer.sent }
      #expect(sent.count == 1)
      let frame = try #require(Self.decodeSealedFrame(sent[0]))
      #expect(frame.kind == AttachFrame.Kind.sealedData.rawValue)
      #expect(frame.counter == 1)
      var opener = try daemon.viewerOpener(attachKey: attempt.attachKey, attachID: attempt.attachID)
      #expect(try opener.open(counter: frame.counter, ciphertext: frame.ciphertext) == Data("in-\(idx + 1)".utf8))
    }
  }

  @Test func tokenLapse4001ReconnectsWithFreshNonceAndKey() async throws {
    let daemon = FakeDaemon()
    let nonces = Mutex<[String]>([])

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let attempt = nonces.withLock { list in
        list.append(nonce)
        return list.count
      }
      if attempt == 1 {
        return Self.peer([], closing: 4001)
      }
      let attachID = "att-4001.\(nonce)"
      let attachKey = SymmetricKey(size: .bits256)
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let output = try sealer.seal(Data("fresh-token".utf8))
      return Self.peer([
        daemon.contextMessage(attachID: attachID),
        try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
        daemon.sealedDataFrame(counter: output.counter, ciphertext: output.ciphertext),
      ])
    }

    let events = await Self.take(2, from: channel)
    #expect(events == [.connected, .output(Data("fresh-token".utf8))])

    let seen = nonces.withLock { $0 }
    #expect(seen.count == 2)
    #expect(Self.matchesUUIDv4(seen[0]))
    #expect(Self.matchesUUIDv4(seen[1]))
    #expect(seen[0] != seen[1])
  }

  @Test func close1011BeforeAttachContextEndsWithOldDaemonMessageAndNoReconnect() async {
    let daemon = FakeDaemon()
    let connects = Mutex(0)

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { _ in
      connects.withLock { $0 += 1 }
      return Self.peer([], closing: 1011)
    }

    let events = await Self.take(10, from: channel)
    #expect(events == [.ended(Self.oldDaemonMessage)])
    #expect(connects.withLock { $0 } == 1)
  }

  @Test func close1011AfterAttachContextReconnectsWithFreshNonce() async throws {
    let daemon = FakeDaemon()
    let nonces = Mutex<[String]>([])

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let attempt = nonces.withLock { list in
        list.append(nonce)
        return list.count
      }
      let attachID = "att-1011-\(attempt).\(nonce)"
      if attempt == 1 {
        return Self.peer([daemon.contextMessage(attachID: attachID)], closing: 1011)
      }
      let attachKey = SymmetricKey(size: .bits256)
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let output = try sealer.seal(Data("recovered".utf8))
      return Self.peer([
        daemon.contextMessage(attachID: attachID),
        try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
        daemon.sealedDataFrame(counter: output.counter, ciphertext: output.ciphertext),
      ])
    }

    let events = await Self.take(3, from: channel)
    #expect(events == [.reconnecting, .connected, .output(Data("recovered".utf8))])

    let seen = nonces.withLock { $0 }
    #expect(seen.count == 2)
    #expect(Self.matchesUUIDv4(seen[0]))
    #expect(Self.matchesUUIDv4(seen[1]))
    #expect(seen[0] != seen[1])
  }

  @Test func aComputerThatDoesNotKnowThisDeviceIsNamedWhileOtherExitsKeepTheirSentence() async throws {
    let daemon = FakeDaemon()
    let cases: [(reason: String, expected: String)] = [
      ("viewer device is not approved on this daemon", Self.unknownDeviceMessage),
      ("cloud terminals are limited to approved devices on this machine", Self.unknownDeviceMessage),
      ("cloud control is read-only; cannot wake chat", "Cloud control is read-only; cannot wake chat."),
      ("", "The terminal ended."),
    ]

    for testCase in cases {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let attachID = "att-exit.\(nonce)"
        return Self.peer([
          daemon.contextMessage(attachID: attachID),
          Self.exitFrame(reason: testCase.reason),
        ])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(testCase.expected)])
      #expect(connects.withLock { $0 } == 1)
    }
  }

  @Test func custodyErrorsEndStreamBeforeConnectIsCalled() async {
    let cases: [(error: SealedAttachCustodyError, expected: String)] = [
      (.daemonNotOnRoster, Self.daemonNotOnRosterMessage),
      (.deviceNotApproved, Self.approvalRequiredMessage),
      (.daemonUnconfirmed, SealedAttachCustodyError.daemonUnconfirmed.localizedDescription),
      (
        .rosterUpgradeRequired,
        RosterError.unknownEntryKind.errorDescription ?? ""
      ),
    ]

    for testCase in cases {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { _ in throw testCase.error }
      ) { _ in
        connects.withLock { $0 += 1 }
        return Self.peer([])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(testCase.expected)])
      #expect(connects.withLock { $0 } == 0)
    }
  }

  @Test func enrolledDeviceCustodyReturnsAnchoredDaemonIdentityAndViewerKey() async throws {
    let macKeys = try DeviceKeys.generate()
    let daemonKey = Curve25519.Signing.PrivateKey()
    let secondDaemonKey = Curve25519.Signing.PrivateKey()

    var builder = RosterChainBuilder()
    let daemonDeviceID = try builder.appendGenesis(
      kind: .daemon,
      signingKey: daemonKey,
      cloudID: "daemon-primary",
      label: "Primary Mac Studio"
    )
    _ = try builder.appendAdd(
      kind: .browser,
      signingPub: macKeys.signingPublicKey,
      sealingPub: macKeys.sealingPublicKey,
      label: "Bossanova for Mac",
      signerID: daemonDeviceID,
      signerKey: daemonKey
    )
    _ = try builder.appendAdd(
      kind: .daemon,
      signingPub: secondDaemonKey.publicKey.rawRepresentation,
      cloudID: "daemon-secondary",
      label: "Secondary Build Box",
      signerID: daemonDeviceID,
      signerKey: daemonKey
    )
    let roster = try builder.verify()

    let keyStore = MemoryDeviceKeyStore(macKeys)
    let anchorStore = MemoryDeviceJoinAnchorStore()
    try anchorStore.save(
      daemonKey.publicKey.rawRepresentation,
      environment: .production,
      accountScope: "user_1"
    )

    let custody = EnrolledDeviceCustody(
      enrolment: DeviceEnrolment(deviceID: macKeys.deviceID, registryID: "reg-1"),
      keyStore: keyStore,
      joinAnchorStore: anchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { .verified(roster) }
    )

    #expect(custody.viewerDeviceID == macKeys.deviceID)
    #expect(try custody.viewerKey().rawRepresentation == macKeys.sealingPrivateKey.rawRepresentation)

    let primaryIdentity = try await custody.daemonIdentity(daemonID: "daemon-primary")
    #expect(primaryIdentity.rawRepresentation == daemonKey.publicKey.rawRepresentation)

    let secondaryIdentity = try await custody.daemonIdentity(daemonID: "daemon-secondary")
    #expect(secondaryIdentity.rawRepresentation == secondDaemonKey.publicKey.rawRepresentation)

    await #expect(throws: SealedAttachCustodyError.daemonNotOnRoster) {
      _ = try await custody.daemonIdentity(daemonID: "daemon-missing")
    }
  }

  @Test func enrolledDeviceCustodyRejectsRevokedUnanchoredEmptyFailingAndMismatchedKeys() async throws {
    let macKeys = try DeviceKeys.generate()
    let genesisDaemonKey = Curve25519.Signing.PrivateKey()
    let cliKey = Curve25519.Signing.PrivateKey()
    let vouchedDaemonKey = Curve25519.Signing.PrivateKey()
    let revokedDaemonKey = Curve25519.Signing.PrivateKey()

    var builder = RosterChainBuilder()
    let genesisDaemonID = try builder.appendGenesis(
      kind: .daemon,
      signingKey: genesisDaemonKey,
      cloudID: "daemon-unvouched",
      label: "Genesis Daemon"
    )
    let cliID = try builder.appendAdd(
      kind: .cli,
      signingPub: cliKey.publicKey.rawRepresentation,
      label: "Approver CLI",
      signerID: genesisDaemonID,
      signerKey: genesisDaemonKey
    )
    _ = try builder.appendAdd(
      kind: .browser,
      signingPub: macKeys.signingPublicKey,
      sealingPub: macKeys.sealingPublicKey,
      label: "Bossanova for Mac",
      signerID: cliID,
      signerKey: cliKey
    )
    _ = try builder.appendAdd(
      kind: .daemon,
      signingPub: vouchedDaemonKey.publicKey.rawRepresentation,
      cloudID: "daemon-vouched",
      label: "Vouched Daemon",
      signerID: cliID,
      signerKey: cliKey
    )
    let revokedDaemonID = try builder.appendAdd(
      kind: .daemon,
      signingPub: revokedDaemonKey.publicKey.rawRepresentation,
      cloudID: "daemon-revoked",
      label: "Revoked Daemon",
      signerID: cliID,
      signerKey: cliKey
    )
    try builder.appendRevoke(deviceID: revokedDaemonID, signerID: cliID, signerKey: cliKey)
    let roster = try builder.verify()

    let enrolment = DeviceEnrolment(deviceID: macKeys.deviceID, registryID: "reg-1")
    let validKeyStore = MemoryDeviceKeyStore(macKeys)
    let validAnchorStore = MemoryDeviceJoinAnchorStore()
    try validAnchorStore.save(
      cliKey.publicKey.rawRepresentation,
      environment: .production,
      accountScope: "user_1"
    )

    let baseCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: validKeyStore,
      joinAnchorStore: validAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { .verified(roster) }
    )

    let vouchedIdentity = try await baseCustody.daemonIdentity(daemonID: "daemon-vouched")
    #expect(vouchedIdentity.rawRepresentation == vouchedDaemonKey.publicKey.rawRepresentation)

    await #expect(throws: SealedAttachCustodyError.daemonRemoved) {
      _ = try await baseCustody.daemonIdentity(daemonID: "daemon-revoked")
    }

    await #expect(throws: SealedAttachCustodyError.daemonUnconfirmed) {
      _ = try await baseCustody.daemonIdentity(daemonID: "daemon-unvouched")
    }

    // Comparing its fingerprint once makes a computer nobody vouches for trusted, and only while
    // the roster still names the key compared.
    let pins = MemoryComputerPinStore()
    func pinned(_ store: MemoryDeviceJoinAnchorStore) -> EnrolledDeviceCustody {
      EnrolledDeviceCustody(
        enrolment: enrolment, keyStore: validKeyStore, joinAnchorStore: store, pinStore: pins, environment: .production,
        accountScope: "user_1", readRoster: { .verified(roster) })
    }
    try pins.save(genesisDaemonKey.publicKey.rawRepresentation, computer: "daemon-unvouched", environment: .production, accountScope: "user_1")
    for store in [validAnchorStore, MemoryDeviceJoinAnchorStore()] {
      let confirmed = try await pinned(store).daemonIdentity(daemonID: "daemon-unvouched")
      #expect(confirmed.rawRepresentation == genesisDaemonKey.publicKey.rawRepresentation)
    }
    #expect(throws: ComputerPinError.changed) {
      try pins.save(cliKey.publicKey.rawRepresentation, computer: "daemon-unvouched", environment: .production, accountScope: "user_1")
    }
    try pins.save(cliKey.publicKey.rawRepresentation, computer: "daemon-vouched", environment: .production, accountScope: "user_1")
    await #expect(throws: SealedAttachCustodyError.daemonKeyChanged) {
      _ = try await pinned(validAnchorStore).daemonIdentity(daemonID: "daemon-vouched")
    }
    try pins.save(revokedDaemonKey.publicKey.rawRepresentation, computer: "daemon-revoked", environment: .production, accountScope: "user_1")
    await #expect(throws: SealedAttachCustodyError.daemonRemoved) {
      _ = try await pinned(validAnchorStore).daemonIdentity(daemonID: "daemon-revoked")
    }

    let missingAnchorCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: validKeyStore,
      joinAnchorStore: MemoryDeviceJoinAnchorStore(),
      environment: .production,
      accountScope: "user_1",
      readRoster: { .verified(roster) }
    )
    await #expect(throws: SealedAttachCustodyError.daemonUnconfirmed) {
      _ = try await missingAnchorCustody.daemonIdentity(daemonID: "daemon-vouched")
    }

    let wrongAnchorStore = MemoryDeviceJoinAnchorStore()
    try wrongAnchorStore.save(
      Curve25519.Signing.PrivateKey().publicKey.rawRepresentation,
      environment: .production,
      accountScope: "user_1"
    )
    let wrongAnchorCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: validKeyStore,
      joinAnchorStore: wrongAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { .verified(roster) }
    )
    await #expect(throws: SealedAttachCustodyError.daemonUnconfirmed) {
      _ = try await wrongAnchorCustody.daemonIdentity(daemonID: "daemon-vouched")
    }

    let emptyRosterCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: validKeyStore,
      joinAnchorStore: validAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { .empty }
    )
    await #expect(throws: SealedAttachCustodyError.deviceNotApproved) {
      _ = try await emptyRosterCustody.daemonIdentity(daemonID: "daemon-vouched")
    }

    let nonTransientRosterErrors: [(any Error, SealedAttachCustodyError)] = [
      (RosterError.badSignature, .rosterUnverified),
      (BackendError(.unauthenticated, "session expired"), .signInExpired),
      (BackendError(.forbidden, "not allowed"), .checkFailed),
      (URLError(.serverCertificateUntrusted), .checkFailed),
    ]
    for (rosterError, expected) in nonTransientRosterErrors {
      let failingRosterCustody = EnrolledDeviceCustody(
        enrolment: enrolment,
        keyStore: validKeyStore,
        joinAnchorStore: validAnchorStore,
        environment: .production,
        accountScope: "user_1",
        readRoster: { throw rosterError }
      )
      await #expect(throws: expected) {
        _ = try await failingRosterCustody.daemonIdentity(daemonID: "daemon-vouched")
      }
    }

    let outdatedRosterCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: validKeyStore,
      joinAnchorStore: validAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { throw RosterError.unknownEntryKind }
    )
    await #expect(throws: SealedAttachCustodyError.rosterUpgradeRequired) {
      _ = try await outdatedRosterCustody.daemonIdentity(daemonID: "daemon-vouched")
    }

    let offlineError = BackendError(.offline, "Bossanova Cloud is unreachable")
    let offlineRosterCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: validKeyStore,
      joinAnchorStore: validAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { throw offlineError }
    )
    await #expect(throws: offlineError) {
      _ = try await offlineRosterCustody.daemonIdentity(daemonID: "daemon-vouched")
    }

    let hostUnreachableError = URLError(.cannotConnectToHost)
    let unreachableRosterCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: validKeyStore,
      joinAnchorStore: validAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { throw hostUnreachableError }
    )
    await #expect(throws: hostUnreachableError) {
      _ = try await unreachableRosterCustody.daemonIdentity(daemonID: "daemon-vouched")
    }

    let missingKeysCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: MemoryDeviceKeyStore(nil),
      joinAnchorStore: validAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { .verified(roster) }
    )
    #expect(throws: SealedAttachCustodyError.deviceNotApproved) {
      _ = try missingKeysCustody.viewerKey()
    }
    await #expect(throws: SealedAttachCustodyError.deviceNotApproved) {
      _ = try await missingKeysCustody.daemonIdentity(daemonID: "daemon-vouched")
    }

    let otherKeys = try DeviceKeys.generate()
    let mismatchedKeysCustody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: MemoryDeviceKeyStore(otherKeys),
      joinAnchorStore: validAnchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: { .verified(roster) }
    )
    #expect(throws: SealedAttachCustodyError.deviceNotApproved) {
      _ = try mismatchedKeysCustody.viewerKey()
    }
    await #expect(throws: SealedAttachCustodyError.deviceNotApproved) {
      _ = try await mismatchedKeysCustody.daemonIdentity(daemonID: "daemon-vouched")
    }
  }

  @Test func transientRosterTransportFailureRetriesWithBackoffOnOpenAndReconnect() async throws {
    let macKeys = try DeviceKeys.generate()
    let daemonKey = Curve25519.Signing.PrivateKey()
    var builder = RosterChainBuilder()
    let daemonDeviceID = try builder.appendGenesis(
      kind: .daemon,
      signingKey: daemonKey,
      cloudID: "daemon-1",
      label: "Primary Mac Studio"
    )
    _ = try builder.appendAdd(
      kind: .mac,
      signingPub: macKeys.signingPublicKey,
      sealingPub: macKeys.sealingPublicKey,
      label: "Bossanova for Mac",
      signerID: daemonDeviceID,
      signerKey: daemonKey
    )
    let roster = try builder.verify()

    let keyStore = MemoryDeviceKeyStore(macKeys)
    let anchorStore = MemoryDeviceJoinAnchorStore()
    try anchorStore.save(
      daemonKey.publicKey.rawRepresentation,
      environment: .production,
      accountScope: "user_1"
    )

    let rosterReads = Mutex(0)
    let custody = EnrolledDeviceCustody(
      enrolment: DeviceEnrolment(deviceID: macKeys.deviceID, registryID: "reg-1"),
      keyStore: keyStore,
      joinAnchorStore: anchorStore,
      environment: .production,
      accountScope: "user_1",
      readRoster: {
        let attempt = rosterReads.withLock { count in
          count += 1
          return count
        }
        if attempt == 1 {
          throw BackendError(.offline, "Bossanova Cloud is unreachable")
        }
        if attempt == 3 {
          throw URLError(.networkConnectionLost)
        }
        return .verified(roster)
      }
    )

    let daemon = FakeDaemon(
      daemonID: "daemon-1",
      chatID: "chat-1",
      viewerDeviceID: macKeys.deviceID,
      viewerKey: macKeys.sealingPrivateKey,
      daemonKey: daemonKey
    )
    let backoffAttempts = Mutex<[Int]>([])
    let connects = Mutex(0)
    let peers = Mutex<[Peer]>([])

    let channel = AttachTerminalChannel(
      backoff: { attempt in
        backoffAttempts.withLock { $0.append(attempt) }
        return .zero
      },
      seal: { nonce in
        let viewerKey = try custody.viewerKey()
        let daemonIdentity = try await custody.daemonIdentity(daemonID: daemon.daemonID)
        return SealedAttach(
          daemonID: daemon.daemonID,
          chatID: daemon.chatID,
          viewerDeviceID: custody.viewerDeviceID,
          viewerKey: viewerKey,
          daemonIdentity: daemonIdentity,
          nonce: nonce
        )
      }
    ) { nonce in
      let nonce = try #require(nonce)
      let index = connects.withLock { count in
        count += 1
        return count
      }
      let attachID = "att-transient-\(index).\(nonce)"
      let attachKey = SymmetricKey(size: .bits256)
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let output = try sealer.seal(Data("chunk-\(index)".utf8))
      let peer = Peer { _, _ in }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      peer.deliver(daemon.sealedDataFrame(counter: output.counter, ciphertext: output.ciphertext))
      peers.withLock { $0.append(peer) }
      return peer
    }

    var events: [TerminalEvent] = []
    for await event in await channel.events() {
      events.append(event)
      if event == .output(Data("chunk-1".utf8)) {
        let firstPeer = try #require(peers.withLock { $0.first })
        firstPeer.shut(1006)
      } else if event == .output(Data("chunk-2".utf8)) {
        break
      }
    }
    await channel.close()

    #expect(
      events == [
        .reconnecting,
        .connected,
        .output(Data("chunk-1".utf8)),
        .reconnecting,
        .reconnecting,
        .connected,
        .output(Data("chunk-2".utf8)),
      ]
    )
    #expect(rosterReads.withLock { $0 } == 4)
    #expect(connects.withLock { $0 } == 2)
    #expect(backoffAttempts.withLock { $0 } == [1, 1, 2])
  }

  @Test func nonTransientRosterFailuresEndTheStreamSayingWhyWithoutReconnect() async throws {
    let macKeys = try DeviceKeys.generate()
    let daemonKey = Curve25519.Signing.PrivateKey()
    let keyStore = MemoryDeviceKeyStore(macKeys)
    let anchorStore = MemoryDeviceJoinAnchorStore()
    try anchorStore.save(
      daemonKey.publicKey.rawRepresentation,
      environment: .production,
      accountScope: "user_1"
    )

    let cases: [(any Error, SealedAttachCustodyError)] = [
      (RosterError.badSignature, .rosterUnverified),
      (RosterError.rollback, .rosterRolledBack),
      (BackendError(.unauthenticated, "expired"), .signInExpired),
      (BackendError(.forbidden, "denied"), .checkFailed),
      (URLError(.serverCertificateUntrusted), .checkFailed),
    ]

    for (failure, why) in cases {
      let custody = EnrolledDeviceCustody(
        enrolment: DeviceEnrolment(deviceID: macKeys.deviceID, registryID: "reg-1"),
        keyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: "user_1",
        readRoster: { throw failure }
      )
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in
          let viewerKey = try custody.viewerKey()
          let daemonIdentity = try await custody.daemonIdentity(daemonID: "daemon-1")
          return SealedAttach(
            daemonID: "daemon-1",
            chatID: "chat-1",
            viewerDeviceID: custody.viewerDeviceID,
            viewerKey: viewerKey,
            daemonIdentity: daemonIdentity,
            nonce: nonce
          )
        }
      ) { _ in
        connects.withLock { $0 += 1 }
        return Self.peer([])
      }

      let events = await Self.take(10, from: channel)
      #expect(events == [.ended(why.localizedDescription)])
      #expect(connects.withLock { $0 } == 0)
    }
  }

  private final class GatedSendSocket: AttachSocket, @unchecked Sendable {
    private let peer: Peer
    private let lock = NSLock()
    private var inFlight = 0
    private var maxConcurrentSends = 0
    private var sendCount = 0
    private var firstEntered = false
    private var firstEnteredWaiter: CheckedContinuation<Void, Never>?
    private var firstReleaseGate: CheckedContinuation<Void, Never>?
    private var firstReleased = false
    private var recordedSends: [Data] = []

    init(_ peer: Peer) {
      self.peer = peer
    }

    var maxInFlight: Int { lock.withLock { maxConcurrentSends } }
    var sent: [Data] { lock.withLock { recordedSends } }

    func waitForFirstSend() async {
      await withCheckedContinuation { continuation in
        lock.lock()
        if firstEntered {
          lock.unlock()
          continuation.resume()
        } else {
          firstEnteredWaiter = continuation
          lock.unlock()
        }
      }
    }

    func releaseFirstSend() {
      lock.lock()
      firstReleased = true
      let gate = firstReleaseGate
      firstReleaseGate = nil
      lock.unlock()
      gate?.resume()
    }

    func send(_ data: Data) async throws {
      let callNumber: Int = lock.withLock {
        inFlight += 1
        maxConcurrentSends = max(maxConcurrentSends, inFlight)
        sendCount += 1
        return sendCount
      }
      if callNumber == 1 {
        let waiter: CheckedContinuation<Void, Never>? = lock.withLock {
          firstEntered = true
          let existing = firstEnteredWaiter
          firstEnteredWaiter = nil
          return existing
        }
        waiter?.resume()
        await withCheckedContinuation { continuation in
          lock.lock()
          if firstReleased {
            lock.unlock()
            continuation.resume()
          } else {
            firstReleaseGate = continuation
            lock.unlock()
          }
        }
      } else {
        await Task.yield()
      }
      lock.withLock {
        recordedSends.append(data)
        inFlight -= 1
      }
      try await peer.send(data)
    }

    func receive() async throws -> AttachMessage { try await peer.receive() }
    var closeCode: Int { peer.closeCode }
    func close() {
      releaseFirstSend()
      peer.close()
    }
  }

  @Test func concurrentSealedSendsSerializeSocketTransmissionInStrictCounterOrder() async throws {
    let daemon = FakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let state = Mutex<(socket: GatedSendSocket?, attachID: String?)>((nil, nil))

    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let attachID = "att-concurrent-send.\(nonce)"
      let peer = Peer { _, _ in }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      let socket = GatedSendSocket(peer)
      state.withLock { $0 = (socket, attachID) }
      return socket
    }

    var gatedSocket: GatedSendSocket?
    var attachID: String?
    for await event in await channel.events() {
      if event == .connected {
        let snapshot = state.withLock { $0 }
        let socket = try #require(snapshot.socket)
        let id = try #require(snapshot.attachID)
        gatedSocket = socket
        attachID = id

        let firstTask = Task {
          await channel.send(Data("first".utf8))
        }
        await socket.waitForFirstSend()

        let followUps = (1...16).map { index in
          Task {
            await channel.send(Data("chunk-\(index)".utf8))
          }
        }
        for _ in 0..<20 {
          await Task.yield()
        }

        #expect(socket.maxInFlight == 1)
        #expect(socket.sent.isEmpty)

        socket.releaseFirstSend()
        await firstTask.value
        for task in followUps {
          await task.value
        }
        break
      }
    }
    await channel.close()

    let socket = try #require(gatedSocket)
    let resolvedAttachID = try #require(attachID)
    #expect(socket.maxInFlight == 1)
    let sent = socket.sent
    #expect(sent.count == 17)

    var opener = try daemon.viewerOpener(attachKey: attachKey, attachID: resolvedAttachID)
    var decrypted: [String] = []
    for (index, frame) in sent.enumerated() {
      let decoded = try #require(Self.decodeSealedFrame(frame))
      #expect(decoded.kind == AttachFrame.Kind.sealedData.rawValue)
      #expect(decoded.counter == UInt64(index + 1))
      let plaintext = try opener.open(counter: decoded.counter, ciphertext: decoded.ciphertext)
      decrypted.append(String(decoding: plaintext, as: UTF8.self))
    }

    #expect(decrypted.first == "first")
    let expectedFollowUps = Set((1...16).map { "chunk-\($0)" })
    #expect(Set(decrypted.dropFirst()) == expectedFollowUps)
  }

  private final class ScriptedRosterHTTPClient: HTTPClientInterface, Sendable {
    enum Step: Sendable {
      case fail(Code, String, (any Error)?)
      case ok(Data)
    }

    private let steps: Mutex<[Step]>
    private let callCount = Mutex(0)

    init(_ steps: [Step]) {
      self.steps = Mutex(steps)
    }

    var calls: Int { callCount.withLock { $0 } }

    @discardableResult
    func unary(
      request: HTTPRequest<Data?>,
      onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
      onResponse: @escaping @Sendable (HTTPResponse) -> Void
    ) -> Cancelable {
      callCount.withLock { $0 += 1 }
      let step: Step = steps.withLock { remaining in
        remaining.count > 1 ? remaining.removeFirst() : remaining[0]
      }
      switch step {
      case .fail(let code, let message, let exception):
        onResponse(
          HTTPResponse(
            code: code,
            headers: [:],
            message: nil,
            trailers: [:],
            error: ConnectError(code: code, message: message, exception: exception),
            tracingInfo: nil
          )
        )
      case .ok(let data):
        onResponse(
          HTTPResponse(
            code: .ok,
            headers: ["content-type": ["application/proto"]],
            message: data,
            trailers: [:],
            error: nil,
            tracingInfo: nil
          )
        )
      }
      return Cancelable {}
    }

    func stream(
      request: HTTPRequest<Data?>,
      responseCallbacks: ResponseCallbacks
    ) -> RequestCallbacks<Data> {
      responseCallbacks.receiveClose(.ok, [:], nil)
      return RequestCallbacks(cancel: {}, sendData: { _ in }, sendClose: {})
    }
  }

  private final class StubRefreshURLProtocol: URLProtocol, @unchecked Sendable {
    enum Reply: Sendable {
      case error(any Error)
      case json(Int, Data)
    }

    static let replies = Mutex<[Reply]>([])

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
      let next: Reply = Self.replies.withLock { queue in
        if queue.isEmpty {
          return .error(URLError(.unknown))
        }
        return queue.count > 1 ? queue.removeFirst() : queue[0]
      }
      switch next {
      case .error(let error):
        client?.urlProtocol(self, didFailWithError: error)
      case .json(let status, let data):
        let response = HTTPURLResponse(
          url: request.url ?? URL(string: "https://api.workos.com/user_management/authenticate")!,
          statusCode: status,
          httpVersion: nil,
          headerFields: ["Content-Type": "application/json"]
        )!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: data)
        client?.urlProtocolDidFinishLoading(self)
      }
    }

    override func stopLoading() {}
  }

  private static func jwtToken(exp: Int) -> String {
    let payload = Data(#"{"exp":\#(exp)}"#.utf8).base64EncodedString()
    return "h.\(payload).s"
  }

  private static func makeProductionRosterSetup(
    daemonID: String = "daemon-1",
    userScope: String = "user_prod_test"
  ) throws -> (
    macKeys: DeviceKeys,
    daemonKey: Curve25519.Signing.PrivateKey,
    enrolment: DeviceEnrolment,
    keyStore: MemoryDeviceKeyStore,
    anchorStore: MemoryDeviceJoinAnchorStore,
    rosterData: Data,
    rosterStore: RosterStore,
    tempDir: URL
  ) {
    let macKeys = try DeviceKeys.generate()
    let daemonKey = Curve25519.Signing.PrivateKey()
    var builder = RosterChainBuilder(userScope: userScope)
    let daemonDeviceID = try builder.appendGenesis(
      kind: .daemon,
      signingKey: daemonKey,
      cloudID: daemonID,
      label: "Primary Mac Studio"
    )
    _ = try builder.appendAdd(
      kind: .browser,
      signingPub: macKeys.signingPublicKey,
      sealingPub: macKeys.sealingPublicKey,
      label: "Bossanova for Mac",
      signerID: daemonDeviceID,
      signerKey: daemonKey
    )
    let rosterData = try builder.listResponseData()
    let keyStore = MemoryDeviceKeyStore(macKeys)
    let anchorStore = MemoryDeviceJoinAnchorStore()
    try anchorStore.save(
      daemonKey.publicKey.rawRepresentation,
      environment: .production,
      accountScope: userScope
    )
    let tempDir = FileManager.default.temporaryDirectory
      .appendingPathComponent("boss-sealed-attach-\(UUID().uuidString)", isDirectory: true)
    let rosterStore = RosterStore(directory: tempDir, environment: .production)
    return (
      macKeys,
      daemonKey,
      DeviceEnrolment(deviceID: macKeys.deviceID, registryID: "reg-1"),
      keyStore,
      anchorStore,
      rosterData,
      rosterStore,
      tempDir
    )
  }

  private static func runSealedChannelWithCustody(
    custody: EnrolledDeviceCustody,
    daemon: FakeDaemon,
    outputText: String,
    takeCount: Int
  ) async -> (events: [TerminalEvent], connects: Int) {
    let connects = Mutex(0)
    let channel = AttachTerminalChannel(
      backoff: { _ in .zero },
      seal: { nonce in
        let viewerKey = try custody.viewerKey()
        let daemonIdentity = try await custody.daemonIdentity(daemonID: daemon.daemonID)
        return SealedAttach(
          daemonID: daemon.daemonID,
          chatID: daemon.chatID,
          viewerDeviceID: custody.viewerDeviceID,
          viewerKey: viewerKey,
          daemonIdentity: daemonIdentity,
          nonce: nonce
        )
      }
    ) { nonce in
      connects.withLock { $0 += 1 }
      let attachID = "att-prod.\(nonce ?? "")"
      let attachKey = SymmetricKey(size: .bits256)
      var sealer = try daemon.daemonSealer(attachKey: attachKey, attachID: attachID)
      let f1 = try sealer.seal(Data(outputText.utf8))
      return Self.peer([
        daemon.contextMessage(attachID: attachID),
        try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey),
        daemon.sealedDataFrame(counter: f1.counter, ciphertext: f1.ciphertext),
      ])
    }
    let events = await Self.take(takeCount, from: channel)
    return (events, connects.withLock { $0 })
  }

  @Test func productionRosterTimeoutRetriesAndConnects() async throws {
    let setup = try Self.makeProductionRosterSetup()
    defer { try? FileManager.default.removeItem(at: setup.tempDir) }

    let http = ScriptedRosterHTTPClient([
      .fail(.deadlineExceeded, "The request timed out.", URLError(.timedOut)),
      .fail(.deadlineExceeded, "deadline exceeded", nil),
      .ok(setup.rosterData),
    ])
    let tokens = CloudTokens(
      accessToken: Self.jwtToken(exp: 4_102_444_800),
      refreshToken: "r",
      email: "user@example.com",
      environment: .production
    )
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(tokens)),
      contentGate: .enrolled(setup.enrolment, keys: setup.macKeys),
      httpClient: http
    )
    let custody = EnrolledDeviceCustody(
      enrolment: setup.enrolment,
      keyStore: setup.keyStore,
      joinAnchorStore: setup.anchorStore,
      environment: .production,
      accountScope: "user_prod_test",
      readRoster: {
        try await backend.verifiedRoster(store: setup.rosterStore, userSubject: "user_prod_test")
      }
    )
    let daemon = FakeDaemon(
      daemonID: "daemon-1",
      chatID: "chat-1",
      viewerDeviceID: setup.macKeys.deviceID,
      viewerKey: setup.macKeys.sealingPrivateKey,
      daemonKey: setup.daemonKey
    )

    let result = await Self.runSealedChannelWithCustody(
      custody: custody,
      daemon: daemon,
      outputText: "after-timeout",
      takeCount: 4
    )
    #expect(result.events == [.reconnecting, .reconnecting, .connected, .output(Data("after-timeout".utf8))])
    #expect(result.connects == 1)
    #expect(http.calls == 3)
  }

  @Test func productionRosterDNSAndNetworkURLErrorsRetryAndConnect() async throws {
    let setup = try Self.makeProductionRosterSetup()
    defer { try? FileManager.default.removeItem(at: setup.tempDir) }

    let http = ScriptedRosterHTTPClient([
      .fail(.unknown, "dns lookup failed", URLError(.dnsLookupFailed)),
      .fail(.unknown, "call is active", URLError(.callIsActive)),
      .fail(.unknown, "cannot load from network", URLError(.cannotLoadFromNetwork)),
      .ok(setup.rosterData),
    ])
    let tokens = CloudTokens(
      accessToken: Self.jwtToken(exp: 4_102_444_800),
      refreshToken: "r",
      email: "user@example.com",
      environment: .production
    )
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(tokens)),
      contentGate: .enrolled(setup.enrolment, keys: setup.macKeys),
      httpClient: http
    )
    let custody = EnrolledDeviceCustody(
      enrolment: setup.enrolment,
      keyStore: setup.keyStore,
      joinAnchorStore: setup.anchorStore,
      environment: .production,
      accountScope: "user_prod_test",
      readRoster: {
        try await backend.verifiedRoster(store: setup.rosterStore, userSubject: "user_prod_test")
      }
    )
    let daemon = FakeDaemon(
      daemonID: "daemon-1",
      chatID: "chat-1",
      viewerDeviceID: setup.macKeys.deviceID,
      viewerKey: setup.macKeys.sealingPrivateKey,
      daemonKey: setup.daemonKey
    )

    let result = await Self.runSealedChannelWithCustody(
      custody: custody,
      daemon: daemon,
      outputText: "after-dns",
      takeCount: 5
    )
    #expect(
      result.events == [
        .reconnecting,
        .reconnecting,
        .reconnecting,
        .connected,
        .output(Data("after-dns".utf8)),
      ]
    )
    #expect(result.connects == 1)
    #expect(http.calls == 4)
  }

  @Test func aTokenRefreshThatGotNoAnswerRetriesAndConnects() async throws {
    let setup = try Self.makeProductionRosterSetup()
    defer { try? FileManager.default.removeItem(at: setup.tempDir) }

    let refreshedJSON = try JSONSerialization.data(withJSONObject: [
      "access_token": Self.jwtToken(exp: 4_102_444_800),
      "refresh_token": "fresh-r",
    ])
    StubRefreshURLProtocol.replies.withLock {
      $0 = [
        .error(URLError(.notConnectedToInternet)),
        .json(503, Data(#"{"message":"Service unavailable"}"#.utf8)),
        .json(200, refreshedJSON),
      ]
    }
    let sessionConfig = URLSessionConfiguration.ephemeral
    sessionConfig.protocolClasses = [StubRefreshURLProtocol.self]
    let authSession = URLSession(configuration: sessionConfig)

    let expiredTokens = CloudTokens(
      accessToken: Self.jwtToken(exp: 1),
      refreshToken: "old-r",
      email: "user@example.com",
      environment: .production
    )
    let http = ScriptedRosterHTTPClient([.ok(setup.rosterData)])
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(expiredTokens), session: authSession),
      contentGate: .enrolled(setup.enrolment, keys: setup.macKeys),
      httpClient: http
    )
    let custody = EnrolledDeviceCustody(
      enrolment: setup.enrolment,
      keyStore: setup.keyStore,
      joinAnchorStore: setup.anchorStore,
      environment: .production,
      accountScope: "user_prod_test",
      readRoster: {
        try await backend.verifiedRoster(store: setup.rosterStore, userSubject: "user_prod_test")
      }
    )
    let daemon = FakeDaemon(
      daemonID: "daemon-1",
      chatID: "chat-1",
      viewerDeviceID: setup.macKeys.deviceID,
      viewerKey: setup.macKeys.sealingPrivateKey,
      daemonKey: setup.daemonKey
    )

    #expect(
      CloudBackend.map(
        ConnectError(code: .unauthenticated, message: "offline", exception: URLError(.notConnectedToInternet))
      ).kind == .offline
    )

    let result = await Self.runSealedChannelWithCustody(
      custody: custody,
      daemon: daemon,
      outputText: "after-refresh",
      takeCount: 4
    )
    #expect(result.events == [.reconnecting, .reconnecting, .connected, .output(Data("after-refresh".utf8))])
    #expect(result.connects == 1)
    #expect(http.calls == 1)
  }

  @Test func productionTrustAndSecurityFailuresFailClosedWithoutReconnect() async throws {
    let setup = try Self.makeProductionRosterSetup()
    defer { try? FileManager.default.removeItem(at: setup.tempDir) }

    var tamperedResponse = try Bossanova_V1_ListDeviceRosterResponse(serializedBytes: setup.rosterData)
    var tamperedSig = tamperedResponse.entries[0].signature
    tamperedSig[0] ^= 0xFF
    tamperedResponse.entries[0].signature = tamperedSig
    let tamperedData = try tamperedResponse.serializedData()

    let tokens = CloudTokens(
      accessToken: Self.jwtToken(exp: 4_102_444_800),
      refreshToken: "r",
      email: "user@example.com",
      environment: .production
    )
    let daemon = FakeDaemon(
      daemonID: "daemon-1",
      chatID: "chat-1",
      viewerDeviceID: setup.macKeys.deviceID,
      viewerKey: setup.macKeys.sealingPrivateKey,
      daemonKey: setup.daemonKey
    )

    let failSteps: [(ScriptedRosterHTTPClient.Step, SealedAttachCustodyError)] = [
      (.ok(tamperedData), .rosterUnverified),
      (.fail(.unavailable, "TLS handshake failed", URLError(.secureConnectionFailed)), .checkFailed),
      (.fail(.unknown, "untrusted cert", URLError(.serverCertificateUntrusted)), .checkFailed),
      (.fail(.unauthenticated, "token expired", nil), .signInExpired),
    ]

    for (step, why) in failSteps {
      let caseDir = setup.tempDir.appendingPathComponent(UUID().uuidString, isDirectory: true)
      let store = RosterStore(directory: caseDir, environment: .production)
      let http = ScriptedRosterHTTPClient([step])
      let backend = CloudBackend(
        environment: .production,
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        contentGate: .enrolled(setup.enrolment, keys: setup.macKeys),
        httpClient: http
      )
      let custody = EnrolledDeviceCustody(
        enrolment: setup.enrolment,
        keyStore: setup.keyStore,
        joinAnchorStore: setup.anchorStore,
        environment: .production,
        accountScope: "user_prod_test",
        readRoster: {
          try await backend.verifiedRoster(store: store, userSubject: "user_prod_test")
        }
      )

      let result = await Self.runSealedChannelWithCustody(
        custody: custody,
        daemon: daemon,
        outputText: "never",
        takeCount: 10
      )
      #expect(result.events == [.ended(why.localizedDescription)])
      #expect(result.connects == 0)
      #expect(http.calls == 1)
    }

    let wrongAnchorStore = MemoryDeviceJoinAnchorStore()
    try wrongAnchorStore.save(
      Curve25519.Signing.PrivateKey().publicKey.rawRepresentation,
      environment: .production,
      accountScope: "user_prod_test"
    )
    let unanchoredDir = setup.tempDir.appendingPathComponent(UUID().uuidString, isDirectory: true)
    let unanchoredStore = RosterStore(directory: unanchoredDir, environment: .production)
    let unanchoredHTTP = ScriptedRosterHTTPClient([.ok(setup.rosterData)])
    let unanchoredBackend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(tokens)),
      contentGate: .enrolled(setup.enrolment, keys: setup.macKeys),
      httpClient: unanchoredHTTP
    )
    let unanchoredCustody = EnrolledDeviceCustody(
      enrolment: setup.enrolment,
      keyStore: setup.keyStore,
      joinAnchorStore: wrongAnchorStore,
      environment: .production,
      accountScope: "user_prod_test",
      readRoster: {
        try await unanchoredBackend.verifiedRoster(store: unanchoredStore, userSubject: "user_prod_test")
      }
    )
    let unanchoredResult = await Self.runSealedChannelWithCustody(
      custody: unanchoredCustody,
      daemon: daemon,
      outputText: "never",
      takeCount: 10
    )
    #expect(unanchoredResult.events == [.ended(SealedAttachCustodyError.daemonUnconfirmed.localizedDescription)])
    #expect(unanchoredResult.connects == 0)
    #expect(unanchoredHTTP.calls == 1)
  }
}
