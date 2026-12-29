import BossCore
import Foundation
import Synchronization

/// Follows a stream that says each change as it happens, and polls whenever it is not delivering.
/// Only the polls report a failure, so a network that holds streams back goes unnoticed.
struct LiveRead<Value: Sendable & Equatable>: Sendable {
  /// A stream that has not answered by now is one something on the way is holding back.
  static var firstAnswer: Duration { .seconds(15) }
  /// The server speaks every 30 seconds at least, so a longer silence is a dead connection.
  static var silence: Duration { .seconds(75) }
  /// How long the stream has to answer before the first poll goes out beside it.
  static var headStart: Duration { .seconds(2) }

  /// Every value a stream yields is an answer, changed or not. One that throws `.unsupported` is
  /// not opened again.
  let open: @Sendable () -> AsyncThrowingStream<Value, Error>
  let interval: Duration
  let clock: any Clock<Duration>
  let fetch: @Sendable () async throws -> Value
  let answered: RemoteKey<Value>.Answered
  /// Told when the stream starts and stops delivering.
  let setLive: @Sendable (Bool) -> Void
  /// Told when a stream that was delivering went dead.
  let onSilence: @Sendable () -> Void

  private final class Told: Sendable {
    struct State {
      var last: Value?
      var isLive = false
      var polling: Task<Void, Never>?
      var isOver = false
    }
    let state = Mutex(State())
  }

  func values() -> AsyncThrowingStream<Value, Error> {
    AsyncThrowingStream { continuation in
      let told = Told()
      let following = Task { await follow(told, continuation) }
      let waiting = Task {
        try await clock.sleep(for: Self.headStart)
        startPolling(told, continuation)
      }
      continuation.onTermination = { _ in
        following.cancel()
        waiting.cancel()
        told.state.withLock {
          $0.isOver = true
          $0.polling?.cancel()
        }
        setLive(false)
      }
    }
  }

  private func deliver(
    _ value: Value, askedAt: ContinuousClock.Instant, fromStream: Bool, _ told: Told,
    _ continuation: AsyncThrowingStream<Value, Error>.Continuation
  ) async {
    // A poll that was out when the stream began to deliver is older than what it said.
    let isNews = told.state.withLock { s -> Bool? in
      guard fromStream || !s.isLive else { return nil }
      defer { s.last = value }
      return s.last != value
    }
    guard let isNews else { return }
    await answered(value, askedAt)
    if isNews { continuation.yield(value) }
  }

  private func follow(_ told: Told, _ continuation: AsyncThrowingStream<Value, Error>.Continuation) async {
    var failures = 0
    while !Task.isCancelled {
      let isUnsupported = await read(told, continuation) { failures = 0 }
      if told.state.withLock({ s in
        defer { s.isLive = false }
        return s.isLive
      }) {
        setLive(false)
      }
      startPolling(told, continuation)
      if isUnsupported { return }
      guard (try? await clock.sleep(for: .milliseconds(min(8000, 250 * (1 << min(failures, 5)))))) != nil else { return }
      failures += 1
    }
  }

  /// Reads one stream to its end; true when there is no such stream.
  private func read(
    _ told: Told, _ continuation: AsyncThrowingStream<Value, Error>.Continuation, onAnswer: () -> Void
  ) async -> Bool {
    let (values, pass) = AsyncStream<Value>.makeStream()
    let reading = Task<Bool, Never> {
      defer { pass.finish() }
      do {
        for try await value in open() { pass.yield(value) }
        return false
      } catch {
        return (error as? BackendError)?.kind == .unsupported
      }
    }
    // Ending the reader ends its stream, and with it the loop below.
    var silence = Task {
      try await clock.sleep(for: Self.firstAnswer)
      reading.cancel()
    }
    defer { silence.cancel() }
    return await withTaskCancellationHandler {
      for await value in values {
        silence.cancel()
        silence = Task {
          try await clock.sleep(for: Self.silence)
          onSilence()
          reading.cancel()
        }
        onAnswer()
        let isFirst = told.state.withLock { s in
          defer { s.isLive = true }
          return !s.isLive
        }
        await deliver(value, askedAt: .now, fromStream: true, told, continuation)
        if isFirst { setLive(true) }
      }
      return await reading.value
    } onCancel: {
      reading.cancel()
    }
  }

  private func startPolling(_ told: Told, _ continuation: AsyncThrowingStream<Value, Error>.Continuation) {
    told.state.withLock { s in
      guard s.polling == nil, !s.isOver else { return }
      s.polling = Task {
        do {
          while !Task.isCancelled {
            if !told.state.withLock({ $0.isLive }) {
              let askedAt = ContinuousClock.now
              await deliver(try await fetch(), askedAt: askedAt, fromStream: false, told, continuation)
            }
            try await clock.sleep(for: interval)
          }
        } catch is CancellationError {
          continuation.finish()
        } catch {
          // One the stream has since made up for is no failure.
          if told.state.withLock({ $0.isLive }) {
            told.state.withLock { $0.polling = nil }
          } else {
            continuation.finish(throwing: error)
          }
        }
      }
    }
  }
}

/// Whether names this device can't open yet are on their way or have no key here. A device that has
/// just joined an account waits for another of the person's to hand it each organization's key.
final class AwaitedNames: Sendable {
  /// How long a key may take. What is still encrypted after it says so.
  static let patience: Duration = .seconds(120)
  /// How often a list with such a name is read again.
  static let retry: Duration = .seconds(5)

  private let since = Mutex<ContinuousClock.Instant?>(nil)

  func isOnItsWay(_ isLocked: Bool) -> Bool {
    guard isLocked else { return false }
    return since.withLock { since in
      let start = since ?? .now
      since = start
      return ContinuousClock.now - start < Self.patience
    }
  }

  /// Every name could be read, so one that can't later is new.
  func allArrived() { since.withLock { $0 = nil } }
}

/// The session rows an app holds. They outlive one stream: a reconnect names them, and the server
/// answers with only what changed meanwhile.
final class HeldSessions: Sendable {
  struct Row: Sendable {
    var session: Session
    var daemonID: String
    var revision: String
    /// Its words could not be opened, for want of a key that may arrive.
    var isLocked: Bool
  }

  private struct State {
    var rows: [String: Row] = [:]
    var order: [String] = []
    var failedOrganizations: [String] = []
  }

  private let state = Mutex(State())

  /// The rows to name. A locked one is left out, so it is sent, and opened, again.
  var known: [(id: String, revision: String)] {
    state.withLock { s in s.rows.filter { !$0.value.isLocked }.map { ($0.key, $0.value.revision) } }
  }

  var isAnyLocked: Bool { state.withLock { $0.rows.values.contains(where: \.isLocked) } }
  var isAnyNameLoading: Bool { state.withLock { $0.rows.values.contains(where: \.session.isNameLoading) } }

  /// The list once a change is applied; `order` is nil when the same sessions are in the same order.
  func apply(_ rows: [Row], order: [String]?, failedOrganizations: [String]?) -> (list: SessionList, daemonIDs: [String]) {
    state.withLock { s in
      for row in rows { s.rows[row.session.id] = row }
      if let order {
        s.order = order.filter { s.rows[$0] != nil }
        let listed = Set(s.order)
        s.rows = s.rows.filter { listed.contains($0.key) }
      }
      if let failedOrganizations { s.failedOrganizations = failedOrganizations }
      let held = s.order.compactMap { s.rows[$0] }
      return (SessionList(sessions: held.map(\.session), failedOrganizations: s.failedOrganizations), held.map(\.daemonID))
    }
  }
}
