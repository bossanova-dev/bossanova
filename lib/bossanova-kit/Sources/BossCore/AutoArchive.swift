/// Why an automatic archiving rule archived a session
/// (services/web/src/features/sessions/lib/autoArchive.ts).
public enum AutoArchiveReason: String, Codable, Sendable, CaseIterable {
  case prClosed, idle

  /// What the repository settings say under the automatic archiving switches.
  public static let settingsNote =
    "Keeps orchestrators, sessions you replied to in the last 30 days and uncommitted work. "
    + "Files git ignores are deleted. To keep a chat, mark it as an orchestrator or reply to it."

  /// The note on the Trash row.
  public var note: String {
    switch self {
    case .prClosed: "Archived automatically: its pull request closed"
    case .idle: "Archived automatically: it was idle for 7 days"
    }
  }
}

/// Why an automatic archive left a live session alone.
public enum AutoArchiveHold: String, Codable, Sendable, CaseIterable {
  case uncommittedChanges, unpushedCommits, localFiles, worktreeState, checkFailed

  /// The line in the session's details.
  public var note: String {
    let reason =
      switch self {
      case .uncommittedChanges: "it has uncommitted changes"
      case .unpushedCommits: "it has unpushed commits"
      case .localFiles: "it has files that are not in git"
      case .worktreeState: "its worktree is locked, mid-rebase or holds a submodule"
      case .checkFailed: "its files could not be checked"
      }
    return "Not archived automatically: \(reason)."
  }
}
