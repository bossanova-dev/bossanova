import Foundation

/// What a permission prompt warns of, apart from the countdown Claude Code puts in the same words
/// when it refuses the request by itself.
public struct QuestionCaution: Sendable, Equatable {
  /// The warning without its countdown; empty when that was all of it.
  public let text: String
  /// Seconds left before the agent refuses the request by itself, as the prompt last showed them.
  public let secondsLeft: Int?

  public init(_ warning: String) {
    let warning = warning.replacing("\u{FE0F}", with: "")
    // "⚠ Claude Code will automatically block this request in 1:44, to avoid holding up an unattended session"
    let countdown = /[⚠\s]*[^.!?⚠]*\bautomatically\s+(?:block|deny|reject)[^.!?]*?\bin\s+(?:(\d+):(\d{2})|(\d+)\s*s(?:ec(?:ond)?s?)?\b)[^.!?]*[.!]?/
      .ignoresCase()
    guard let found = warning.firstMatch(of: countdown) else {
      (text, secondsLeft) = (Self.trimmed(warning), nil)
      return
    }
    let (_, minutes, seconds, plain) = found.output
    secondsLeft = plain.flatMap { Int($0) } ?? (minutes.flatMap { Int($0) } ?? 0) * 60 + (seconds.flatMap { Int($0) } ?? 0)
    text = Self.trimmed(warning.replacing(found.output.0, with: " ", maxReplacements: 1))
  }

  private static func trimmed(_ words: String) -> String {
    words.trimmingCharacters(in: CharacterSet(charactersIn: "⚠").union(.whitespacesAndNewlines))
  }

  /// "1:44".
  public static func clock(_ seconds: Int) -> String { "\(max(seconds, 0) / 60):\(String(max(seconds, 0) % 60 + 100).suffix(2))" }
}

extension ChatQuestion {
  public var caution: QuestionCaution { QuestionCaution(warning) }

  /// The prompt as the person sees it, without what ticks or what they filled in. Two readings of
  /// one prompt are equal here, though the computer may give each its own id.
  public var asked: ChatQuestion {
    var q = self
    q.id = ""
    q.warning = caution.text
    q.selectedOptionIndexes = []
    q.freeText = ""
    return q
  }
}
