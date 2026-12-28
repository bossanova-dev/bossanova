import Foundation

/// The files one of the person's turns carries, told apart from its words. bossd types each file's
/// path ahead of the words, under a name of its own (`services/bossd/internal/chatupload/chatupload.go`),
/// and Claude Code sometimes records a picture as `[Image #1]` instead.
public struct RecordedFiles: Sendable, Equatable {
  public struct File: Sendable, Equatable {
    /// Where the session's machine keeps it; nil where the agent recorded only a picture's mark.
    public let path: String?
    /// As typed and without its dot; empty for none.
    public let fileExtension: String
    /// What that machine calls it.
    public var name: String? { path.map { URL(fileURLWithPath: $0).lastPathComponent } }
    public var isPicture: Bool { path == nil || RecordedReply.isImage("." + fileExtension) }
  }

  public let files: [File]
  public let words: String

  public init(_ turn: String) {
    var rest = RecordedReply.unquoted(turn)[...].drop(while: \.isWhitespace)
    var files: [File] = []
    // Only a path or a mark starts so, and most turns are neither.
    while rest.hasPrefix("/") || rest.hasPrefix("[") {
      if let upload = rest.prefixMatch(of: /\/\S*?\/bossd-chat-uploads[^\/\s]*\/upload-\d+(?:\.([A-Za-z0-9]{1,9}))?(?=\s|$)/) {
        files.append(File(path: String(upload.0), fileExtension: upload.1.map(String.init) ?? ""))
        rest = rest[upload.range.upperBound...]
      } else if let mark = rest.prefixMatch(of: /\[Image #\d+\](?=\s|$)/) {
        files.append(File(path: nil, fileExtension: ""))
        rest = rest[mark.range.upperBound...]
      } else {
        break
      }
      rest = rest.drop(while: \.isWhitespace)
    }
    self.files = files
    words = files.isEmpty ? turn : String(rest)
  }

  /// A turn's words without the files typed ahead of them as their own paths, as they are for an
  /// agent on this computer. The whole turn where it does not begin with them all.
  public static func words(of turn: String, typed paths: [String]) -> String {
    var rest = RecordedReply.unquoted(turn)[...].drop(while: \.isWhitespace)
    for path in paths {
      let typed = LocalAttachments.typed(path)
      if rest.hasPrefix(typed) {
        rest = rest.dropFirst(typed.count)
      } else if let mark = rest.prefixMatch(of: /\[Image #\d+\](?=\s|$)/) {
        rest = rest[mark.range.upperBound...]
      } else {
        return turn
      }
      rest = rest.drop(while: \.isWhitespace)
    }
    return String(rest)
  }

  /// Whether a turn is the message sent with these words and files.
  public static func isTurn(_ turn: String, words: String, names: [String]) -> Bool {
    RecordedReply.matches(turn, words: words, attachments: names.map { HeldReply.Attachment(uploadID: "", name: $0) })
  }
}
