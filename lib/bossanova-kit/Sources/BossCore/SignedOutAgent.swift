import Foundation

/// What Claude says in a chat when its sign-in has run out: "Login expired · Please run /login". It
/// asks for a command nobody can type in an app, so the apps say it their own way and offer the
/// sign-in. The web keeps the same rule in services/web/src/features/chat/lib/signedOut.ts.
public enum SignedOutAgent {
  public static let provider = "claude"
  public static let words = "Claude is signed out on this session’s computer, so it couldn’t answer."

  /// Whether the whole of a message is that one line. A message that only mentions it is not.
  public static func isSaid(_ text: String) -> Bool {
    let line = text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard line.utf8.count < 400, !line.contains(where: \.isNewline) else { return false }
    return line.firstMatch(of: #/(^|· ?)Please run /login\.?$/#.ignoresCase()) != nil
  }

  /// The last thing the person said, when all the agent has said since is that it is signed out. Nil
  /// when it was another agent's message that it could not answer.
  public static func unanswered(_ blocks: [TranscriptBlock]) -> String? {
    guard case .prose(_, words, _) = blocks.last else { return nil }
    var before = blocks.dropLast()
    while let block = before.popLast() {
      switch block {
      case .user(_, let text): return text
      case .agents: return nil
      // One that came after an answer began a turn of its own.
      case .sent: if case .prose(_, _, isComment: false) = before.last { return nil }
      default: break
      }
    }
    return nil
  }
}
