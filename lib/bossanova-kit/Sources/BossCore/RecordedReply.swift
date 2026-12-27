import Foundation

/// Whether one of the person's turns is a given reply. A reply's files are typed as paths ahead of
/// its words: an upload's by the daemon, as `…/upload-<number><extension>`
/// (`services/bossd/internal/chatupload/chatupload.go`), and this Mac's own by `LocalAttachments`, in
/// the words themselves. Claude Code sometimes records an image as `[Image #1]` instead of its path.
/// The daemon also writes an installed skill command with the agent's own prefix
/// (`RenderBossCommandPrefix` in `services/bossd/internal/session/tmux_chat.go`).
enum RecordedReply {
  /// `attachments` is the reply's uploads, nil when it has some and nobody here knows which.
  static func matches(_ turn: String, words: String, attachments: [HeldReply.Attachment]?) -> Bool {
    let upload = /\/[^\n]*?\/upload-\d+(\.[A-Za-z0-9]{1,9})?(?=\s|$)/
    let imageMark = /\[Image #\d+\](?=\s|$)/
    // As `LocalAttachments` types one, with its spaces escaped.
    let localPath = /\/(?:\\.|[^\\\s])+(?=\s|$)/
    var turn = turn.drop(while: \.isWhitespace)
    if let attachments {
      for name in attachments.map(\.name) {
        guard turn.skip(upload, where: { $0.1.map(String.init) == storedExtension(name) }) || (isImage(name) && turn.skip(imageMark))
        else { return false }
      }
    } else {
      guard turn.skip(upload) || turn.skip(imageMark) else { return false }
      while turn.skip(upload) || turn.skip(imageMark) {}
    }
    var words = words.drop(while: \.isWhitespace)
    while let path = words.prefixMatch(of: localPath)?.0,
      turn.skip(localPath, where: { $0 == path }) || (isImage(path) && turn.skip(imageMark))
    { words.skip(localPath) }
    return canonical(turn) == canonical(words)
  }

  static func isImage(_ name: some StringProtocol) -> Bool {
    ["png", "jpg", "jpeg", "gif", "webp"].contains(name.lowercased().split(separator: ".").last ?? "")
  }

  /// `chatupload.safeExt`: the extension a stored upload keeps, with its dot.
  private static func storedExtension(_ name: String) -> String? {
    name.firstMatch(of: /\.[A-Za-z0-9]{1,9}$/).map { String($0.0) }
  }

  /// Codex takes a skill as `$name`, Claude as `/name`, and either may space its arguments anew.
  private static func canonical(_ words: some StringProtocol) -> String {
    let trimmed = words.trimmingCharacters(in: .whitespacesAndNewlines)
    guard trimmed.hasPrefix("/") || trimmed.hasPrefix("$") else { return trimmed }
    let command = trimmed.drop { $0 == "/" || $0 == "$" }
    let name = command.prefix { !$0.isWhitespace }
    let arguments = command.dropFirst(name.count).trimmingCharacters(in: .whitespacesAndNewlines)
    return arguments.isEmpty ? "/\(name)" : "/\(name) \(arguments)"
  }
}

extension Substring {
  /// Drops a leading `pattern` that `isIt` and the space after it; false when there is none.
  @discardableResult
  fileprivate mutating func skip<Output>(_ pattern: Regex<Output>, where isIt: (Output) -> Bool = { _ in true }) -> Bool {
    guard let found = prefixMatch(of: pattern), isIt(found.output) else { return false }
    self = self[found.range.upperBound...].drop(while: \.isWhitespace)
    return true
  }
}
