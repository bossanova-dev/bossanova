import Foundation

/// A session's name taken from the start of its first message, for the person to change.
public enum SessionName {
  static let maxLength = 60

  /// The first line's opening clause, whole words only: "Make the retry limit a setting, and show
  /// it on the webhook page" names "Make the retry limit a setting".
  public static func from(_ message: String) -> String {
    let lines = message.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: markers) }
    guard let line = lines.first(where: { !$0.isEmpty }) else { return "" }
    var words: [Substring] = []
    var length = 0
    for word in line.split(whereSeparator: \.isWhitespace) {
      if length + word.count > maxLength, !words.isEmpty { break }
      words.append(word)
      length += word.count + 1
      // A clause of a word or two ("Hi," or "Ok.") names nothing, so it runs on.
      if words.count > 2, let last = word.last, ".,;:?!".contains(last) { break }
    }
    return String(words.joined(separator: " ").trimmingCharacters(in: markers).prefix(maxLength))
  }

  /// Markdown's line markers, and what a clause can end on.
  private static let markers = CharacterSet.whitespaces.union(CharacterSet(charactersIn: "#>*-`.,;:?!"))
}
