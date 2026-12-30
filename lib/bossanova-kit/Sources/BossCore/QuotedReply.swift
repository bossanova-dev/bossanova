import Foundation

/// One quoted passage of a sent reply: the section it is from, the passage, and the reader's reply
/// to it (services/web/src/features/chat/lib/quotedReply.ts QuotedItem).
public struct QuotedItem: Sendable, Equatable {
  public var section: String
  public var quote: String
  public var reply: String

  public init(section: String, quote: String, reply: String) {
    self.section = section
    self.quote = quote
    self.reply = reply
  }
}

/// A message `ProofReply.compose` wrote, read back as the reader wrote it: each quote with its
/// reply, then any other comments. The chat shows this in place of the tags the agent reads.
public struct QuotedReply: Sendable, Equatable {
  public var items: [QuotedItem]
  public var comments: String

  public init(items: [QuotedItem], comments: String) {
    self.items = items
    self.comments = comments
  }

  /// The person's own words alone, without what they answer.
  public var plain: String { (items.map(\.reply) + [comments]).filter { !$0.isEmpty }.joined(separator: "\n\n") }

  static let notePrefix = "Text inside <proof-quote-"
  /// `ProofReply.compose` writes the first, the review page's older name (quotedReply.ts NOTE).
  static let noteRests = ["> tags is copied from the proof page", "> tags is copied from the review page"]
  static let section = "Section: "
  static let other = "Other comments:"

  /// The quoted replies a message holds, or nil for any message `ProofReply.compose` did not
  /// write, or one whose tags are malformed (quotedReply.ts parseQuotedReply).
  public static func parse(_ text: String) -> QuotedReply? {
    // By scalar, as JavaScript splits: a "\r\n" is one Swift character.
    let lines = text.unicodeScalars.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
    guard lines.count > 1, let tag = tag(inNote: lines[1]) else { return nil }
    func line(_ i: Int) -> String? { lines.indices.contains(i) ? lines[i] : nil }
    var items: [QuotedItem] = []
    var at = 2
    while line(at) == "" { at += 1 }
    while line(at) == "<\(tag)>" {
      guard let (item, end) = readItem(lines, at: at + 1, tag: tag) else { return nil }
      items.append(item)
      at = end
    }
    guard !items.isEmpty else { return nil }
    let comments = line(at) == other ? trim(lines[(at + 1)...].joined(separator: "\n")) : ""
    return QuotedReply(items: items, comments: comments)
  }

  /// The tag the note line names, as `proof-quote-` and eight lowercase hex digits.
  static func tag(inNote line: String) -> String? {
    guard let rest = after(notePrefix, in: line) else { return nil }
    let nonce = rest.unicodeScalars.prefix(8)
    guard nonce.count == 8, nonce.allSatisfy({ ("0"..."9").contains($0) || ("a"..."f").contains($0) }),
      noteRests.contains(where: { rest.unicodeScalars.dropFirst(8).starts(with: $0.unicodeScalars) })
    else { return nil }
    return "proof-quote-\(String(String.UnicodeScalarView(nonce)))"
  }

  /// What follows `prefix` in `line`, matched by scalar as JavaScript's `startsWith` matches, or nil.
  static func after(_ prefix: String, in line: String) -> String? {
    guard line.unicodeScalars.starts(with: prefix.unicodeScalars) else { return nil }
    return String(String.UnicodeScalarView(line.unicodeScalars.dropFirst(prefix.unicodeScalars.count)))
  }

  /// One item from the lines after its opening tag, and the index after it; nil when malformed.
  static func readItem(_ lines: [String], at: Int, tag: String) -> (QuotedItem, Int)? {
    guard lines.indices.contains(at), let heading = after(section, in: lines[at]),
      let close = lines[at...].firstIndex(of: "</\(tag)>")
    else { return nil }
    let quote = unfence(tag, lines[(at + 1)..<close].joined(separator: "\n"))
    var end = close + 1
    while end < lines.count && lines[end] != "<\(tag)>" && lines[end] != other { end += 1 }
    let reply = trim(lines[(close + 1)..<end].joined(separator: "\n"))
    return (QuotedItem(section: unfence(tag, heading), quote: quote, reply: reply), end)
  }

  /// Undoes `ProofReply.compose`'s fencing of the tag inside quoted text.
  static func unfence(_ tag: String, _ text: String) -> String {
    text.replacingOccurrences(of: "<\\/\(tag)", with: "</\(tag)").replacingOccurrences(of: "<\\\(tag)", with: "<\(tag)")
  }

  static func trim(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }
}
