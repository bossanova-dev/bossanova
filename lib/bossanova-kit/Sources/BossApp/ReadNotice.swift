import BossClient
import BossCore
import Dependencies
import Foundation
import Observation

/// What to say while reads fail behind rows already on screen: nothing for a blip, then that the
/// app is reconnecting, then the way to read again at once.
@MainActor
@Observable
public final class ReadNotice {
  public enum Stage: Sendable, Equatable { case hidden, reconnecting, retry }

  public static let appearsAfter: Duration = .seconds(2)
  public static let offersRetryAfter: Duration = .seconds(10)

  public private(set) var stage = Stage.hidden
  private var failure: BackendError?
  /// The age of the rows when the failure began, fixed for the episode as the web fixes it.
  private var staleness = ""
  @ObservationIgnored private(set) var timer: Task<Void, Never>?
  @ObservationIgnored private let clock: any Clock<Duration>

  public init() {
    @Dependency(\.readClock) var clock
    self.clock = clock
  }

  public func update(_ health: ReadHealth) {
    // Every answered poll reports in; with nothing to take down, nothing redraws.
    if health.failure == nil, failure == nil, timer == nil { return }
    failure = health.failure
    guard health.failure != nil else {
      timer?.cancel()
      timer = nil
      stage = .hidden
      return
    }
    guard timer == nil else { return }
    staleness = ConnectionState.staleness(since: health.lastAnswer, at: Date())
    let clock = clock
    timer = Task { [weak self] in
      do {
        try await clock.sleep(for: Self.appearsAfter)
        self?.stage = .reconnecting
        try await clock.sleep(for: Self.offersRetryAfter - Self.appearsAfter)
        self?.stage = .retry
      } catch {}
    }
  }

  /// The connection as the menu bar's line tells it, except that a refusal retrying cannot mend
  /// says why, as the web's give-up notice does.
  public func state(daemon: DaemonPhase?) -> ConnectionState {
    let state = ConnectionState(daemon: daemon, readError: failure?.message, hasRows: true)
    guard state == .reconnecting, let failure, failure.kind == .unauthenticated || failure.kind == .forbidden else {
      return state
    }
    return .failed(failure.message)
  }

  /// The words beside the dot for `state`.
  public func text(_ state: ConnectionState) -> String {
    state.text(host: "") + (state == .reconnecting ? staleness : "")
  }
}
