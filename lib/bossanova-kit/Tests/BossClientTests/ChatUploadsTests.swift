import BossCrypto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Synchronization
import Testing

@testable import BossClient

@Suite struct ChatUploadsTests {
  /// A `/ws/attach` peer that answers each frame the channel sends through `respond`.
  final class Peer: AttachSocket, @unchecked Sendable {
    let lock = NSLock()
    var sent: [Data] = []
    var inbox: [AttachMessage] = []
    var waiting: CheckedContinuation<AttachMessage, Error>?
    var closed: Int?
    var closedReason: String?
    let respond: @Sendable (Peer, Data) -> Void

    init(respond: @escaping @Sendable (Peer, Data) -> Void) { self.respond = respond }

    var kinds: [UInt8] { lock.withLock { sent.map { $0[0] } } }

    func send(_ data: Data) async throws {
      lock.withLock { sent.append(data) }
      respond(self, data)
    }

    func deliver(_ m: AttachMessage) {
      lock.lock()
      if let w = waiting {
        waiting = nil
        lock.unlock()
        w.resume(returning: m)
      } else {
        inbox.append(m)
        lock.unlock()
      }
    }

    func receive() async throws -> AttachMessage {
      try await withCheckedThrowingContinuation { c in
        lock.lock()
        if !inbox.isEmpty {
          let m = inbox.removeFirst()
          lock.unlock()
          c.resume(returning: m)
        } else if closed != nil {
          lock.unlock()
          c.resume(throwing: URLError(.networkConnectionLost))
        } else {
          waiting = c
          lock.unlock()
        }
      }
    }

    func shut(_ code: Int, reason: String? = nil) {
      lock.lock()
      closed = code
      closedReason = reason
      let w = waiting
      waiting = nil
      lock.unlock()
      w?.resume(throwing: URLError(.networkConnectionLost))
    }

    var closeCode: Int { lock.withLock { closed ?? 0 } }
    var closeReason: String? { lock.withLock { closedReason } }
    func close() { shut(1000) }
  }

  static func id(_ frame: Data) -> String {
    let n = Int(frame[4])
    return String(decoding: frame[5..<5 + n], as: UTF8.self)
  }

  static func reply(_ kind: UInt8, id: String, _ rest: [UInt8]) -> AttachMessage {
    let payload = [UInt8(id.utf8.count)] + Array(id.utf8) + rest
    let n = payload.count
    return .binary(Data([kind, UInt8(n >> 16 & 0xff), UInt8(n >> 8 & 0xff), UInt8(n & 0xff)] + payload))
  }

  static func be64(_ v: UInt64) -> [UInt8] { (0..<8).map { UInt8(v >> (56 - 8 * $0) & 0xff) } }

  /// Acks every chunk with the bytes so far and accepts the file on finish.
  static let honest: @Sendable (Peer, Data) -> Void = { peer, frame in
    let id = Self.id(frame)
    let n = Int(frame[4])
    switch frame[0] {
    case 7:
      let seq = frame[(5 + n)..<(13 + n)].reduce(UInt64(0)) { $0 << 8 | UInt64($1) }
      let bytes = UInt64(peer.lock.withLock { peer.sent.filter { $0[0] == 7 }.reduce(0) { $0 + $1.count - 13 - n } })
      peer.deliver(reply(10, id: id, be64(seq) + be64(bytes)))
    case 8: peer.deliver(reply(11, id: id, [1]))
    default: break
    }
  }

  func file(bytes: Int) throws -> URL {
    let url = FileManager.default.temporaryDirectory.appending(path: "upload-\(UUID().uuidString).txt")
    try Data(repeating: 0x61, count: bytes).write(to: url)
    return url
  }

  @Test func aFileGoesUpInChunksAndComesBackAsItsUploadID() async throws {
    let peer = Peer(respond: Self.honest)
    let channel = AttachUploadChannel { peer }
    let url = try file(bytes: AttachFrame.chunkBytes * 2 + 10)
    defer { try? FileManager.default.removeItem(at: url) }
    let seen = Mutex<[Double]>([])
    let result = await channel.upload(url) { p in seen.withLock { $0.append(p) } }

    #expect(peer.kinds == [6, 7, 7, 7, 8])
    #expect(result == .uploaded(id: Self.id(peer.lock.withLock { peer.sent[0] })))
    #expect(seen.withLock { $0.last } == 1)
  }

  @Test func aSilentPeerHoldsFourChunksThenTheUploadIsAbandoned() async throws {
    let peer = Peer { _, _ in }
    let channel = AttachUploadChannel(stallTimeout: .milliseconds(200)) { peer }
    let url = try file(bytes: AttachFrame.chunkBytes * 6)
    defer { try? FileManager.default.removeItem(at: url) }

    let result = await channel.upload(url) { _ in }

    #expect(result == .failed("The upload stalled."))
    #expect(peer.kinds == [6, 7, 7, 7, 7, 9])
  }

  /// The person updates boss on the computer and tries the file again, in the same chat.
  @Test("asks an updated computer again @device-roster.AC535901") func aComputerUpdatedAfterItRefusedTakesTheNextTry() async throws {
    let connects = Mutex(0)
    let channel = AttachUploadChannel {
      let isUpdated = connects.withLock { count in
        count += 1
        return count > 1
      }
      return isUpdated ? Peer(respond: Self.honest) : Peer { peer, frame in if frame[0] == 6 { peer.shut(4005) } }
    }
    let url = try file(bytes: 10)
    defer { try? FileManager.default.removeItem(at: url) }

    #expect(await channel.upload(url) { _ in } == .failed("File attachments need a newer Bossanova on that computer."))
    guard case .uploaded = await channel.upload(url, progress: { _ in }) else {
      Issue.record("the updated computer was not asked")
      return
    }
  }

  @Test("offers another try only where it can end differently @device-roster.AC535901") func onlyWhatAnotherTryCanChangeIsOfferedOne() async throws {
    let url = try file(bytes: 10)
    let empty = try file(bytes: 0)
    defer {
      try? FileManager.default.removeItem(at: url)
      try? FileManager.default.removeItem(at: empty)
    }
    let accepts = AttachUploadChannel { Peer(respond: Self.honest) }
    func closing(_ code: Int) -> AttachUploadChannel {
      AttachUploadChannel { Peer { peer, frame in if frame[0] == 6 { peer.shut(code) } } }
    }
    func refusing(_ why: SealedAttachCustodyError) -> AttachUploadChannel {
      AttachUploadChannel(seal: { _ in throw why }) { _ in Peer { _, _ in } }
    }
    let cases: [(String, AttachUploadChannel, URL, canRetry: Bool)] = [
      ("an empty file", accepts, empty, false),
      ("a file that is gone", accepts, URL(filePath: "/nonexistent/\(UUID().uuidString)"), false),
      ("a deleted chat", closing(4003), url, false),
      ("a removed computer", refusing(.daemonRemoved), url, false),
      ("an outdated app", refusing(.rosterUpgradeRequired), url, false),
      ("an outdated computer", closing(4005), url, true),
      ("a dropped connection", closing(1006), url, true),
      ("a computer to confirm", refusing(.daemonUnconfirmed), url, true),
    ]
    for (label, channel, file, canRetry) in cases {
      guard case .failed(let why, let offered) = await channel.upload(file, progress: { _ in }) else {
        Issue.record("\(label): expected a refusal")
        continue
      }
      #expect(offered == canRetry, "\(label): \(why)")
    }
  }

  @Test func anEmptyFileIsRefusedBeforeAnythingIsSent() async throws {
    let connects = Mutex(0)
    let channel = AttachUploadChannel {
      connects.withLock { $0 += 1 }
      return Peer { _, _ in }
    }
    let url = try file(bytes: 0)
    defer { try? FileManager.default.removeItem(at: url) }

    #expect(await channel.upload(url) { _ in } == .failed("File is empty.", canRetry: false))
    #expect(connects.withLock { $0 } == 0)
  }

  private static let encryptionFailedMessage =
    "The upload's encryption check failed, so it was stopped."
  private static let keyTimeoutMessage =
    "The encryption key did not arrive in time. Try again."
  private static let approvalRequiredMessage =
    "Approve this Mac under Settings › Security & access to attach files on this computer."
  private static let unknownDeviceMessage =
    "This Mac is approved, but this computer doesn’t know it yet, or is signed in to another account. Check on that computer that Bossanova is signed in to this account, then try again."
  private static let daemonNotOnRosterMessage =
    "This computer isn’t one of your devices yet. It asks to join by itself: approve it on another of your devices, or on the web under Settings › Devices."
  private static let cloudUnreachableMessage =
    "Could not reach Bossanova Cloud to upload."
  private static let oldDaemonMessage =
    "File attachments need a newer Bossanova on that computer."
  private static let connectionClosedMessage =
    "Connection closed before the upload finished."
  private static let uuidV4Pattern =
    #"^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$"#

  private struct SealedFakeDaemon: Sendable {
    var daemonID: String = "daemon-upload-1"
    var chatID: String = "chat-upload-1"
    var viewerDeviceID: String = "dev_viewer_upload_1"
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

    func sealedKeyFrame(
      attachID: String,
      attachKey: SymmetricKey,
      signingKey: Curve25519.Signing.PrivateKey? = nil
    ) throws -> AttachMessage {
      let context = AttachContext(
        daemonID: daemonID,
        viewerDeviceID: viewerDeviceID,
        attachID: attachID,
        chatID: chatID
      )
      let sealed = try AttachKey.seal(
        key: attachKey,
        viewer: viewerKey.publicKey,
        identity: signingKey ?? daemonKey,
        context: context
      )
      let boxLength = withUnsafeBytes(of: UInt32(sealed.box.count).bigEndian) { Data($0) }
      return .binary(AttachFrame.frame(.sealedKey, boxLength + sealed.box + sealed.signature))
    }

    func exitFrame(reason: String) -> AttachMessage {
      struct ExitPayload: Encodable {
        var exit_code: Int
        var reason: String
      }
      let data = try! JSONEncoder().encode(ExitPayload(exit_code: 1, reason: reason))
      return .binary(AttachFrame.frame(.exit, data))
    }
  }

  private final class SealedUploadReceiver: @unchecked Sendable {
    struct ChunkRecord: Sendable {
      var uploadID: String
      var frameSeq: UInt64
      var plainUploadID: String
      var plainSeq: UInt64
      var totalSize: UInt64
      var counter: UInt64
      var frameLength: Int
      var bytes: Data
    }

    private let lock = NSLock()
    private var opener: FrameOpener
    private var records: [ChunkRecord] = []
    private var assembled: [String: Data] = [:]
    private var openErrors: [String] = []

    init(attachKey: SymmetricKey, attachID: String) throws {
      self.opener = try FrameOpener(
        attachKey: attachKey,
        direction: .viewerUploadToDaemon,
        attachID: attachID
      )
    }

    var chunks: [ChunkRecord] { lock.withLock { records } }
    var counters: [UInt64] { lock.withLock { records.map(\.counter) } }
    var errors: [String] { lock.withLock { openErrors } }
    func bytes(for uploadID: String) -> Data { lock.withLock { assembled[uploadID] ?? Data() } }

    func handle(peer: Peer, frame: Data) {
      let id = ChatUploadsTests.id(frame)
      let n = Int(frame[4])
      switch frame[0] {
      case AttachFrame.Kind.chunk.rawValue:
        let seq = Self.readUInt64(frame, at: 5 + n)
        let body = Data(frame[(13 + n)...])
        guard body.count >= 24 else {
          lock.withLock { openErrors.append("sealed chunk too short: \(body.count)") }
          peer.deliver(ChatUploadsTests.reply(11, id: id, [0] + Array("short chunk".utf8)))
          return
        }
        let counter = Self.readUInt64(body, at: body.startIndex)
        let ciphertext = Data(body[(body.startIndex + 8)...])
        let result: Result<(ChunkRecord, UInt64), Error> = lock.withLock {
          do {
            let plain = try opener.open(counter: counter, ciphertext: ciphertext)
            guard !plain.isEmpty else {
              throw SealedAttachError.encryptionFailed
            }
            let plainIDLen = Int(plain[plain.startIndex])
            guard plain.count > 17 + plainIDLen else {
              throw SealedAttachError.encryptionFailed
            }
            let idStart = plain.startIndex + 1
            let idEnd = idStart + plainIDLen
            let plainID = String(decoding: plain[idStart..<idEnd], as: UTF8.self)
            let plainSeq = Self.readUInt64(plain, at: idEnd)
            let totalSize = Self.readUInt64(plain, at: idEnd + 8)
            let fileBytes = Data(plain[(idEnd + 16)...])
            guard plainID == id, plainSeq == seq, totalSize > 0 else {
              throw SealedAttachError.encryptionFailed
            }
            let record = ChunkRecord(
              uploadID: id,
              frameSeq: seq,
              plainUploadID: plainID,
              plainSeq: plainSeq,
              totalSize: totalSize,
              counter: counter,
              frameLength: frame.count,
              bytes: fileBytes
            )
            records.append(record)
            assembled[id, default: Data()].append(fileBytes)
            let acked = UInt64(assembled[id]?.count ?? 0)
            return .success((record, acked))
          } catch {
            openErrors.append(String(describing: error))
            return .failure(error)
          }
        }
        switch result {
        case .success(let (_, acked)):
          peer.deliver(
            ChatUploadsTests.reply(10, id: id, ChatUploadsTests.be64(seq) + ChatUploadsTests.be64(acked))
          )
        case .failure:
          peer.deliver(ChatUploadsTests.reply(11, id: id, [0] + Array("bad sealed chunk".utf8)))
        }
      case AttachFrame.Kind.finish.rawValue:
        peer.deliver(ChatUploadsTests.reply(11, id: id, [1]))
      default:
        break
      }
    }

    private static func readUInt64(_ data: Data, at index: Data.Index) -> UInt64 {
      var value: UInt64 = 0
      for offset in 0..<8 {
        value = (value << 8) | UInt64(data[index + offset])
      }
      return value
    }
  }

  private final class YieldingChunkSocket: AttachSocket, @unchecked Sendable {
    private let peer: Peer
    private let lock = NSLock()
    private var inFlightChunks = 0
    private var maxConcurrentChunks = 0

    init(_ peer: Peer) { self.peer = peer }

    var maxInFlightChunkSends: Int { lock.withLock { maxConcurrentChunks } }

    func send(_ data: Data) async throws {
      let isChunk = data.first == AttachFrame.Kind.chunk.rawValue
      if isChunk {
        lock.withLock {
          inFlightChunks += 1
          maxConcurrentChunks = max(maxConcurrentChunks, inFlightChunks)
        }
        await Task.yield()
        try? await Task.sleep(for: .milliseconds(10))
      }
      defer {
        if isChunk {
          lock.withLock { inFlightChunks -= 1 }
        }
      }
      try await peer.send(data)
    }

    func receive() async throws -> AttachMessage { try await peer.receive() }
    var closeCode: Int { peer.closeCode }
    var closeReason: String? { peer.closeReason }
    func close() { peer.close() }
  }

  private func file(data: Data) throws -> URL {
    let url = FileManager.default.temporaryDirectory.appending(path: "upload-\(UUID().uuidString).bin")
    try data.write(to: url)
    return url
  }

  private static func patternData(count: Int, seed: UInt8) -> Data {
    var bytes = [UInt8](repeating: 0, count: count)
    for i in 0..<count {
      bytes[i] = UInt8((i &+ Int(seed) &* 31) & 0xff)
    }
    return Data(bytes)
  }

  private static func matchesUUIDv4(_ value: String) -> Bool {
    value.range(of: uuidV4Pattern, options: .regularExpression) != nil
  }

  @Test func sealedUploadEncryptsChunksOnDirection3AndReassemblesExactFile() async throws {
    let daemon = SealedFakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let captured = Mutex<(peer: Peer?, receiver: SealedUploadReceiver?)>((nil, nil))

    let channel = AttachUploadChannel(
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let attachID = "att-happy.\(nonce)"
      let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
      let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      captured.withLock { $0 = (peer, receiver) }
      return peer
    }

    let payload = Self.patternData(count: AttachFrame.chunkBytes * 2 + 123, seed: 7)
    let url = try file(data: payload)
    defer { try? FileManager.default.removeItem(at: url) }

    let seenProgress = Mutex<[Double]>([])
    let result = await channel.upload(url) { p in seenProgress.withLock { $0.append(p) } }

    let snapshot = captured.withLock { $0 }
    let peer = try #require(snapshot.peer)
    let receiver = try #require(snapshot.receiver)
    let uploadID = Self.id(peer.lock.withLock { peer.sent[0] })

    #expect(result == .uploaded(id: uploadID))
    #expect(receiver.errors.isEmpty)
    #expect(peer.kinds == [6, 7, 7, 7, 8])
    #expect(receiver.chunks.count == 3)
    #expect(receiver.counters == [1, 2, 3])
    for (index, chunk) in receiver.chunks.enumerated() {
      #expect(chunk.uploadID == uploadID)
      #expect(chunk.plainUploadID == uploadID)
      #expect(chunk.frameSeq == UInt64(index))
      #expect(chunk.plainSeq == UInt64(index))
      #expect(chunk.totalSize == UInt64(payload.count))
      #expect(chunk.frameLength <= AttachFrame.maxPayload + 4)
    }
    #expect(receiver.bytes(for: uploadID) == payload)
    #expect(seenProgress.withLock { $0.last } == 1)
  }

  @Test func sealedUploadWaitsForKeyAndConcurrentFirstUploadsShareOneSocket() async throws {
    let daemon = SealedFakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let connects = Mutex(0)
    let state = Mutex<(peer: Peer?, receiver: SealedUploadReceiver?, attachID: String?)>((nil, nil, nil))

    let channel = AttachUploadChannel(
      keyTimeout: .seconds(5),
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      connects.withLock { $0 += 1 }
      let nonce = try #require(nonce)
      let attachID = "att-wait.\(nonce)"
      let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
      let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      state.withLock { $0 = (peer, receiver, attachID) }
      return peer
    }

    let dataA = Self.patternData(count: 4096, seed: 1)
    let dataB = Self.patternData(count: 5120, seed: 2)
    let urlA = try file(data: dataA)
    let urlB = try file(data: dataB)
    defer {
      try? FileManager.default.removeItem(at: urlA)
      try? FileManager.default.removeItem(at: urlB)
    }

    async let first = channel.upload(urlA) { _ in }
    async let second = channel.upload(urlB) { _ in }

    for _ in 0..<100 {
      if state.withLock({ $0.peer != nil }) { break }
      try? await Task.sleep(for: .milliseconds(5))
    }
    try? await Task.sleep(for: .milliseconds(30))

    let beforeKey = state.withLock { $0 }
    let peer = try #require(beforeKey.peer)
    let receiver = try #require(beforeKey.receiver)
    let attachID = try #require(beforeKey.attachID)

    #expect(connects.withLock { $0 } == 1)
    #expect(peer.kinds.isEmpty)

    peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))

    let (resultA, resultB) = await (first, second)
    guard case .uploaded(let idA) = resultA, case .uploaded(let idB) = resultB else {
      Issue.record("expected both uploads to succeed, got \(resultA) and \(resultB)")
      return
    }
    #expect(connects.withLock { $0 } == 1)
    #expect(receiver.errors.isEmpty)
    #expect(receiver.bytes(for: idA) == dataA)
    #expect(receiver.bytes(for: idB) == dataB)
  }

  @Test func sealedUploadTimesOutWhenKeyDoesNotArriveAndAllowsRetry() async throws {
    let daemon = SealedFakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let connects = Mutex(0)
    let firstPeer = Mutex<Peer?>(nil)

    let channel = AttachUploadChannel(
      keyTimeout: .milliseconds(80),
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let attempt = connects.withLock {
        $0 += 1
        return $0
      }
      let nonce = try #require(nonce)
      let attachID = "att-timeout-\(attempt).\(nonce)"
      if attempt == 1 {
        let peer = Peer { _, _ in }
        peer.deliver(daemon.contextMessage(attachID: attachID))
        firstPeer.withLock { $0 = peer }
        return peer
      }
      let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
      let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      return peer
    }

    let url = try file(data: Data("hello".utf8))
    defer { try? FileManager.default.removeItem(at: url) }

    let first = await channel.upload(url) { _ in }
    #expect(first == .failed(Self.keyTimeoutMessage))
    let timedOutPeer = try #require(firstPeer.withLock { $0 })
    #expect(!timedOutPeer.kinds.contains(AttachFrame.Kind.chunk.rawValue))
    #expect(timedOutPeer.closeCode == 1000)

    let second = await channel.upload(url) { _ in }
    guard case .uploaded = second else {
      Issue.record("expected retry after key timeout to succeed, got \(second)")
      return
    }
    #expect(connects.withLock { $0 } == 2)
  }

  @Test func sealedUploadFailsClosedOnBadContextMalformedJSONWrongSignerAndKind0() async throws {
    let daemon = SealedFakeDaemon()
    let imposterKey = Curve25519.Signing.PrivateKey()
    let attachKey = SymmetricKey(size: .bits256)

    let cases: [(String, @Sendable (String) throws -> [AttachMessage])] = [
      ("wrong-nonce-suffix", { _ in [daemon.contextMessage(attachID: "att-bad.00000000-0000-4000-8000-000000000000")] }),
      ("second-attach-context", { nonce in
        let id = "att-dup.\(nonce)"
        return [daemon.contextMessage(attachID: id), daemon.contextMessage(attachID: id)]
      }),
      ("malformed-text-json", { _ in [.text("{not-json")] }),
      ("wrong-signer", { nonce in
        let id = "att-imposter.\(nonce)"
        return [
          daemon.contextMessage(attachID: id),
          try daemon.sealedKeyFrame(attachID: id, attachKey: attachKey, signingKey: imposterKey),
        ]
      }),
      ("kind-0-plaintext", { nonce in
        let id = "att-kind0.\(nonce)"
        return [
          daemon.contextMessage(attachID: id),
          .binary(AttachFrame.data(Data("plaintext".utf8))),
        ]
      }),
    ]

    let url = try file(data: Data("secret-file".utf8))
    defer { try? FileManager.default.removeItem(at: url) }

    for (label, buildMessages) in cases {
      let capturedPeer = Mutex<Peer?>(nil)
      let channel = AttachUploadChannel(
        keyTimeout: .seconds(5),
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        let nonce = try #require(nonce)
        let peer = Peer { _, _ in }
        for message in try buildMessages(nonce) {
          peer.deliver(message)
        }
        capturedPeer.withLock { $0 = peer }
        return peer
      }

      let result = await channel.upload(url) { _ in }
      #expect(result == .failed(Self.encryptionFailedMessage), "case \(label) failed with \(result)")
      let peer = try #require(capturedPeer.withLock { $0 })
      #expect(peer.closeCode != 0, "case \(label) did not close socket")
      #expect(!peer.kinds.contains(AttachFrame.Kind.chunk.rawValue), "case \(label) sent a chunk")
    }
  }

  @Test func sealedUploadCustodyFailuresMintNoTokenAndOpenNoSocket() async throws {
    let cases: [(String, any Error, String)] = [
      ("daemon-not-on-roster", SealedAttachCustodyError.daemonNotOnRoster, Self.daemonNotOnRosterMessage),
      ("device-not-approved", SealedAttachCustodyError.deviceNotApproved, Self.approvalRequiredMessage),
      ("daemon-unconfirmed", SealedAttachCustodyError.daemonUnconfirmed, SealedAttachCustodyError.daemonUnconfirmed.localizedDescription),
      (
        "roster-upgrade-required",
        SealedAttachCustodyError.rosterUpgradeRequired,
        RosterError.unknownEntryKind.errorDescription ?? ""
      ),
      ("transient-transport", URLError(.notConnectedToInternet), Self.cloudUnreachableMessage),
    ]

    let url = try file(data: Data("custody-test".utf8))
    defer { try? FileManager.default.removeItem(at: url) }

    for (label, error, expectedMessage) in cases {
      let connects = Mutex(0)
      let channel = AttachUploadChannel(
        seal: { _ in throw error }
      ) { _ in
        connects.withLock { $0 += 1 }
        return Peer { _, _ in }
      }

      let result = await channel.upload(url) { _ in }
      guard case .failed(let why, _) = result else {
        Issue.record("case \(label) got \(result)")
        continue
      }
      #expect(why == expectedMessage, "case \(label)")
      #expect(connects.withLock { $0 } == 0, "case \(label) opened a socket")
    }
  }

  @Test func concurrentSealedUploadsSerializeDirection3CountersInStrictOrder() async throws {
    let daemon = SealedFakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let state = Mutex<(socket: YieldingChunkSocket?, receiver: SealedUploadReceiver?)>((nil, nil))

    let channel = AttachUploadChannel(
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      let attachID = "att-concurrent.\(nonce)"
      let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
      let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      let socket = YieldingChunkSocket(peer)
      state.withLock { $0 = (socket, receiver) }
      return socket
    }

    let dataA = Self.patternData(count: AttachFrame.chunkBytes * 2 + 50, seed: 11)
    let dataB = Self.patternData(count: AttachFrame.chunkBytes * 2 + 75, seed: 29)
    let urlA = try file(data: dataA)
    let urlB = try file(data: dataB)
    defer {
      try? FileManager.default.removeItem(at: urlA)
      try? FileManager.default.removeItem(at: urlB)
    }

    async let first = channel.upload(urlA) { _ in }
    async let second = channel.upload(urlB) { _ in }
    let (resultA, resultB) = await (first, second)

    guard case .uploaded(let idA) = resultA, case .uploaded(let idB) = resultB else {
      Issue.record("expected both concurrent uploads to succeed, got \(resultA) and \(resultB)")
      return
    }
    let snapshot = state.withLock { $0 }
    let socket = try #require(snapshot.socket)
    let receiver = try #require(snapshot.receiver)

    #expect(receiver.errors.isEmpty)
    #expect(socket.maxInFlightChunkSends == 1)
    #expect(receiver.counters == [1, 2, 3, 4, 5, 6])
    #expect(receiver.bytes(for: idA) == dataA)
    #expect(receiver.bytes(for: idB) == dataB)
  }

  @Test func sealedUploadToAnOldDaemonAsksAgainOnTheNextTry() async throws {
    let daemon = SealedFakeDaemon()
    let url = try file(data: Data("old-daemon".utf8))
    defer { try? FileManager.default.removeItem(at: url) }

    do {
      let connects = Mutex(0)
      let channel = AttachUploadChannel(
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        connects.withLock { $0 += 1 }
        let nonce = try #require(nonce)
        let peer = Peer { _, _ in }
        peer.deliver(daemon.contextMessage(attachID: "att-old.\(nonce)"))
        peer.deliver(daemon.exitFrame(reason: "upload attach: viewer devices are not supported"))
        peer.shut(1000)
        return peer
      }

      let first = await channel.upload(url) { _ in }
      let second = await channel.upload(url) { _ in }
      #expect(first == .failed(Self.oldDaemonMessage))
      #expect(second == .failed(Self.oldDaemonMessage))
      #expect(connects.withLock { $0 } == 2)
    }

    do {
      let connects = Mutex(0)
      let channel = AttachUploadChannel(
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { _ in
        connects.withLock { $0 += 1 }
        let peer = Peer { _, _ in }
        peer.shut(1011, reason: "terminal sealing is not supported on this machine")
        return peer
      }

      let first = await channel.upload(url) { _ in }
      let second = await channel.upload(url) { _ in }
      #expect(first == .failed(Self.oldDaemonMessage))
      #expect(second == .failed(Self.oldDaemonMessage))
      #expect(connects.withLock { $0 } == 2)
    }
  }

  @Test func sealedUploadNonLatchingRefusalsAndTransient1011AllowReconnect() async throws {
    let daemon = SealedFakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let url = try file(data: Data("policy-check".utf8))
    defer { try? FileManager.default.removeItem(at: url) }

    let cases: [(String, @Sendable (String) -> Peer, String)] = [
      (
        "1011-internal-error",
        { _ in
          let peer = Peer { _, _ in }
          peer.shut(1011, reason: "internal error")
          return peer
        },
        Self.connectionClosedMessage
      ),
      (
        "1011-after-context-does-not-latch",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-after-ctx.\(nonce)"))
          peer.shut(1011, reason: "terminal sealing is not supported on this machine")
          return peer
        },
        Self.connectionClosedMessage
      ),
      (
        "not-approved",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-unapproved.\(nonce)"))
          peer.deliver(daemon.exitFrame(reason: "viewer device is not approved on this daemon"))
          peer.shut(1000)
          return peer
        },
        Self.unknownDeviceMessage
      ),
      (
        "approved-devices-only",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-approved-only.\(nonce)"))
          peer.deliver(daemon.exitFrame(reason: "cloud terminals are limited to approved devices on this machine"))
          peer.shut(1000)
          return peer
        },
        Self.unknownDeviceMessage
      ),
      (
        "read-only-policy",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-ro.\(nonce)"))
          peer.deliver(daemon.exitFrame(reason: "cloud control is read-only on this machine"))
          peer.shut(1000)
          return peer
        },
        "cloud control is read-only on this machine"
      ),
      (
        "private-policy",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-priv.\(nonce)"))
          peer.deliver(daemon.exitFrame(reason: "cloud control is private on this machine"))
          peer.shut(1000)
          return peer
        },
        "cloud control is private on this machine"
      ),
      (
        "seal-unavailable",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-unavail.\(nonce)"))
          peer.deliver(daemon.exitFrame(reason: "terminal encryption is unavailable on this daemon"))
          peer.shut(1000)
          return peer
        },
        Self.encryptionFailedMessage
      ),
      (
        "upload-not-supported-other-exit",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-nosup.\(nonce)"))
          peer.deliver(daemon.exitFrame(reason: "upload: not supported by this daemon"))
          peer.shut(1000)
          return peer
        },
        Self.connectionClosedMessage
      ),
      (
        "closed-other-exit",
        { nonce in
          let peer = Peer { _, _ in }
          peer.deliver(daemon.contextMessage(attachID: "att-closed.\(nonce)"))
          peer.deliver(daemon.exitFrame(reason: "closed"))
          peer.shut(1000)
          return peer
        },
        Self.connectionClosedMessage
      ),
    ]

    for (label, firstPeerFactory, expectedMessage) in cases {
      let connects = Mutex(0)
      let channel = AttachUploadChannel(
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        let attempt = connects.withLock {
          $0 += 1
          return $0
        }
        let nonce = try #require(nonce)
        if attempt == 1 {
          return firstPeerFactory(nonce)
        }
        let attachID = "att-retry-\(label).\(nonce)"
        let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
        let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
        peer.deliver(daemon.contextMessage(attachID: attachID))
        peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
        return peer
      }

      let first = await channel.upload(url) { _ in }
      #expect(first == .failed(expectedMessage), "case \(label) got \(first)")

      let second = await channel.upload(url) { _ in }
      guard case .uploaded = second else {
        Issue.record("case \(label) should not have latched; retry got \(second)")
        return
      }
      #expect(connects.withLock { $0 } == 2, "case \(label) did not reconnect")
    }
  }

  @Test func sealedUploadReconnectUsesFreshLowercaseUUIDv4NonceAndRestartsCountersAtOne() async throws {
    let daemon = SealedFakeDaemon()
    let nonces = Mutex<[String]>([])
    let peers = Mutex<[Peer]>([])
    let receivers = Mutex<[SealedUploadReceiver]>([])

    let channel = AttachUploadChannel(
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      let nonce = try #require(nonce)
      nonces.withLock { $0.append(nonce) }
      let attachID = "att-fresh.\(nonce)"
      let attachKey = SymmetricKey(size: .bits256)
      let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
      let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
      peers.withLock { $0.append(peer) }
      receivers.withLock { $0.append(receiver) }
      return peer
    }

    let url = try file(data: Data("reconnect-check".utf8))
    defer { try? FileManager.default.removeItem(at: url) }

    let first = await channel.upload(url) { _ in }
    guard case .uploaded = first else {
      Issue.record("expected first upload to succeed, got \(first)")
      return
    }

    let firstPeer = try #require(peers.withLock { $0.first })
    firstPeer.shut(1000)
    try? await Task.sleep(for: .milliseconds(30))

    let second = await channel.upload(url) { _ in }
    guard case .uploaded = second else {
      Issue.record("expected second upload to succeed, got \(second)")
      return
    }

    let seenNonces = nonces.withLock { $0 }
    #expect(seenNonces.count == 2)
    #expect(seenNonces[0] != seenNonces[1])
    for nonce in seenNonces {
      #expect(Self.matchesUUIDv4(nonce), "expected lowercase UUIDv4, got \(nonce)")
      #expect(nonce == nonce.lowercased())
    }

    let seenReceivers = receivers.withLock { $0 }
    #expect(seenReceivers.count == 2)
    #expect(seenReceivers[0].counters == [1])
    #expect(seenReceivers[1].counters == [1])
  }

  @Test func cancelingOneUploadDuringKeyWaitLeavesSiblingUploadUnaffected() async throws {
    let daemon = SealedFakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let connects = Mutex(0)
    let state = Mutex<(peer: Peer?, receiver: SealedUploadReceiver?, attachID: String?)>((nil, nil, nil))

    let channel = AttachUploadChannel(
      keyTimeout: .seconds(5),
      seal: { nonce in daemon.makeSeal(nonce: nonce) }
    ) { nonce in
      connects.withLock { $0 += 1 }
      let nonce = try #require(nonce)
      let attachID = "att-cancel-wait.\(nonce)"
      let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
      let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
      peer.deliver(daemon.contextMessage(attachID: attachID))
      state.withLock { $0 = (peer, receiver, attachID) }
      return peer
    }

    let dataKeep = Self.patternData(count: 2048, seed: 5)
    let urlCancel = try file(data: Data("cancel-me".utf8))
    let urlKeep = try file(data: dataKeep)
    defer {
      try? FileManager.default.removeItem(at: urlCancel)
      try? FileManager.default.removeItem(at: urlKeep)
    }

    let canceledTask = Task { await channel.upload(urlCancel) { _ in } }
    let keptTask = Task { await channel.upload(urlKeep) { _ in } }

    for _ in 0..<100 {
      if state.withLock({ $0.peer != nil }) { break }
      try? await Task.sleep(for: .milliseconds(5))
    }
    try? await Task.sleep(for: .milliseconds(20))

    canceledTask.cancel()
    let canceledResult = await canceledTask.value
    #expect(canceledResult == .failed("Upload canceled."))

    let snapshot = state.withLock { $0 }
    let peer = try #require(snapshot.peer)
    let receiver = try #require(snapshot.receiver)
    let attachID = try #require(snapshot.attachID)
    peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))

    let keptResult = await keptTask.value
    guard case .uploaded(let keptID) = keptResult else {
      Issue.record("expected sibling upload to succeed, got \(keptResult)")
      return
    }
    #expect(connects.withLock { $0 } == 1)
    #expect(receiver.bytes(for: keptID) == dataKeep)
  }

  @Test func sealedUploadIgnoresValidKind13AndFailsClosedOnTamperedKind13AndHandlesDaemonOfflineText() async throws {
    let daemon = SealedFakeDaemon()
    let attachKey = SymmetricKey(size: .bits256)
    let url = try file(data: Data("kind13-test".utf8))
    defer { try? FileManager.default.removeItem(at: url) }

    do {
      let channel = AttachUploadChannel(
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        let nonce = try #require(nonce)
        let attachID = "att-k13-ok.\(nonce)"
        let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
        var daemonSealer = try FrameSealer(attachKey: attachKey, direction: .daemonToViewer, attachID: attachID)
        let sealed = try daemonSealer.seal(Data("ignored-output".utf8))
        let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
        peer.deliver(daemon.contextMessage(attachID: attachID))
        peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
        peer.deliver(.binary(AttachFrame.sealedData(AttachFrame.u64(sealed.counter) + sealed.ciphertext)))
        return peer
      }
      let result = await channel.upload(url) { _ in }
      guard case .uploaded = result else {
        Issue.record("expected upload to ignore valid kind 13, got \(result)")
        return
      }
    }

    do {
      let channel = AttachUploadChannel(
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        let nonce = try #require(nonce)
        let attachID = "att-k13-bad.\(nonce)"
        var daemonSealer = try FrameSealer(attachKey: attachKey, direction: .daemonToViewer, attachID: attachID)
        let sealed = try daemonSealer.seal(Data("tampered".utf8))
        var badCiphertext = sealed.ciphertext
        badCiphertext[badCiphertext.index(before: badCiphertext.endIndex)] ^= 0xff
        let peer = Peer { _, _ in }
        peer.deliver(daemon.contextMessage(attachID: attachID))
        peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
        peer.deliver(.binary(AttachFrame.sealedData(AttachFrame.u64(sealed.counter) + badCiphertext)))
        return peer
      }
      let result = await channel.upload(url) { _ in }
      #expect(result == .failed(Self.encryptionFailedMessage))
    }

    do {
      let connects = Mutex(0)
      let channel = AttachUploadChannel(
        seal: { nonce in daemon.makeSeal(nonce: nonce) }
      ) { nonce in
        let attempt = connects.withLock {
          $0 += 1
          return $0
        }
        let nonce = try #require(nonce)
        if attempt == 1 {
          let peer = Peer { _, _ in }
          peer.deliver(.text(#"{"type":"daemon_offline"}"#))
          return peer
        }
        let attachID = "att-online.\(nonce)"
        let receiver = try SealedUploadReceiver(attachKey: attachKey, attachID: attachID)
        let peer = Peer { peer, frame in receiver.handle(peer: peer, frame: frame) }
        peer.deliver(daemon.contextMessage(attachID: attachID))
        peer.deliver(try daemon.sealedKeyFrame(attachID: attachID, attachKey: attachKey))
        return peer
      }
      let first = await channel.upload(url) { _ in }
      #expect(first == .failed("Computer offline."))
      let second = await channel.upload(url) { _ in }
      guard case .uploaded = second else {
        Issue.record("expected reconnect after daemon offline, got \(second)")
        return
      }
      #expect(connects.withLock { $0 } == 2)
    }
  }
}
