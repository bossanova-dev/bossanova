import BossCore
import Dependencies
import Foundation
import Sharing
import Synchronization
import Testing

@testable import BossClient

#if canImport(AppKit)
import AppKit
#endif

/// Reads the test answers one by one. A read left unanswered ignores cancellation, as one stuck
/// on a dead connection does.
private final class Reads: Sendable {
  typealias Read = CheckedContinuation<Int, Error>
  let asked: AsyncStream<Read>
  private let ask: AsyncStream<Read>.Continuation

  init() { (asked, ask) = AsyncStream.makeStream() }

  func fetch() async throws -> Int {
    try await withCheckedThrowingContinuation { ask.yield($0) }
  }
}

private final class Loadings: Sendable {
  let count = Mutex(0)
}

/// A polled key over scripted reads, and what its subscriber is told.
private final class Watched: Sendable {
  let clock = ManualClock()
  let signal: ResumeSignal
  let fake: FakeBackend
  let router: BackendRouter
  let reads = Reads()
  let told: AsyncStream<Result<Int?, any Error>>
  /// One entry each time the subscriber is told it is loading.
  let loadings = Loadings()
  let id = ResourceID("test")
  private let box = Mutex<SharedSubscription?>(nil)

  init(crossesNetwork: Bool = true) {
    signal = ResumeSignal(clock: clock)
    fake = FakeBackend(crossesNetwork: crossesNetwork)
    router = BackendRouter(fake, resume: signal)
    let (told, tell) = AsyncStream<Result<Int?, any Error>>.makeStream()
    self.told = told
    let key = withDependencies {
      $0.backend = router
      $0.readClock = clock
    } operation: {
      RemoteKey<Int>.polled(id, every: .seconds(5), cleared: -1) { [reads] _ in try await reads.fetch() }
    }
    let subscription = key.subscribe(
      context: .initialValue(0),
      subscriber: SharedSubscriber(
        callback: { tell.yield($0) },
        onLoading: { [loadings] _ in loadings.count.withLock { $0 += 1 } }))
    box.withLock { $0 = subscription }
  }

  /// Sends `cause` and lets it settle.
  func resume(_ cause: ResumeCause) async {
    signal.send(cause)
    await clock.sleeping(ResumeSignal.settle)
    clock.advance(by: ResumeSignal.settle)
  }
}

private func value(_ result: Result<Int?, any Error>?) -> Int? {
  if case .success(let v) = result { return v }
  return nil
}

private func failure(_ result: Result<Int?, any Error>?) -> String? {
  if case .failure(let e) = result { return e.localizedDescription }
  return nil
}

private let offline = BackendError(.offline, "offline")

@Suite(.timeLimit(.minutes(1))) struct ResumeTests {
  @Test("A signal during backoff reads at once, with the failure count back at zero @sessions.AC306201")
  func aSignalDuringBackoffReadsAtOnceWithTheFailureCountBackAtZero() async throws {
    let watched = Watched()
    var reads = watched.reads.asked.makeAsyncIterator()
    for delay in [250, 500, 1000, 2000] {
      await reads.next()?.resume(throwing: offline)
      await watched.clock.sleeping(.milliseconds(delay))
      watched.clock.advance(by: .milliseconds(delay))
    }
    await reads.next()?.resume(throwing: offline)
    await watched.clock.sleeping(.milliseconds(4000))

    await watched.resume(.network)

    // Read again with most of the 4s wait still to run, and the next wait is the first one.
    let again = try #require(await reads.next())
    #expect(!watched.clock.pending.contains(.milliseconds(4000)))
    again.resume(throwing: offline)
    await watched.clock.sleeping(.milliseconds(250))
  }

  @Test func aSignalAbandonsAHungReadAndItsLateAnswerNeverLands() async throws {
    let watched = Watched()
    var reads = watched.reads.asked.makeAsyncIterator()
    var told = watched.told.makeAsyncIterator()
    let hung = try #require(await reads.next())

    await watched.resume(.network)

    let second = try #require(await reads.next())
    second.resume(returning: 2)
    #expect(value(await told.next()) == 2)

    hung.resume(returning: 1)
    await watched.clock.sleeping(.seconds(5))
    watched.clock.advance(by: .seconds(5))
    try #require(await reads.next()).resume(returning: 3)
    // The abandoned read's 1 would have come before this.
    #expect(value(await told.next()) == 3)
  }

  @Test("An answer already on its way when its read was replaced is not delivered @sessions.AC306201")
  func anAnswerAlreadyOnItsWayFromAReplacedReadIsNotDelivered() async throws {
    let clock = ManualClock()
    let signal = ResumeSignal(clock: clock)
    let router = BackendRouter(FakeBackend(), resume: signal)
    let reads = Reads()
    let (told, tell) = AsyncStream<Result<Int?, any Error>>.makeStream()
    // Unlike a poll, a stream pulled one value at a time hands over what it was fetching even
    // after it was cancelled, so only the key can turn that value away.
    let key = withDependencies {
      $0.backend = router
      $0.readClock = clock
    } operation: {
      RemoteKey<Int>(ResourceID("pulled")) { [reads] _ in AsyncThrowingStream(unfolding: { try await reads.fetch() }) }
    }
    let subscription = key.subscribe(context: .initialValue(0), subscriber: SharedSubscriber(callback: { tell.yield($0) }))
    var asked = reads.asked.makeAsyncIterator()
    var heard = told.makeAsyncIterator()
    let abandoned = try #require(await asked.next())

    signal.send(.device)
    await clock.sleeping(ResumeSignal.settle)
    clock.advance(by: ResumeSignal.settle)
    let current = try #require(await asked.next())

    abandoned.resume(returning: 1)
    current.resume(returning: 2)
    #expect(value(await heard.next()) == 2)
    try #require(await asked.next()).resume(returning: 3)
    #expect(value(await heard.next()) == 3)
    subscription.cancel()
  }

  @Test("The value on screen stays across a restart @sessions.AC306201")
  func theValueOnScreenStaysAcrossARestart() async throws {
    let watched = Watched()
    var reads = watched.reads.asked.makeAsyncIterator()
    var told = watched.told.makeAsyncIterator()
    try #require(await reads.next()).resume(returning: 7)
    #expect(value(await told.next()) == 7)
    let loadings = watched.loadings.count.withLock { $0 }

    await watched.resume(.device)
    try #require(await reads.next()).resume(returning: 8)

    // Neither the cleared value nor a loading state in between.
    #expect(value(await told.next()) == 8)
    #expect(watched.loadings.count.withLock { $0 } == loadings)
  }

  @Test func causesCloseTogetherArriveAsOneTheWidest() async {
    let clock = ManualClock()
    let signal = ResumeSignal(clock: clock)
    var causes = signal.events().makeAsyncIterator()

    signal.send(.network)
    signal.send(.device)
    signal.send(.network)
    await clock.sleeping(ResumeSignal.settle)
    #expect(clock.pending == [ResumeSignal.settle], "one wait for the three")
    clock.advance(by: ResumeSignal.settle)
    #expect(await causes.next() == .device)

    signal.send(.network)
    await clock.sleeping(ResumeSignal.settle)
    clock.advance(by: ResumeSignal.settle)
    #expect(await causes.next() == .network, "nothing left over from the first three")
  }

  @Test("Two signals close together restart a read once @sessions.AC306201")
  func twoSignalsTogetherRestartOnce() async throws {
    let watched = Watched()
    var reads = watched.reads.asked.makeAsyncIterator()
    _ = await reads.next()

    watched.signal.send(.device)
    watched.signal.send(.network)
    await watched.clock.sleeping(ResumeSignal.settle)
    watched.clock.advance(by: ResumeSignal.settle)

    try #require(await reads.next()).resume(returning: 1)
    #expect(watched.fake.renewals == 1)
  }

  @Test func aPathChangeLeavesAReadThatNeverCrossesTheNetwork() async throws {
    let watched = Watched(crossesNetwork: false)
    var reads = watched.reads.asked.makeAsyncIterator()
    var told = watched.told.makeAsyncIterator()
    let first = try #require(await reads.next())

    await watched.resume(.network)
    first.resume(returning: 1)
    #expect(value(await told.next()) == 1, "the read in flight was left alone")
    #expect(watched.fake.renewals == 0)

    await watched.resume(.device)
    _ = try #require(await reads.next())
    #expect(watched.fake.renewals == 1)
  }

  @Test("A read over the network is given up on after the timeout and its connection dropped @sessions.AC306204")
  func aNetworkReadIsGivenUpOnAfterTheTimeoutAndItsConnectionDropped() async throws {
    let watched = Watched()
    var reads = watched.reads.asked.makeAsyncIterator()
    var told = watched.told.makeAsyncIterator()
    _ = await reads.next()

    await watched.clock.sleeping(polledReadTimeout)
    watched.clock.advance(by: polledReadTimeout)

    #expect(failure(await told.next()) == "Bossanova Cloud is unreachable")
    #expect(watched.fake.renewals == 1)
  }

  @Test("A read of a local backend has no timeout @sessions.AC306204")
  func aLocalReadHasNoTimeout() async throws {
    let watched = Watched(crossesNetwork: false)
    var reads = watched.reads.asked.makeAsyncIterator()
    _ = await reads.next()
    #expect(!watched.clock.pending.contains(polledReadTimeout))
  }

  @Test func healthSaysReadsAreFailingUntilOneIsAnswered() async throws {
    let watched = Watched()
    var reads = watched.reads.asked.makeAsyncIterator()
    var health = watched.router.health(of: watched.id).makeAsyncIterator()
    #expect(await health.next() == ReadHealth())

    try #require(await reads.next()).resume(returning: 1)
    let answered = try #require(await health.next())
    #expect(answered.failure == nil)
    let lastAnswer = try #require(answered.lastAnswer)

    await watched.clock.sleeping(.seconds(5))
    watched.clock.advance(by: .seconds(5))
    try #require(await reads.next()).resume(throwing: offline)
    let failing = try #require(await health.next())
    #expect(failing == ReadHealth(failure: offline, lastAnswer: lastAnswer))
    // Fail once more, so the wait to the next try is longer than the signal takes to settle.
    await watched.clock.sleeping(.milliseconds(250))
    watched.clock.advance(by: .milliseconds(250))
    try #require(await reads.next()).resume(throwing: offline)
    await watched.clock.sleeping(.milliseconds(500))

    // Try again reads at once, and the failure stands until that read is answered.
    watched.router.readAgain()
    await watched.clock.sleeping(ResumeSignal.settle)
    watched.clock.advance(by: ResumeSignal.settle)
    try #require(await reads.next()).resume(returning: 1)
    #expect(try #require(await health.next()).failure == nil)
  }

  @Test func theFirstPathReportUnusablePathsAndRepeatsChangeNothing() {
    let wifi = NetworkPath(isSatisfied: true, interface: "en0", gateways: ["192.168.1.1"])
    let cellular = NetworkPath(isSatisfied: true, interface: "pdp_ip0", gateways: [])
    let none = NetworkPath(isSatisfied: false, interface: nil, gateways: [])
    var changes = NetworkPathChanges()
    let reports: [(NetworkPath, Bool)] = [
      (wifi, false), (wifi, false), (none, false), (none, false), (wifi, true), (cellular, true), (cellular, false),
      (NetworkPath(isSatisfied: true, interface: "en0", gateways: ["10.0.0.1"]), true),
      (NetworkPath(isSatisfied: false, interface: "en0", gateways: []), false),
    ]
    for (i, (path, expected)) in reports.enumerated() {
      let replaced = changes.replaces(with: path)
      #expect(replaced == expected, "report \(i)")
    }
  }

  #if canImport(AppKit)
  @Test func waking() async {
    let clock = ManualClock()
    let signal = ResumeSignal(clock: clock)
    let center = NotificationCenter()
    var causes = signal.events().makeAsyncIterator()
    signal.observeDevice(in: center)

    center.post(name: NSWorkspace.didWakeNotification, object: nil)
    await clock.sleeping(ResumeSignal.settle)
    clock.advance(by: ResumeSignal.settle)

    #expect(await causes.next() == .device)
  }

  /// The signal the app runs with listens where the Mac announces its wakes.
  @Test func theLiveSignalHearsThisMacWake() async {
    let signal = ResumeSignal.live()
    var causes = signal.events().makeAsyncIterator()

    NSWorkspace.shared.notificationCenter.post(name: NSWorkspace.didWakeNotification, object: nil)

    #expect(await causes.next() == .device)
  }
  #endif
}
