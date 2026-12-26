import Foundation
import Synchronization

/// A clock that moves only when a test says so, and tells the test when something has started
/// waiting on it, so no test has to guess how long a task takes to reach its sleep.
final class ManualClock: Clock, Sendable {
  struct Instant: InstantProtocol {
    var offset: Duration
    func advanced(by duration: Duration) -> Instant { Instant(offset: offset + duration) }
    func duration(to other: Instant) -> Duration { other.offset - offset }
    static func < (a: Instant, b: Instant) -> Bool { a.offset < b.offset }
  }

  private struct Sleeper {
    var id: UUID
    var deadline: Instant
    var length: Duration
    var continuation: CheckedContinuation<Void, Error>
  }

  private struct State {
    var now = Instant(offset: .zero)
    var sleepers: [Sleeper] = []
    var cancelled: Set<UUID> = []
    var watchers: [UUID: (Duration, CheckedContinuation<Void, Never>)] = [:]
  }

  private let state = Mutex(State())

  var now: Instant { state.withLock { $0.now } }
  var minimumResolution: Duration { .zero }
  /// The lengths of the sleeps now pending.
  var pending: [Duration] { state.withLock { $0.sleepers.map(\.length) } }

  func sleep(until deadline: Instant, tolerance: Duration?) async throws {
    let id = UUID()
    try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
        state.withLock { s in
          if s.cancelled.remove(id) != nil { return c.resume(throwing: CancellationError()) }
          let length = s.now.duration(to: deadline)
          if length <= .zero { return c.resume() }
          s.sleepers.append(Sleeper(id: id, deadline: deadline, length: length, continuation: c))
          for (key, watcher) in s.watchers where watcher.0 == length {
            s.watchers[key] = nil
            watcher.1.resume()
          }
        }
      }
    } onCancel: {
      state.withLock { s in
        if let i = s.sleepers.firstIndex(where: { $0.id == id }) {
          s.sleepers.remove(at: i).continuation.resume(throwing: CancellationError())
        } else {
          s.cancelled.insert(id)
        }
      }
    }
  }

  /// Returns once a sleep of `length` is pending.
  func sleeping(_ length: Duration) async {
    let id = UUID()
    await withTaskCancellationHandler {
      await withCheckedContinuation { (c: CheckedContinuation<Void, Never>) in
        state.withLock { s in
          if Task.isCancelled || s.sleepers.contains(where: { $0.length == length }) { return c.resume() }
          s.watchers[id] = (length, c)
        }
      }
    } onCancel: {
      state.withLock { $0.watchers.removeValue(forKey: id)?.1.resume() }
    }
  }

  /// Moves time on, waking what is due in the order it falls due.
  func advance(by duration: Duration) {
    let due = state.withLock { s -> [Sleeper] in
      s.now = s.now.advanced(by: duration)
      let now = s.now
      let due = s.sleepers.filter { $0.deadline <= now }.sorted { $0.deadline < $1.deadline }
      s.sleepers.removeAll { $0.deadline <= now }
      return due
    }
    for sleeper in due { sleeper.continuation.resume() }
  }
}
