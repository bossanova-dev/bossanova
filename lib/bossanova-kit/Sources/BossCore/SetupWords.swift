import Foundation

/// A setup check in words for a person who has never opened a terminal. The checks' own titles and
/// fixes (services/bossd/internal/setupcheck) are written for the command line.
public struct SetupWords: Sendable, Equatable {
  public struct Link: Sendable, Equatable {
    public let title: String
    public let url: URL
  }

  /// The sign-in provider the GitHub check uses, as bossd names it.
  public static let gitHub = "github"

  public var title: String
  /// What to do about it, shown while the check needs attention.
  public var help = ""
  /// Where to get what is missing.
  public var link: Link?
  public var isGitHubSignIn = false

  public init(_ finding: SetupFinding) {
    let isMissing = finding.needsAttention
    switch finding.id {
    case "daemon-running":
      title = isMissing ? "Bossanova isn’t running on this Mac" : "Bossanova is running on this Mac"
      help = "Quit the app and open it again."
    case "repo-registered":
      title = isMissing ? "No repository yet" : "A repository is set up"
      help = "Choose one in the next step."
    case "agent-runner":
      title = isMissing ? "Bossanova can’t start agents yet" : "Bossanova can start agents"
      help = "Quit the app and open it again."
    case "agent-cli-on-path":
      title = isMissing ? "No agent on this Mac yet" : "An agent is on this Mac"
      help = "Install Claude Code, Codex or another agent, then check again."
      link = Self.link("Get Claude Code", "https://claude.com/claude-code")
    case "gh-auth":
      title = isMissing ? "Not signed in to GitHub" : "Signed in to GitHub"
      help = "Bossanova opens pull requests as you."
      isGitHubSignIn = isMissing
    case "node-on-daemon-path":
      title = isMissing ? "Node.js isn’t on this Mac yet" : "Node.js is on this Mac"
      help = "Some agents and Bossanova’s skills need it. Install it, then check again."
      link = Self.link("Get Node.js", "https://nodejs.org/en/download")
    case "tmux-on-daemon-path":
      title = isMissing ? "tmux isn’t on this Mac yet" : "tmux is on this Mac"
      help = "Bossanova keeps your agents running in it. Install it, then check again."
      link = Self.link("How to get tmux", "https://docs.bossanova.dev/install")
    default:
      title = finding.title
      help = finding.recommendation
    }
  }

  static func link(_ title: String, _ url: String) -> Link? {
    URL(string: url).map { Link(title: title, url: $0) }
  }
}
