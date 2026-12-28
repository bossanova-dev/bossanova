import Foundation

/// Errors a computer wrote for its command line, in words for a person who only has the apps. The
/// web keeps the same table in services/web/src/shared/lib/plainErrors.ts;
/// Tests/BossCoreTests/Fixtures/plain-errors.json holds both to one set of answers.
public enum PlainErrors {
  /// The message as it is where it names no command. Otherwise what to do in the app, or, for a
  /// message not known here, what went wrong without the command.
  public static func words(_ message: String) -> String {
    if !message.contains("(delivery state: "), let (_, words) = notStarted.first(where: { message.contains($0.mark) }) { return words }
    guard message.contains(command) else { return message }
    if let (_, words) = known.first(where: { message.contains($0.mark) }) { return words }
    var kept = ""
    var rest = message.replacing(aside) { $0.output.contains(command) ? "" : String($0.output) }[...]
    var separator = ""
    while !rest.isEmpty {
      let end = rest.firstMatch(of: #/; | — |\. /#)
      let clause = rest[..<(end?.range.lowerBound ?? rest.endIndex)]
      if !clause.contains(command) { kept += (kept.isEmpty ? "" : separator) + clause }
      separator = end.map { String($0.output) } ?? ""
      rest = end.map { rest[$0.range.upperBound...] } ?? ""
    }
    return kept.isEmpty ? unknown : kept
  }

  /// Why a chat shows nothing, or nothing when its agent simply has not spoken, which the screen
  /// says better than the computer's "transcript not yet available for this chat".
  public static func emptyChat(_ reason: String) -> String {
    reason == "transcript not found" || reason.hasSuffix("for this chat") ? "" : words(reason)
  }

  static let unknown = "That needs a fix on the computer itself. Open Bossanova there and try again."

  /// Why an agent did not start. The computer puts a copy of the terminal's screen after these,
  /// which is for its log. A message that was not delivered (its delivery state is named) has its
  /// own words.
  private static let notStarted: [(mark: String, words: String)] = [
    (
      "Antigravity folder-trust prompt",
      "Antigravity is asking whether to trust this repository. Open it there once and say yes, then try again."
    ),
    (
      "folder-trust prompt",
      "Claude is asking whether to trust this repository. Open Bossanova on that computer and trust the repository there."
    ),
    (
      "pane is showing a modal",
      "The agent opened on a question of its own, so nothing was sent to it. Open the agent once on that computer and answer it, then try again."
    ),
    (
      "is gone: capture-pane",
      "The agent closed as soon as it opened. Check on that computer that it still starts, then try again."
    ),
    (
      "start failed under host load",
      "That computer was too busy to start the agent. Try again in a moment."
    ),
    (
      "ready marker",
      "The agent took too long to start. Try again in a moment."
    ),
  ]

  private static let known: [(mark: String, words: String)] = [
    (
      "was removed from Bossanova",
      "That computer was removed from Bossanova. Open Bossanova on it and sign in to add it back."
    ),
    (
      "daemon was removed",
      "That computer was removed from Bossanova. Open Bossanova on it and sign in to add it back."
    ),
    (
      "boss login",
      "That computer is signed out. Open Bossanova on it and sign in again."
    ),
    (
      "devices were reset",
      "Your devices were reset. Check the new list in Settings, under Devices, then try again."
    ),
    (
      "no worktree base directory",
      "That repository has no folder for new sessions yet. Choose one in the repository’s settings."
    ),
    (
      "--serve-script",
      "Bossanova doesn’t know how to start this app yet. Fill in Serve in the repository’s settings."
    ),
    (
      "no eligible account to rotate to",
      "No other account can take over. Turn one on, or sign in to one again, in Settings under Agent accounts."
    ),
    (
      "upgrade Claude",
      "Claude is out of date on that computer. Update it there, then try again."
    ),
    (
      "Free covers",
      "The free plan has no room for another computer. Start Cloud to add this one, or remove one of your computers first."
    ),
    (
      "cannot run an untrusted repository",
      "Antigravity only works in repositories you trust. Open Bossanova on that computer and trust the repository there."
    ),
    (
      "upgrade OpenCode",
      "OpenCode is out of date on that computer. Update it there, then try again."
    ),
    (
      "would make this a collision",
      "This session’s subagents clash with that account. Choose a different account."
    ),
    (
      "approve this daemon on the device roster",
      "That computer is not one of your approved devices yet. Approve it in Settings, under Devices, then try again."
    ),
    (
      "could not authenticate to GitHub",
      "That computer is signed out of GitHub. Sign in to GitHub on it, then try again."
    ),
  ]

  private nonisolated(unsafe) static let command =
    /\b(?:boss|gh|brew) (?:(?:login|merge|new|update|upgrade)\b|(?:init|settings) (?:\S+ )?--|(?:account|auth|cron|daemon|devices|org|pr|project|repair|repo|skills|viewer)(?: devices| roster)? (?:add|apply|approve|doctor|fingerprint|found|install|list|login|ls|pending|pin|reauth|recovery|refresh|remove|request|restart|revoke|show|start|status|stop|switch|trust|trust-reset|update)\b)/
  private nonisolated(unsafe) static let aside = /\s*\([^()]*\)/
}
