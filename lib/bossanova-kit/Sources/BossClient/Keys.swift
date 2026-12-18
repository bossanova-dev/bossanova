import BossCore
import Dependencies
import Foundation
import Observation
import Sharing
import Synchronization

/// Holds the backend every key reads through and announces changes, so signing in or out swaps
/// the data source under live views without them knowing.
public final class BackendRouter: Observable, Sendable {
  private struct State {
    var backend: any BossBackend
    var generation = 0
    var listeners: [UUID: AsyncStream<(any BossBackend, Int)>.Continuation] = [:]
    var recent = Recent()
  }

  /// The last value each resource showed, so a view opened again draws at once while it reads
  /// afresh. Bounded, and emptied whenever the backend changes.
  private struct Recent {
    static let capacity = 32
    var values: [ResourceID: any Sendable] = [:]
    var order: [ResourceID] = []

    mutating func set(_ id: ResourceID, _ value: any Sendable) {
      if values.updateValue(value, forKey: id) != nil { order.removeAll { $0 == id } }
      order.append(id)
      if order.count > Self.capacity { values[order.removeFirst()] = nil }
    }
  }

  private let observationRegistrar = ObservationRegistrar()
  private let state: Mutex<State>

  public init(_ backend: any BossBackend) {
    state = Mutex(State(backend: backend))
  }

  public var current: any BossBackend {
    observationRegistrar.access(self, keyPath: \.current)
    return state.withLock { $0.backend }
  }

  public func set(_ backend: any BossBackend) {
    let listeners = observationRegistrar.withMutation(of: self, keyPath: \.current) {
      state.withLock { s in
        s.backend = backend
        s.generation += 1
        s.recent = Recent()
        return (Array(s.listeners.values), s.generation)
      }
    }
    for l in listeners.0 { l.yield((backend, listeners.1)) }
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

  /// Each backend with the generation it serves, so a late answer from a replaced backend is
  /// never remembered as the new one's.
  func backends() -> AsyncStream<(any BossBackend, Int)> {
    let (stream, continuation) = AsyncStream<(any BossBackend, Int)>.makeStream(bufferingPolicy: .bufferingNewest(1))
    let id = UUID()
    let first = state.withLock { s in
      s.listeners[id] = continuation
      return (s.backend, s.generation)
    }
    continuation.yield(first)
    continuation.onTermination = { [weak self] _ in
      self?.state.withLock { _ = $0.listeners.removeValue(forKey: id) }
    }
    return stream
  }

  func recent<Value>(_ id: ResourceID, as: Value.Type) -> Value? {
    state.withLock { $0.recent.values[id] as? Value }
  }

  func remember(_ id: ResourceID, _ value: some Sendable, generation: Int) {
    state.withLock { s in
      if s.generation == generation { s.recent.set(id, value) }
    }
  }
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
    _ interval: Duration, _ fetch: @escaping @Sendable () async throws -> Value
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
            try await Task.sleep(for: interval)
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

/// A read-only shared value loaded and kept live through the current backend.
///
/// `subscribe` follows the router: when the backend changes it drops the old source, clears the
/// value, since the old backend's data is not the new one's, and starts the new source. When a
/// source fails it reports the error, waits 250ms × 2ⁿ (capped at 8s, as the web's chat stream
/// does), and starts again.
public struct RemoteKey<Value: Sendable & Equatable>: SharedReaderKey {
  public let id: ResourceID
  let source: @Sendable (any BossBackend) -> AsyncThrowingStream<Value, Error>
  /// A one-shot read for `load`. Streamed resources have none: their subscription delivers the
  /// first value, so a reader never opens a second stream just to load.
  let once: (@Sendable (any BossBackend) async throws -> Value)?
  /// What the value becomes when the backend changes; nil keeps the reader's default.
  let cleared: Value?
  let router: BackendRouter

  public init(
    _ id: ResourceID, once: (@Sendable (any BossBackend) async throws -> Value)? = nil, cleared: Value? = nil,
    source: @escaping @Sendable (any BossBackend) -> AsyncThrowingStream<Value, Error>
  ) {
    @Dependency(\.backend) var router
    self.id = id
    self.once = once
    self.cleared = cleared
    self.source = source
    self.router = router
  }

  /// A resource read by polling `fetch` every `interval`.
  public static func polled(
    _ id: ResourceID, every interval: Duration, cleared: Value? = nil,
    _ fetch: @escaping @Sendable (any BossBackend) async throws -> Value
  ) -> Self {
    Self(id, once: fetch, cleared: cleared) { b in Poll.every(interval) { try await fetch(b) } }
  }

  /// Opening a reader shows the resource's last value, if this backend served one, and leaves
  /// the fresh read to the subscription that always follows; only an explicit `load()` reads.
  public func load(context: LoadContext<Value>, continuation: LoadContinuation<Value>) {
    guard let once, case .userInitiated = context else {
      if let last = router.recent(id, as: Value.self) {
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
    let cleared = self.cleared ?? context.initialValue
    // The opening load did not read, so the reader is loading until this subscription answers.
    if once != nil, router.recent(id, as: Value.self) == nil { subscriber.yieldLoading() }
    let task = Task {
      var inner: Task<Void, Never>?
      var isFirst = true
      for await (backend, generation) in router.backends() {
        inner?.cancel()
        // Another backend's data must not stand in for this one's, even when it cannot answer.
        if !isFirst, let cleared { subscriber.yield(cleared) }
        isFirst = false
        inner = Task {
          var failures = 0
          while !Task.isCancelled {
            do {
              for try await v in source(backend) {
                failures = 0
                router.remember(id, v, generation: generation)
                subscriber.yield(v)
              }
              // A stream the server closed cleanly reconnects too, after a short pause.
              try await Task.sleep(for: .milliseconds(250))
            } catch is CancellationError {
              return
            } catch {
              subscriber.yield(throwing: error)
              let delay = min(8000, 250 * (1 << min(failures, 5)))
              failures += 1
              try? await Task.sleep(for: .milliseconds(delay))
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
  /// Every session the caller can see, polled every 5 seconds. Until the first answer it holds
  /// the snapshot the app saved last time, so a cold launch draws a populated window.
  public static var sessions: Self {
    // A backend change clears to an empty list: the launch snapshot may be the other backend's.
    Self[
      .polled(ResourceID("sessions"), every: .seconds(5), cleared: SessionList(isAwaitingAnswer: true)) { try await $0.sessions() },
      default: SessionList.launchValue]
  }
}

extension SharedReaderKey where Self == RemoteKey<Session?>.Default {
  /// One session, polled every 3 seconds.
  public static func session(_ id: String) -> Self {
    Self[.polled(ResourceID("session", id), every: .seconds(3)) { try await $0.session(id: id) }, default: nil]
  }
}

extension SharedReaderKey where Self == RemoteKey<ChatList>.Default {
  /// A session's chats, streamed.
  public static func chats(_ sessionID: String) -> Self {
    Self[RemoteKey(ResourceID("chats", sessionID)) { b in b.chats(sessionID: sessionID) }, default: ChatList()]
  }
}

extension SharedReaderKey where Self == RemoteKey<Transcript>.Default {
  /// A chat's transcript, polled every 4 seconds. Until a read answers it is awaiting one.
  public static func transcript(_ sessionID: String, _ chatID: String) -> Self {
    Self[
      .polled(ResourceID("transcript", sessionID, chatID), every: .seconds(4)) {
        try await $0.transcript(sessionID: sessionID, chatID: chatID)
      }, default: .awaitingAnswer]
  }
}

extension SharedReaderKey where Self == RemoteKey<[Machine]>.Default {
  /// Machines and whether each is online, polled every 10 seconds, in name order: every menu and
  /// list of them reads alphabetically.
  public static var machines: Self {
    Self[.polled(ResourceID("machines"), every: .seconds(10)) { try await $0.machines().sortedByName(\.hostname) }, default: []]
  }
}

extension SharedReaderKey where Self == RemoteKey<[Repository]>.Default {
  /// Repositories in name order, as every menu and list of them reads.
  public static var repositories: Self {
    Self[.polled(ResourceID("repositories"), every: .seconds(60)) { try await $0.repositories().sortedByName(\.displayName) }, default: []]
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

extension SharedReaderKey where Self == RemoteKey<[SavedView]>.Default {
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
