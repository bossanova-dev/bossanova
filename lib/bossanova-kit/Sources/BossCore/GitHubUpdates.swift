/// How fast a repository's changes on GitHub show, as the web's repository page words it.
public struct GitHubUpdates: Sendable, Equatable {
  public enum Speed: Sendable, Equatable {
    /// The GitHub App reads it. `origin` is the App's own spelling of the repository, which turning
    /// it off has to name.
    case instant(origin: String)
    /// Its computer asks GitHub.
    case withinAMinute
    /// Its computer asks, because an admin of `account` has not confirmed the GitHub App yet.
    case paused(account: String)
  }

  public var speed: Speed
  /// The free plan, or no account at all: instant updates come with Cloud.
  public var needsCloud: Bool

  public init(speed: Speed, needsCloud: Bool = false) {
    self.speed = speed
    self.needsCloud = needsCloud
  }

  /// Whether the GitHub App could reach the repository at all.
  public static func applies(to repository: Repository) -> Bool { key(repository).hasPrefix("github.com/") }

  /// What the App's installed repositories and unconfirmed accounts say about one repository.
  public static func speed(of repository: Repository, installed: [String], unconfirmed: [String]) -> Speed {
    let key = key(repository)
    if let origin = installed.first(where: { Repository.key(originURL: $0) == key }) { return .instant(origin: origin) }
    let owner = key.split(separator: "/").dropFirst().first.map(String.init)
    if let account = unconfirmed.first(where: { $0.lowercased() == owner }) { return .paused(account: account) }
    return .withinAMinute
  }

  private static func key(_ r: Repository) -> String { Repository.key(originURL: r.originURL.isEmpty ? r.id : r.originURL) }

  public var isInstant: Bool { if case .instant = speed { true } else { false } }

  public var label: String { isInstant ? "Instant" : "Within a minute" }

  public var detail: String {
    switch speed {
    case .instant: "GitHub tells Bossanova about each change as it happens"
    case .withinAMinute: "Bossanova asks GitHub for changes every 20 to 60 seconds"
    case .paused(let account): "Instant updates are paused until an admin of \(account) confirms them on GitHub"
    }
  }

  public var intent: DisplayIntent {
    switch speed {
    case .instant: .success
    case .withinAMinute: .muted
    case .paused: .warning
    }
  }

  /// The button that makes them faster; nil when nothing would.
  public var action: String? {
    switch speed {
    case .instant: nil
    case .withinAMinute: "Make it instant"
    case .paused: "Confirm on GitHub"
    }
  }

  public static let needsCloudTitle = "Instant updates need Cloud"
  public static let needsCloudMessage = "Cloud is $9 a month per seat. Without it, changes still show within a minute."
  public static let turnOffMessage = "Changes on GitHub then show within a minute. Triggers from GitHub stop for this repository."
}
