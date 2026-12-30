import BossCore
import Dependencies
import Foundation
import Observation
import Sharing
import Synchronization

/// Whether a resource's reads are getting answers.
public struct ReadHealth: Sendable, Equatable {
  /// Why the latest read failed; nil while reads are answered.
  public var failure: BackendError?
  /// When a read was last answered.
  public var lastAnswer: Date?
  /// Each change is being told as it happens.
  public var isLive = false

  public init(failure: BackendError? = nil, lastAnswer: Date? = nil, isLive: Bool = false) {
    self.failure = failure
    self.lastAnswer = lastAnswer
    self.isLive = isLive
  }
}

/// Holds the backend every key reads through and announces changes, so signing in or out swaps
/// the data source under live views without them knowing. It also turns the resume signal into
/// a fresh read for every live key.
public final class BackendRouter: Observable, Sendable {
  private struct State {
    var backend: any BossBackend
    var generation = 0
    var listeners: [UUID: (ResourceID?, AsyncStream<(any BossBackend, Int)>.Continuation)] = [:]
    var recent = Recent()
    var health: [ResourceID: ReadHealth] = [:]
    var healthListeners: [UUID: (ResourceID, AsyncStream<ReadHealth>.Continuation)] = [:]

    mutating func setHealth(_ health: ReadHealth, of id: ResourceID) {
      guard self.health[id] ?? ReadHealth() != health else { return }
      self.health[id] = health
      for (watched, listener) in healthListeners.values where watched == id { listener.yield(health) }
    }
  }

  /// The last value each resource showed, so a view opened again draws at once while it reads
  /// afresh. Bounded, and emptied whenever the backend changes.
  private struct Recent {
    static let capacity = 32
    var values: [ResourceID: (value: any Sendable, askedAt: ContinuousClock.Instant)] = [:]
    var order: [ResourceID] = []

    mutating func set(_ id: ResourceID, _ value: any Sendable, askedAt: ContinuousClock.Instant) {
      if values.updateValue((value, askedAt), forKey: id) != nil { order.removeAll { $0 == id } }
      order.append(id)
      if order.count > Self.capacity { values[order.removeFirst()] = nil }
    }
  }

  private let observationRegistrar = ObservationRegistrar()
  private let state: Mutex<State>

  private let resume: ResumeSignal
  private let following = Mutex<Task<Void, Never>?>(nil)

  /// `resume` is the current dependency's unless a test passes its own.
  public init(_ backend: any BossBackend, resume: ResumeSignal? = nil) {
    @Dependency(\.resume) var current
    self.resume = resume ?? current
    state = Mutex(State(backend: backend))
    let causes = self.resume.events()
    following.withLock {
      $0 = Task { [weak self] in
        for await cause in causes { self?.restart(after: cause) }
      }
    }
  }

  deinit { following.withLock { $0?.cancel() } }

  /// Drops every read in flight and reads again, as the resume signal does.
  public func readAgain() { resume.send(.device) }

  /// A path change cannot strand a backend that never crosses the network, such as this Mac's
  /// bossd on its unix socket; a wake, the foreground and Try again restart every backend, since what
  /// is on screen is as old as the absence.
  private func restart(after cause: ResumeCause) {
    let backend = state.withLock { $0.backend }
    guard cause == .device || backend.crossesNetwork else { return }
    backend.renewConnections()
    state.withLock { s in
      for (_, listener) in s.listeners.values { listener.yield((s.backend, s.generation)) }
    }
  }

  /// Drops the resource's read in flight, which may be held until something changes, and asks again.
  public func readAgain(_ id: ResourceID) {
    state.withLock { s in
      for (reads, listener) in s.listeners.values where reads == id { listener.yield((s.backend, s.generation)) }
    }
  }

  public var current: any BossBackend {
    observationRegistrar.access(self, keyPath: \.current)
    return state.withLock { $0.backend }
  }

  public func set(_ backend: any BossBackend) {
    observationRegistrar.withMutation(of: self, keyPath: \.current) {
      state.withLock { s in
        s.backend = backend
        s.generation += 1
        s.recent = Recent()
        // The new backend has neither answered nor failed yet.
        for id in Array(s.health.keys) { s.setHealth(ReadHealth(), of: id) }
        for (_, listener) in s.listeners.values { listener.yield((backend, s.generation)) }
      }
    }
  }

  /// The current backend, then each one that replaces it.
  public func values() -> AsyncStream<any BossBackend> {
    let generations = backends()
    return AsyncStream { continuation in
      let task = Task {
        for await (backend, _) in generations { continuation.yield(backend) }
        continuation.finish()
      }
      continuation.onTermination = { _ in task.cancel() }
    }
  }

  /// The resource's health now, then each change to it.
  public func health(of id: ResourceID) -> AsyncStream<ReadHealth> {
    let (stream, continuation) = AsyncStream<ReadHealth>.makeStream(bufferingPolicy: .bufferingNewest(1))
    let key = UUID()
    state.withLock { s in
      s.healthListeners[key] = (id, continuation)
      continuation.yield(s.health[id] ?? ReadHealth())
    }
    continuation.onTermination = { [weak self] _ in
      self?.state.withLock { _ = $0.healthListeners.removeValue(forKey: key) }
    }
    return stream
  }

  /// Records a read's value, changed or not, then says the resource was answered.
  func answered(_ id: ResourceID, _ value: some Sendable, askedAt: ContinuousClock.Instant, generation: Int) {
    state.withLock { s in
      guard s.generation == generation else { return }
      s.recent.set(id, value, askedAt: askedAt)
      s.setHealth(ReadHealth(lastAnswer: Date(), isLive: s.health[id]?.isLive ?? false), of: id)
    }
  }

  func setLive(_ id: ResourceID, _ isLive: Bool, generation: Int) {
    state.withLock { s in
      guard s.generation == generation, var health = s.health[id] else { return }
      health.isLive = isLive
      s.setHealth(health, of: id)
    }
  }

  func failed(_ id: ResourceID, _ error: any Error, generation: Int) {
    let failure = error as? BackendError ?? BackendError(.failed, error.localizedDescription)
    state.withLock { s in
      guard s.generation == generation else { return }
      s.setHealth(ReadHealth(failure: failure, lastAnswer: s.health[id]?.lastAnswer), of: id)
    }
  }

  /// Each backend with the generation it serves, so a late answer from a replaced backend is
  /// never remembered as the new one's. A restart sends the same generation again, and so does
  /// `readAgain` to a reader of `resource`.
  public func backends(readFor resource: ResourceID? = nil) -> AsyncStream<(any BossBackend, Int)> {
    let (stream, continuation) = AsyncStream<(any BossBackend, Int)>.makeStream(bufferingPolicy: .bufferingNewest(1))
    let id = UUID()
    let first = state.withLock { s in
      s.listeners[id] = (resource, continuation)
      return (s.backend, s.generation)
    }
    continuation.yield(first)
    continuation.onTermination = { [weak self] _ in
      self?.state.withLock { _ = $0.listeners.removeValue(forKey: id) }
    }
    return stream
  }

  /// The resource's latest answer and when it was asked for. Readers of a resource are told only of
  /// answers that differ, so this with `health` is how one learns that nothing changed.
  public func latest<Value>(_ id: ResourceID, as: Value.Type) -> (value: Value, askedAt: ContinuousClock.Instant)? {
    state.withLock { s in
      guard let answer = s.recent.values[id], let value = answer.value as? Value else { return nil }
      return (value, answer.askedAt)
    }
  }

  /// The resource's value while each change to it is being told as it happens.
  func liveValue<Value>(of id: ResourceID, as: Value.Type) -> Value? {
    state.withLock { s in s.health[id]?.isLive == true ? s.recent.values[id]?.value as? Value : nil }
  }

  /// Counts the backends there have been, so something made for one is not used with the next.
  public var generation: Int { state.withLock { $0.generation } }
}

extension DependencyValues {
  /// The backend the app reads and writes through.
  public var backend: BackendRouter {
    get { self[BackendRouterKey.self] }
    set { self[BackendRouterKey.self] = newValue }
  }
}

private enum BackendRouterKey: DependencyKey {
  static let liveValue = BackendRouter(UnconfiguredBackend())
  static var previewValue: BackendRouter { BackendRouter(FakeBackend.preview()) }
  static var testValue: BackendRouter { BackendRouter(FakeBackend()) }
}

/// Polls `fetch` every `interval`, yielding only values that differ from the last. A failed
/// fetch ends the stream with its error; the key's subscription backs off and starts again.
public enum Poll {
  public static func every<Value: Sendable & Equatable>(
    _ interval: Duration, clock: any Clock<Duration> = ContinuousClock(),
    _ fetch: @escaping @Sendable () async throws -> Value
  ) -> AsyncThrowingStream<Value, Error> {
    every({ interval }, clock: clock, fetch)
  }

  /// The same, with the interval asked for after each fetch.
  static func every<Value: Sendable & Equatable>(
    _ interval: @escaping @Sendable () -> Duration, clock: any Clock<Duration>,
    _ fetch: @escaping @Sendable () async throws -> Value
  ) -> AsyncThrowingStream<Value, Error> {
    AsyncThrowingStream { continuation in
      let task = Task {
        var last: Value?
        do {
          while !Task.isCancelled {
            let v = try await fetch()
            if v != last {
              continuation.yield(v)
              last = v
            }
            try await clock.sleep(for: interval())
          }
          continuation.finish()
        } catch is CancellationError {
          continuation.finish()
        } catch {
          continuation.finish(throwing: error)
        }
      }
      continuation.onTermination = { _ in task.cancel() }
    }
  }
}

/// Identifies a remote resource. Two readers of equal ids share one subscription.
public struct ResourceID: Hashable, Sendable {
  public var name: String
  public var arguments: [String]

  public init(_ name: String, _ arguments: String...) {
    self.name = name
    self.arguments = arguments
  }
}

/// Lets only the latest of a subscription's reads deliver, so a late answer from an abandoned
/// one never overwrites a newer one.
actor ReadTurns {
  private var latest = 0

  /// Starts a new turn, ending every earlier one.
  func next() -> Int {
    latest += 1
    return latest
  }

  /// Runs `deliver` if `turn` is still the latest.
  func deliver(_ turn: Int, _ deliver: @Sendable () -> Void) {
    if turn == latest { deliver() }
  }
}

/// How long a polled read may go unanswered before it counts as failed: the web's
/// ATTEMPT_TIMEOUT_MS, which these same reads run under against the same server. Without it the
/// system waits 60s. Streams and writes have no such limit.
public let polledReadTimeout: Duration = .seconds(10)

/// `fetch`, given up on after `timeout`. An abandoned `fetch` is cancelled and not waited for, so
/// one that ignores cancellation cannot hold its resource.
func withDeadline<Value: Sendable>(
  _ timeout: Duration, clock: any Clock<Duration>, onTimeout: @escaping @Sendable () -> Void,
  _ fetch: @escaping @Sendable () async throws -> Value
) async throws -> Value {
  let (answers, answer) = AsyncThrowingStream<Value, Error>.makeStream()
  let work = Task {
    do {
      answer.yield(try await fetch())
      answer.finish()
    } catch {
      answer.finish(throwing: error)
    }
  }
  let limit = Task {
    try await clock.sleep(for: timeout)
    onTimeout()
    answer.finish(throwing: BackendError(.offline, "Bossanova Cloud is unreachable"))
  }
  defer {
    work.cancel()
    limit.cancel()
  }
  for try await value in answers { return value }
  throw CancellationError()
}

/// `read`, given up on over the network once it has taken `hold` and `polledReadTimeout` with no answer.
private func limitedRead<Value: Sendable>(
  from backend: any BossBackend, holdingFor hold: Duration = .zero, clock: any Clock<Duration>,
  _ read: @escaping @Sendable () async throws -> Value
) async throws -> Value {
  guard backend.crossesNetwork else { return try await read() }
  // A connection that answers nothing is not asked again.
  return try await withDeadline(hold + polledReadTimeout, clock: clock, onTimeout: { backend.renewConnections() }, read)
}

/// A read-only shared value loaded and kept live through the current backend.
///
/// `subscribe` follows the router: when the backend changes it drops the old source, clears the
/// value, since the old backend's data is not the new one's, and starts the new source. On the
/// resume signal it drops the source and any backoff and starts again, keeping the value. When a
/// source fails, or a stream closes cleanly, it waits 250ms × 2ⁿ (capped at 8s, as the web's chat
/// stream does) and starts again; a failure is reported too. n goes back to zero when a value
/// shows progress.
public struct RemoteKey<Value: Sendable & Equatable>: SharedReaderKey {
  /// Told of each answer to a read and when the read was asked for.
  typealias Answered = @Sendable (Value, ContinuousClock.Instant) async -> Void
  /// A source that calls `answered` each time a read is answered, changed or not. `generation` is the
  /// backend's.
  typealias Source = @Sendable (any BossBackend, _ generation: Int, _ answered: @escaping Answered) -> AsyncThrowingStream<Value, Error>

  public let id: ResourceID
  private(set) var source: Source
  /// What a reader opens on when this run has read nothing yet, and where each new value is kept.
  private var saved: (@Sendable () -> Value?)?
  private var save: (@Sendable (Value) -> Void)?
  /// Whether `source` calls `answered` itself; a stream's values are its answers.
  private var reportsAnswers = false
  /// Whether a value shows the source is working, which starts the backoff over.
  private let isProgress: @Sendable (Value) -> Bool
  /// A one-shot read for `load`. Streamed resources have none: their subscription delivers the
  /// first value, so a reader never opens a second stream just to load.
  let once: (@Sendable (any BossBackend) async throws -> Value)?
  /// What the value becomes when the backend changes; nil keeps the reader's default.
  let cleared: Value?
  let router: BackendRouter
  let clock: any Clock<Duration>

  /// `isProgress` says which values start the backoff over: all of them, unless a source can answer
  /// while what it reads is unavailable.
  public init(
    _ id: ResourceID, once: (@Sendable (any BossBackend) async throws -> Value)? = nil, cleared: Value? = nil,
    isProgress: @escaping @Sendable (Value) -> Bool = { _ in true },
    source: @escaping @Sendable (any BossBackend) -> AsyncThrowingStream<Value, Error>
  ) {
    self.init(id, once: once, cleared: cleared, isProgress: isProgress, answering: { b, _, _ in source(b) })
  }

  private init(
    _ id: ResourceID, once: (@Sendable (any BossBackend) async throws -> Value)?, cleared: Value?,
    isProgress: @escaping @Sendable (Value) -> Bool = { _ in true },
    answering source: @escaping Source
  ) {
    @Dependency(\.backend) var router
    @Dependency(\.readClock) var clock
    self.id = id
    self.once = once
    self.cleared = cleared
    self.isProgress = isProgress
    self.source = source
    self.router = router
    self.clock = clock
  }

  /// A resource read by polling `fetch` every `interval`. A read over the network is given up on
  /// after `polledReadTimeout`.
  public static func polled(
    _ id: ResourceID, every interval: Duration, cleared: Value? = nil,
    _ fetch: @escaping @Sendable (any BossBackend) async throws -> Value
  ) -> Self {
    @Dependency(\.readClock) var clock
    let limited: @Sendable (any BossBackend) async throws -> Value = { b in
      try await limitedRead(from: b, clock: clock) { try await fetch(b) }
    }
    let source: Source = { b, _, answered in
      Poll.every(interval, clock: clock) {
        let askedAt = ContinuousClock.now
        let value = try await limited(b)
        await answered(value, askedAt)
        return value
      }
    }
    var key = Self(id, once: limited, cleared: cleared, answering: source)
    // Unchanged answers are not yielded, so the poll says when one arrives.
    key.reportsAnswers = true
    return key
  }

  /// The same resource, followed through `changes` where the backend has them, and polled as before
  /// where it has none or they stop.
  func live(
    every interval: Duration, _ changes: @escaping @Sendable (any BossBackend) -> AsyncThrowingStream<Value, Error>?
  ) -> Self {
    guard let once else { return self }
    var key = self
    key.source = { [source, router, clock, id] b, generation, answered in
      guard changes(b) != nil else { return source(b, generation, answered) }
      return LiveRead(
        open: { changes(b) ?? AsyncThrowingStream { $0.finish() } }, interval: interval, clock: clock,
        fetch: { try await once(b) }, answered: answered, setLive: { router.setLive(id, $0, generation: generation) },
        onSilence: { b.renewConnections() }
      ).values()
    }
    return key
  }

  /// The same resource, taken out of `other` for as long as that is live and has it.
  func from<Other>(
    _ other: ResourceID, as: Other.Type, every interval: Duration, _ find: @escaping @Sendable (Other) -> Value
  ) -> Self where Value: ExpressibleByNilLiteral {
    guard let once else { return self }
    var key = self
    key.source = { [router, clock] b, _, answered in
      let (ticks, tick) = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
      // Kept beside the ticks, as one from `other` may take the place of the timer's.
      let timer = PollTimer()
      let watching = Task { for await _ in router.health(of: other) { tick.yield() } }
      let timing = Task {
        while !Task.isCancelled {
          timer.isDue.withLock { $0 = true }
          tick.yield()
          try await clock.sleep(for: interval)
        }
      }
      return AsyncThrowingStream { continuation in
        let task = Task {
          var last: Value = nil
          do {
            for await _ in ticks {
              let isDue = timer.takeDue()
              let askedAt = ContinuousClock.now
              var value: Value = router.liveValue(of: other, as: Other.self).map(find) ?? nil
              if value == nil {
                guard isDue else { continue }
                value = try await once(b)
              }
              await answered(value, askedAt)
              if value != last { continuation.yield(value) }
              last = value
            }
            continuation.finish()
          } catch is CancellationError {
            continuation.finish()
          } catch {
            continuation.finish(throwing: error)
          }
        }
        continuation.onTermination = { _ in
          for running in [watching, task] { running.cancel() }
          timing.cancel()
        }
      }
    }
    return key
  }

  /// A resource whose reads each name the answer before, so they are held until there is something
  /// newer. Where answers have no names, it is polled every `interval`.
  static func followed<Page: Sendable>(
    _ id: ResourceID, orEvery interval: Duration, hold: Duration, value: @escaping @Sendable (Page) -> Value,
    revision: @escaping @Sendable (Page) -> String,
    _ read: @escaping @Sendable (any BossBackend, _ last: Page?) async throws -> Page
  ) -> Self {
    @Dependency(\.readClock) var clock
    let once: @Sendable (any BossBackend) async throws -> Value = { b in
      value(try await limitedRead(from: b, clock: clock) { try await read(b, nil) })
    }
    let source: Source = { b, _, answered in
      let last = Mutex<Page?>(nil)
      let gap = Mutex(interval)
      return Poll.every({ gap.withLock { $0 } }, clock: clock) {
        let held = last.withLock { $0 }.flatMap { revision($0).isEmpty ? nil : $0 }
        let askedAt = ContinuousClock.now
        let page = try await limitedRead(from: b, holdingFor: held == nil ? .zero : hold, clock: clock) { try await read(b, held) }
        // An answer that says nothing and comes at once is from a computer that holds no more reads.
        let isRefused = held.map { revision($0) == revision(page) && askedAt.duration(to: .now) < .seconds(2) } ?? false
        last.withLock { $0 = page }
        gap.withLock { $0 = isRefused || revision(page).isEmpty ? interval : .milliseconds(250) }
        await answered(value(page), askedAt)
        return value(page)
      }
    }
    var key = Self(id, once: once, cleared: nil, answering: source)
    key.reportsAnswers = true
    return key
  }

  /// The same resource, kept between launches.
  func kept(read: @escaping @Sendable () -> Value?, save: @escaping @Sendable (Value) -> Void) -> Self {
    var key = self
    (key.saved, key.save) = (read, save)
    return key
  }

  /// Opening a reader shows the resource's last value, if this backend served one, and leaves
  /// the fresh read to the subscription that always follows; only an explicit `load()` reads.
  public func load(context: LoadContext<Value>, continuation: LoadContinuation<Value>) {
    guard let once, case .userInitiated = context else {
      if let last = router.latest(id, as: Value.self) {
        continuation.resume(returning: last.value)
      } else if let last = saved?() {
        continuation.resume(returning: last)
      } else {
        continuation.resumeReturningInitialValue()
      }
      return
    }
    let backend = router.current
    Task {
      do {
        continuation.resume(returning: try await once(backend))
      } catch {
        continuation.resume(throwing: error)
      }
    }
  }

  public func subscribe(context: LoadContext<Value>, subscriber: SharedSubscriber<Value>) -> SharedSubscription {
    let router = self.router
    let id = self.id
    let source = self.source
    let reportsAnswers = self.reportsAnswers
    let isProgress = self.isProgress
    let clock = self.clock
    let cleared = self.cleared ?? context.initialValue
    let save = self.save
    // The opening load did not read, so the reader is loading until this subscription answers.
    if once != nil, router.latest(id, as: Value.self) == nil { subscriber.yieldLoading() }
    let task = Task {
      let turns = ReadTurns()
      var inner: Task<Void, Never>?
      var shown: Int?
      for await (backend, generation) in router.backends(readFor: id) {
        inner?.cancel()
        let turn = await turns.next()
        // Another backend's data must not stand in for this one's, even when it cannot answer.
        // The same generation again is a restart, which leaves the value on screen.
        if let shown, shown != generation, let cleared { subscriber.yield(cleared) }
        shown = generation
        inner = Task {
          var failures = 0
          let answered: Answered = { value, askedAt in
            await turns.deliver(turn) { router.answered(id, value, askedAt: askedAt, generation: generation) }
          }
          let wait: @Sendable (Int) -> Duration = { .milliseconds(min(8000, 250 * (1 << min($0, 5)))) }
          while !Task.isCancelled {
            do {
              for try await v in source(backend, generation, answered) {
                if isProgress(v) { failures = 0 }
                if !reportsAnswers { await answered(v, .now) }
                await turns.deliver(turn) { subscriber.yield(v) }
                if let save, router.generation == generation { save(v) }
              }
              // A stream the server closed cleanly reconnects too, and backs off like a failed one: an
              // offline machine's stream closes as soon as it has said so.
              try await clock.sleep(for: wait(failures))
              failures += 1
            } catch is CancellationError {
              return
            } catch {
              await turns.deliver(turn) {
                router.failed(id, error, generation: generation)
                subscriber.yield(throwing: error)
              }
              let delay = wait(failures)
              failures += 1
              try? await clock.sleep(for: delay)
            }
          }
        }
      }
      inner?.cancel()
    }
    return SharedSubscription { task.cancel() }
  }
}

// MARK: - The app's resources, at the web's cadences.

extension SharedReaderKey where Self == RemoteKey<SessionList>.Default {
  /// Every session the caller can see, as it changes, or polled every 5 seconds from a backend that
  /// cannot say. Until the first answer it holds the snapshot the app saved last time, so a cold
  /// launch draws a populated window.
  public static var sessions: Self {
    // A backend change clears to an empty list: the launch snapshot may be the other backend's.
    Self[
      .polled(.sessions, every: .seconds(5), cleared: SessionList(isAwaitingAnswer: true)) { try await $0.sessions() }
        .live(every: .seconds(5)) { $0.sessionChanges() },
      default: SessionList.launchValue]
  }
}

extension SharedReaderKey where Self == RemoteKey<Session?>.Default {
  /// One session, taken from the live list while that holds it, else polled every 3 seconds.
  public static func session(_ id: String) -> Self {
    let key = RemoteKey<Session?>.polled(ResourceID("session", id), every: .seconds(3)) { try await $0.session(id: id) }
    return Self[key.from(.sessions, as: SessionList.self, every: .seconds(3)) { $0.sessions.first { $0.id == id } }, default: nil]
  }
}

extension SharedReaderKey where Self == RemoteKey<ChatList>.Default {
  /// A session's chats, streamed.
  public static func chats(_ sessionID: String) -> Self {
    // Only a change the stream sends counts as progress, as on the web (`useChatList`): an offline
    // machine's stream answers with its snapshot and marker every time it is opened.
    Self[
      RemoteKey(.chats(sessionID), isProgress: \.hasStreamedChange) { b in b.chats(sessionID: sessionID) },
      default: ChatList()]
  }
}

extension ResourceID {
  static let sessions = ResourceID("sessions")

  public static func chats(_ sessionID: String) -> ResourceID { ResourceID("chats", sessionID) }

  public static func transcript(_ sessionID: String, _ chatID: String) -> ResourceID {
    ResourceID("transcript", sessionID, chatID)
  }
}

extension SharedReaderKey where Self == RemoteKey<Transcript>.Default {
  /// A chat's transcript as it grows, or polled every 4 seconds from a computer that cannot say what
  /// is new. Until a read answers it is awaiting one.
  public static func transcript(_ sessionID: String, _ chatID: String) -> Self {
    @Dependency(\.transcriptStore) var store
    let key = RemoteKey<Transcript>.followed(
      .transcript(sessionID, chatID), orEvery: .seconds(4), hold: TranscriptPage.hold, value: \.transcript,
      revision: \.revision
    ) { try await $0.transcript(sessionID: sessionID, chatID: chatID, after: $1) }
    return Self[
      store.map { s in key.kept(read: { s.read(chatID) }, save: { s.save($0, chatID: chatID) }) } ?? key, default: .awaitingAnswer]
  }
}

extension SharedReaderKey where Self == RemoteKey<[Machine]>.Default {
  /// Machines and whether each is online, polled every 10 seconds, in name order: every menu and
  /// list of them reads alphabetically.
  public static var machines: Self {
    Self[.polled(ResourceID("machines"), every: .seconds(10)) { try await $0.machines().sortedByName(\.hostname) }, default: []]
  }
}

extension SharedReaderKey where Self == RemoteKey<MergeOrderReading?>.Default {
  /// One repository's merge order and its last run, polled every 5 seconds; nil until first read.
  public static func mergeOrder(_ place: MergePlace) -> Self {
    Self[.polled(ResourceID("mergeOrder", place.machineID, place.repoID), every: .seconds(5)) { try await $0.mergeOrder(place) }, default: nil]
  }
}

extension SharedReaderKey where Self == RemoteKey<OfflineMachines>.Default {
  /// The registered machines that are offline, told again each time the machines poll answers or
  /// fails. It holds that poll rather than making one of its own.
  public static var offlineMachines: Self {
    @Dependency(\.backend) var current
    let router = current
    return Self[
      RemoteKey(ResourceID("offlineMachines")) { backend in
        AsyncThrowingStream { continuation in
          let task = Task {
            @SharedReader(.machines) var machines
            var last: OfflineMachines?
            for await health in router.health(of: ResourceID("machines")) {
              let told = await backend.machinePresence(isListFailing: health.failure != nil)
              if told != last { continuation.yield(told) }
              last = told
            }
            _ = machines
            continuation.finish()
          }
          continuation.onTermination = { _ in task.cancel() }
        }
      }, default: OfflineMachines()]
  }
}

extension SharedReaderKey where Self == RemoteKey<[Repository]>.Default {
  /// Repositories in name order, as every menu and list of them reads.
  public static var repositories: Self {
    Self[.polled(ResourceID("repositories"), every: .seconds(60)) { try await $0.repositories().sortedByName(\.displayName) }, default: []]
  }
}

extension SharedReaderKey where Self == RemoteKey<[PlanLeftOffer.Source]>.Default {
  /// The accounts with something left of a weekly limit. An offer stands for hours, so this need
  /// not hurry.
  public static var planLeft: Self {
    Self[
      .polled(ResourceID("plan-left"), every: .seconds(300)) { backend in
        var all: [PlanLeftOffer.Source] = []
        for machine in try await backend.machines() where machine.isOnline {
          let accounts = (try? await backend.agentAccounts(machineID: machine.id)) ?? []
          all += accounts.filter { $0.planLeft != nil }.map { PlanLeftOffer.Source(machineID: machine.id, account: $0) }
        }
        return all
      }, default: []]
  }
}

extension SharedReaderKey where Self == RemoteKey<[Organization]>.Default {
  /// Organizations in name order, as every menu and list of them reads.
  public static var organizations: Self {
    Self[.polled(ResourceID("organizations"), every: .seconds(60)) { try await $0.organizations().sortedByName(\.name) }, default: []]
  }
}

extension SessionList {
  /// The value `.sessions` starts from: the app's saved snapshot, if it chose to use one.
  nonisolated(unsafe) public static var launchValue = SessionList()
}

extension SharedReaderKey where Self == RemoteKey<[String]>.Default {
  /// Favorite targets, in sidebar order.
  public static var favorites: Self {
    Self[.polled(ResourceID("favorites"), every: .seconds(15)) { try await $0.favorites() }, default: []]
  }
}

extension SharedReaderKey where Self == RemoteKey<SavedViews>.Default {
  /// The operator's saved views, in their order.
  public static var savedViews: Self {
    Self[.polled(ResourceID("savedViews"), every: .seconds(30)) { try await $0.savedViews() }, default: []]
  }
}

extension SharedReaderKey where Self == RemoteKey<[ScheduledJob]>.Default {
  /// Scheduled jobs on every machine the backend reaches, polled every 30 seconds.
  public static var scheduledJobs: Self {
    Self[.polled(ResourceID("scheduledJobs"), every: .seconds(30)) { try await $0.scheduledJobs() }, default: []]
  }
}

/// Whether a poll has fallen due and not been taken.
private final class PollTimer: Sendable {
  let isDue = Mutex(false)

  func takeDue() -> Bool {
    isDue.withLock { due in
      defer { due = false }
      return due
    }
  }
}
