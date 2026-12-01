import Foundation
import Synchronization
import Testing

@testable import BossClient

@Suite struct ChatTerminalTests {
  typealias Peer = ChatUploadsTests.Peer

  static func frame(_ kind: UInt8, _ payload: Data) -> AttachMessage {
    let n = payload.count
    return .binary(Data([kind, UInt8(n >> 16 & 0xff), UInt8(n >> 8 & 0xff), UInt8(n & 0xff)]) + payload)
  }

  /// A peer that has sent `messages` and then closes with `code`.
  static func peer(_ messages: [AttachMessage], closing code: Int?) -> Peer {
    let p = Peer { _, _ in }
    for m in messages { p.deliver(m) }
    if let code { p.shut(code) }
    return p
  }

  /// The first `count` events, or all of them if the stream ends sooner.
  static func take(_ count: Int, from channel: AttachTerminalChannel) async -> [TerminalEvent] {
    var seen: [TerminalEvent] = []
    for await e in await channel.events() {
      seen.append(e)
      if seen.count == count { break }
    }
    await channel.close()
    return seen
  }

  @Test func outputArrivesAndADroppedConnectionReopensWithTheSameSize() async {
    let peers = Mutex<[Peer]>([])
    let opened = Mutex(0)
    let channel = AttachTerminalChannel(backoff: { _ in .zero }) {
      let n = opened.withLock { $0 += 1; return $0 }
      let p = n == 1
        ? Self.peer([Self.frame(0, Data("hi".utf8))], closing: 1006)
        : Self.peer([Self.frame(0, Data("again".utf8))], closing: nil)
      peers.withLock { $0.append(p) }
      return p
    }
    await channel.resize(cols: 80, rows: 24)

    let events = await Self.take(5, from: channel)

    #expect(events == [.connected, .output(Data("hi".utf8)), .reconnecting, .connected, .output(Data("again".utf8))])
    let second = peers.withLock { $0[1] }
    #expect(second.kinds.first == 1, "the size goes out before anything else")
  }

  @Test func aPrivateMachineEndsTheStreamWithWhy() async {
    let opened = Mutex(0)
    let channel = AttachTerminalChannel(backoff: { _ in .zero }) {
      opened.withLock { $0 += 1 }
      return Self.peer([], closing: 4004)
    }

    let events = await Self.take(10, from: channel)

    #expect(events == [.ended("This machine keeps its terminals private, so they open only from an approved browser or a shell.")])
    #expect(opened.withLock { $0 } == 1)
  }

  @Test func anExitEndsTheStreamWithTheDaemonsReason() async {
    let exit = Data(#"{"exit_code":1,"reason":"cloud control is read-only; cannot wake chat"}"#.utf8)
    let channel = AttachTerminalChannel(backoff: { _ in .zero }) { Self.peer([Self.frame(3, exit)], closing: nil) }

    let events = await Self.take(10, from: channel)

    #expect(events == [.connected, .ended("Cloud control is read-only; cannot wake chat.")])
  }
}
