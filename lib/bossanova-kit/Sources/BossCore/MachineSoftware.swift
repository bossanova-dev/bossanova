/// The Bossanova software a computer runs, and where it stands with updating it.
public struct MachineSoftware: Sendable, Equatable {
  public enum State: Sendable, Equatable {
    /// It could not learn what the newest release is.
    case unknown
    case current
    case updateAvailable
    case updating
    case restarting
    case failed(String)
    /// The Mac app on it updates it, or it was built from source.
    case managedElsewhere
  }

  /// Such as 1.237.0.
  public var version: String
  /// The newest release; empty until the computer has looked.
  public var latest: String
  public var state: State
  /// Background runs a restart would stop.
  public var interruptedRuns: Int

  public init(version: String, latest: String = "", state: State = .unknown, interruptedRuns: Int = 0) {
    self.version = version
    self.latest = latest
    self.state = state
    self.interruptedRuns = interruptedRuns
  }

  public var isBusy: Bool { state == .updating || state == .restarting }

  /// The version an update would bring; nil when there is none to bring.
  public var update: String? {
    switch state {
    case .updateAvailable: latest
    case .failed where !latest.isEmpty && latest != version: latest
    default: nil
    }
  }

  /// Where it stands, for the line under its version.
  public var detail: String {
    switch state {
    case .unknown: "Couldn’t check for a newer version"
    case .current: "Up to date"
    case .updateAvailable: "\(latest) is available"
    case .updating: "Updating…"
    case .restarting: "Restarting…"
    case .failed(let why): why
    case .managedElsewhere: "Updated on that computer, by its Mac app or by whoever built it"
    }
  }

  /// What a restart does to the work on a computer, in the words every app asks with.
  public var restartWarning: String {
    let runs = interruptedRuns == 1 ? "1 background run stops." : "\(interruptedRuns) background runs stop."
    return "It is offline for a few seconds. Open chats carry on." + (interruptedRuns > 0 ? " \(runs)" : "")
  }
}
