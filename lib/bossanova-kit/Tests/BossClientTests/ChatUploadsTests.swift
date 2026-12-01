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

    func shut(_ code: Int) {
      lock.lock()
      closed = code
      let w = waiting
      waiting = nil
      lock.unlock()
      w?.resume(throwing: URLError(.networkConnectionLost))
    }

    var closeCode: Int { lock.withLock { closed ?? 0 } }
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

  @Test func aMachineThatRefusesUploadsIsNotAskedAgain() async throws {
    let connects = Mutex(0)
    let channel = AttachUploadChannel {
      connects.withLock { $0 += 1 }
      return Peer { peer, frame in if frame[0] == 6 { peer.shut(4005) } }
    }
    let url = try file(bytes: 10)
    defer { try? FileManager.default.removeItem(at: url) }

    let first = await channel.upload(url) { _ in }
    let second = await channel.upload(url) { _ in }

    #expect(first == .failed("File attachments need a newer boss on this machine."))
    #expect(second == first)
    #expect(connects.withLock { $0 } == 1)
  }

  @Test func anEmptyFileIsRefusedBeforeAnythingIsSent() async throws {
    let connects = Mutex(0)
    let channel = AttachUploadChannel {
      connects.withLock { $0 += 1 }
      return Peer { _, _ in }
    }
    let url = try file(bytes: 0)
    defer { try? FileManager.default.removeItem(at: url) }

    #expect(await channel.upload(url) { _ in } == .failed("File is empty."))
    #expect(connects.withLock { $0 } == 0)
  }
}
