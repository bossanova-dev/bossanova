import Dependencies
import Foundation
import Synchronization
import Testing

@testable import BossClient

/// A connection that says when it was closed.
private final class Closing: AttachSocket {
  let closes: AsyncStream<Void>
  private let closed: AsyncStream<Void>.Continuation
  private let peer: ChatUploadsTests.Peer

  init(_ peer: ChatUploadsTests.Peer) {
    self.peer = peer
    (closes, closed) = AsyncStream.makeStream()
  }

  func send(_ data: Data) async throws { try await peer.send(data) }
  func receive() async throws -> AttachMessage { try await peer.receive() }
  var closeCode: Int { peer.closeCode }
  func close() {
    peer.close()
    closed.yield()
  }
}

/// The terminal under test, its connections, and what reached each.
private struct Attached {
  typealias Peer = ChatUploadsTests.Peer

  let clock = ManualClock()
  let signal: ResumeSignal
  let channel: AttachTerminalChannel
  /// One continuation per connection asked for, in order; resuming it connects.
  let dials: AsyncStream<CheckedContinuation<any AttachSocket, Error>>

  init(backoff: Duration = .zero) {
    let clock = clock
    let signal = ResumeSignal(clock: clock)
    self.signal = signal
    let (dials, dial) = AsyncStream<CheckedContinuation<any AttachSocket, Error>>.makeStream()
    self.dials = dials
    channel = withDependencies {
      $0.resume = signal
      $0.readClock = clock
    } operation: {
      AttachTerminalChannel(backoff: { _ in backoff }) {
        try await withCheckedThrowingContinuation { dial.yield($0) }
      }
    }
  }

  func resume(_ cause: ResumeCause = .network) async {
    signal.send(cause)
    await clock.sleeping(ResumeSignal.settle)
    clock.advance(by: ResumeSignal.settle)
  }

  /// A connection that says `output`, and what is typed into it.
  static func peer(_ output: String?) -> (Peer, AsyncStream<String>) {
    let (typed, type) = AsyncStream<String>.makeStream()
    let peer = Peer { _, frame in
      if frame.first == 0 { type.yield(String(decoding: frame.dropFirst(4), as: UTF8.self)) }
    }
    if let output { peer.deliver(ChatTerminalTests.frame(0, Data(output.utf8))) }
    return (peer, typed)
  }
}

@Suite(.timeLimit(.minutes(1))) struct TerminalResumeTests {
  @Test("A signal reattaches, and the terminal keeps going with what was typed @sessions.AC306202")
  func aSignalReattachesAndTheTerminalKeepsGoingWithWhatWasTyped() async throws {
    let attached = Attached()
    await attached.channel.resize(cols: 80, rows: 24)
    var events = await attached.channel.events().makeAsyncIterator()
    var dials = attached.dials.makeAsyncIterator()
    let (first, _) = Attached.peer("hi")
    await dials.next()?.resume(returning: first)
    #expect(await events.next() == .connected)
    #expect(await events.next() == .output(Data("hi".utf8)))

    await attached.resume()
    #expect(await events.next() == .reconnecting)
    #expect(first.closeCode == 1000)
    let redial = try #require(await dials.next())
    // Typed while there is no connection.
    await attached.channel.send(Data("ls".utf8))
    await attached.channel.send(Data("\n".utf8))
    let (second, typed) = Attached.peer("again")
    redial.resume(returning: second)

    #expect(await events.next() == .connected)
    #expect(await events.next() == .output(Data("again".utf8)))
    var reached = typed.makeAsyncIterator()
    #expect(await reached.next() == "ls")
    #expect(await reached.next() == "\n")
    #expect(second.kinds.first == 1, "the size goes out before anything else")
    #expect(!first.kinds.contains(0), "nothing typed went down the old connection")
    await attached.channel.close()
  }

  @Test("Input held too long is not run later @sessions.AC306202")
  func inputHeldTooLongIsNotRunLater() async throws {
    let attached = Attached()
    var events = await attached.channel.events().makeAsyncIterator()
    var dials = attached.dials.makeAsyncIterator()
    await dials.next()?.resume(returning: Attached.peer("hi").0)
    _ = await events.next()
    _ = await events.next()
    await attached.resume()
    let redial = try #require(await dials.next())

    await attached.channel.send(Data("rm -r build\n".utf8))
    await attached.clock.sleeping(AttachTerminalChannel.heldInputLifetime)
    // `await heldExpiry.value` ignores the time limit, so nothing waits on it unless this holds.
    try #require(attached.clock.pending.contains(AttachTerminalChannel.heldInputLifetime))
    attached.clock.advance(by: AttachTerminalChannel.heldInputLifetime)
    await attached.channel.heldExpiry?.value
    let (second, typed) = Attached.peer("again")
    redial.resume(returning: second)
    while let event = await events.next(), event != .output(Data("again".utf8)) {}

    await attached.channel.send(Data("pwd".utf8))
    var reached = typed.makeAsyncIterator()
    #expect(await reached.next() == "pwd")
    await attached.channel.close()
  }

  @Test func aSignalDuringBackoffDialsAtOnce() async throws {
    let attached = Attached(backoff: .seconds(30))
    var events = await attached.channel.events().makeAsyncIterator()
    var dials = attached.dials.makeAsyncIterator()
    await dials.next()?.resume(throwing: URLError(.notConnectedToInternet))
    #expect(await events.next() == .reconnecting)
    await attached.clock.sleeping(.seconds(30))

    await attached.resume(.device)

    await dials.next()?.resume(returning: Attached.peer("hi").0)
    while let event = await events.next(), event != .output(Data("hi".utf8)) {}
    await attached.channel.close()
  }

  @Test func aConnectionThatArrivesAfterItWasAbandonedIsClosedUnused() async throws {
    let attached = Attached()
    var events = await attached.channel.events().makeAsyncIterator()
    var dials = attached.dials.makeAsyncIterator()
    let hung = try #require(await dials.next())

    await attached.resume()
    let redial = try #require(await dials.next())
    let late = Closing(Attached.peer("stale").0)
    hung.resume(returning: late)
    let (second, _) = Attached.peer("fresh")
    redial.resume(returning: second)

    #expect(await events.next() == .connected)
    #expect(await events.next() == .output(Data("fresh".utf8)))
    var closed = late.closes.makeAsyncIterator()
    _ = await closed.next()
    await attached.channel.close()
  }
}
