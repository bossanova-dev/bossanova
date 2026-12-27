import Foundation

/// This Mac's bossd as the app's supervisor sees it: answering, being started, or down and why.
public enum DaemonPhase: Equatable, Sendable {
  case running
  case starting
  case stopped(String)

  /// The words on Settings' status dot for this Mac's bossd.
  public var status: String {
    switch self {
    case .running: "Running"
    case .starting: "Starting…"
    case .stopped: "Not running"
    }
  }

  /// Why bossd is down; nil while it runs or starts.
  public var whyStopped: String? {
    if case .stopped(let why) = self { return why }
    return nil
  }
}

/// The connection told as one state, as the web's ConnectionNotice tells its `Indicator`
/// (shared/lib/connectionIndicator.ts): connected; reconnecting while a failed read retries behind
/// rows still on screen; or given up, with why. Like the web's Sessions page, which folds two
/// pollers, it folds two sources: the sessions read and the supervisor that keeps bossd running,
/// which adds the one state the web never sees, bossd starting.
public enum ConnectionState: Equatable, Sendable {
  case connected
  case starting
  case reconnecting
  case failed(String)

  /// The dot's tone, as the web's StatusDot names them.
  public enum Tone: Equatable, Sendable { case on, warn, bad }

  /// The supervisor's state comes first: bossd starting or down explains any failed read, in
  /// words the read's own error cannot. Then the read: a failure with rows on screen is retried
  /// behind them, and one with nothing on screen has given up. `daemon` is nil where the app does
  /// not supervise bossd.
  public init(daemon: DaemonPhase?, readError: String?, hasRows: Bool) {
    switch daemon {
    case .starting: self = .starting
    case .stopped(let why): self = .failed(why)
    case .running, nil:
      if let readError { self = hasRows ? .reconnecting : .failed(readError) } else { self = .connected }
    }
  }

  public var tone: Tone {
    switch self {
    case .connected: .on
    case .starting, .reconnecting: .warn
    case .failed: .bad
    }
  }

  /// The web's age of the rows behind a reconnect (ConnectionNotice.tsx `staleness`), which
  /// follows "Reconnecting…"; empty when no read was ever answered.
  public static func staleness(since lastAnswer: Date?, at now: Date) -> String {
    guard let lastAnswer else { return "" }
    let seconds = max(0, now.timeIntervalSince(lastAnswer))
    if seconds < 60 { return " Showing data from just now." }
    if seconds < 3600 { return " Showing data from \(Int(seconds / 60))m ago." }
    return " Showing data from \(Int(seconds / 3600))h ago."
  }

  /// The words beside the dot; `host` names what a healthy connection reaches.
  public func text(host: String) -> String {
    switch self {
    case .connected: "Connected to \(host)"
    case .starting: "Starting Bossanova…"
    case .reconnecting: "Reconnecting…"
    case .failed(let why): why
    }
  }
}
