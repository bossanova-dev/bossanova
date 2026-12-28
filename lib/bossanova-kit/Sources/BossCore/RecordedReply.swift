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
    let plain = unquoted(turn)
    var turn = plain.drop(while: \.isWhitespace)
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

  /// A turn without the quotes bossd types round its first path for Claude Code (`QuoteLeadingPath` in
  /// `lib/bossalib/contract/plugin/userturn/leading_path.go`). A bossd from before 2027 leaves them in
  /// a message long enough to count as a paste.
  static func unquoted(_ turn: String) -> String {
    let start = turn.drop(while: \.isWhitespace)
    guard start.hasPrefix("'/"), let quoted = start.prefixMatch(of: /'(\/[^'\n\/]+\/[^'\n]+)'(?=\s|$)/) else { return turn }
    let path = quoted.1.replacing("\\", with: "\\\\").replacing(" ", with: "\\ ")
    return String(path) + start[quoted.range.upperBound...]
  }

  static func isImage(_ name: some StringProtocol) -> Bool {
    ["png", "jpg", "jpeg", "gif", "webp"].contains(name.lowercased().split(separator: ".").last ?? "")
  }

  /// `chatupload.safeExt`: the extension a stored upload keeps, with its dot.
  private static func storedExtension(_ name: String) -> String? {
    name.firstMatch(of: /\.[A-Za-z0-9]{1,9}$/).map { String($0.0) }
  }

  /// An agent may space the words anew. Codex takes a skill as `$name`, Claude as `/name`.
  private static func canonical(_ words: some StringProtocol) -> String {
    let spaced = words.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    guard spaced.hasPrefix("/") || spaced.hasPrefix("$") else { return spaced }
    return "/" + spaced.drop { $0 == "/" || $0 == "$" }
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
