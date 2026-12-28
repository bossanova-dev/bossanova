/// How a session's services stand, in the web's words
/// (`services/web/src/features/sessions/components/ServeMenu.tsx`).
public enum ServeStatus: Sendable, Equatable {
  case stopped, starting, running, stopping, failed

  public var label: String {
    switch self {
    case .stopped: "Stopped"
    case .starting: "Starting…"
    case .running: "Running"
    case .stopping: "Stopping…"
    case .failed: "Failed"
    }
  }

  /// Whether the menu offers Stop rather than Start.
  public var isOn: Bool { self == .running || self == .starting || self == .stopping }

  /// Whether the links are still to come.
  public var awaitsLinks: Bool { self == .running || self == .starting }

  public var intent: DisplayIntent {
    switch self {
    case .stopped: .muted
    case .starting, .stopping: .warning
    case .running: .success
    case .failed: .danger
    }
  }
}
