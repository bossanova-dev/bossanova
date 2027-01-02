import Dependencies
import Foundation
import Synchronization

/// Why what is on screen should be read again at once, narrowest first.
public enum ResumeCause: Sendable, Comparable {
  /// A usable network path replaced another. A read that never crosses the network is unaffected.
  case network
  /// The device woke, the app returned to the foreground, or the person pressed Try again.
  case device
}

/// The one signal that reads in flight may be on a connection that no longer exists, as the web's
/// resume.ts is for a tab. Whatever holds a connection open listens, drops it and reads again.
public final class ResumeSignal: Sendable {
  /// Causes this close together arrive as one, the widest of them: a wake and the path change
  /// that follows it restart everything once. The web's RESUME_DELAY_MS.
  public static let settle: Duration = .milliseconds(300)

  private struct State {
    var listeners: [UUID: AsyncStream<ResumeCause>.Continuation] = [:]
    var pending: ResumeCause?
  }

  private let state = Mutex(State())
  /// What watches the device for this signal, kept alive with it.
  private let sources = Mutex<[any Sendable]>([])
  private let clock: any Clock<Duration>

  public init(clock: any Clock<Duration> = ContinuousClock()) {
    self.clock = clock
  }

  func keep(_ source: any Sendable) {
    sources.withLock { $0.append(source) }
  }

  public func send(_ cause: ResumeCause) {
    let isFirst = state.withLock { s in
      let first = s.pending == nil
      s.pending = s.pending.map { max($0, cause) } ?? cause
      return first
    }
    guard isFirst else { return }
    let clock = clock
    Task {
      try? await clock.sleep(for: Self.settle)
      state.withLock { s in
        guard let cause = s.pending else { return }
        s.pending = nil
        for listener in s.listeners.values { listener.yield(cause) }
      }
    }
  }

  /// Every cause sent from now on, after settling.
  public func events() -> AsyncStream<ResumeCause> {
    let (stream, continuation) = AsyncStream<ResumeCause>.makeStream(bufferingPolicy: .bufferingNewest(8))
    let id = UUID()
    state.withLock { $0.listeners[id] = continuation }
    continuation.onLeaving { [weak self] in
      self?.state.withLock { _ = $0.listeners.removeValue(forKey: id) }
    }
    return stream
  }
}

extension AsyncStream.Continuation {
  /// Runs `forget` once the reader has left, for streams whose values are yielded under a lock that
  /// `forget` takes too. It must not run in `onTermination` itself: a task being cancelled stays locked
  /// while that runs, and a yield waits for the task it wakes, so each could wait for the other for good.
  func onLeaving(_ forget: @escaping @Sendable () -> Void) {
    onTermination = { _ in Task.detached { forget() } }
  }
}

extension DependencyValues {
  /// Says when to read again at once. Silent in tests and previews until something sends.
  public var resume: ResumeSignal {
    get { self[ResumeSignalKey.self] }
    set { self[ResumeSignalKey.self] = newValue }
  }

  /// The clock that reads wait, back off and give up by. The system's everywhere, tests included,
  /// unless one sets its own.
  public var readClock: any Clock<Duration> {
    get { self[ReadClockKey.self] }
    set { self[ReadClockKey.self] = newValue }
  }
}

private enum ResumeSignalKey: DependencyKey {
  static let liveValue = ResumeSignal.live()
  static var previewValue: ResumeSignal { ResumeSignal() }
  static var testValue: ResumeSignal { ResumeSignal() }
}

private enum ReadClockKey: DependencyKey {
  static let liveValue: any Clock<Duration> = ContinuousClock()
  static var testValue: any Clock<Duration> { ContinuousClock() }
}
