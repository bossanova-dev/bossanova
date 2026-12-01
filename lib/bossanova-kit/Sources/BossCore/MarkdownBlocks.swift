import Foundation

/// An agent's message split into the blocks a transcript draws: paragraphs (with inline markdown
/// left for the renderer), fenced code, headings, list items and quotes. Only the structure is
/// read here; nothing is interpreted as HTML.
public enum MarkdownBlock: Sendable, Equatable {
  case paragraph(String)
  case code(language: String, text: String)
  case heading(level: Int, text: String)
  case listItem(marker: String, text: String)
  case quote(String)

  public static func parse(_ text: String) -> [MarkdownBlock] {
    var blocks: [MarkdownBlock] = []
    var paragraph: [String] = []
    var code: (fence: String, language: String, lines: [String])?

    func flush() {
      let p = paragraph.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
      if !p.isEmpty { blocks.append(.paragraph(p)) }
      paragraph = []
    }

    for line in text.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n") {
      let trimmed = line.trimmingCharacters(in: .whitespaces)
      if let open = code {
        if trimmed.hasPrefix(open.fence) && trimmed.trimmingCharacters(in: CharacterSet(charactersIn: open.fence.prefix(1).description)).isEmpty {
          blocks.append(.code(language: open.language, text: open.lines.joined(separator: "\n")))
          code = nil
        } else {
          code?.lines.append(line)
        }
        continue
      }
      if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
        flush()
        let ch = trimmed.first!
        let fence = String(trimmed.prefix { $0 == ch })
        code = (fence, String(trimmed.dropFirst(fence.count)).trimmingCharacters(in: .whitespaces), [])
        continue
      }
      if trimmed.isEmpty {
        flush()
        continue
      }
      if let h = heading(trimmed) {
        flush()
        blocks.append(h)
        continue
      }
      if let item = listItem(trimmed) {
        flush()
        blocks.append(item)
        continue
      }
      if trimmed.hasPrefix(">") {
        flush()
        blocks.append(.quote(String(trimmed.dropFirst()).trimmingCharacters(in: .whitespaces)))
        continue
      }
      paragraph.append(line)
    }
    if let open = code { blocks.append(.code(language: open.language, text: open.lines.joined(separator: "\n"))) }
    flush()
    return blocks
  }

  static func heading(_ line: String) -> MarkdownBlock? {
    let hashes = line.prefix { $0 == "#" }.count
    guard (1...6).contains(hashes), line.dropFirst(hashes).first == " " else { return nil }
    return .heading(level: hashes, text: String(line.dropFirst(hashes + 1)))
  }

  static func listItem(_ line: String) -> MarkdownBlock? {
    for bullet in ["- ", "* ", "+ "] where line.hasPrefix(bullet) {
      return .listItem(marker: "•", text: String(line.dropFirst(2)))
    }
    let digits = line.prefix { $0.isNumber }
    if !digits.isEmpty, digits.count <= 3, line.dropFirst(digits.count).hasPrefix(". ") {
      return .listItem(marker: "\(digits).", text: String(line.dropFirst(digits.count + 2)))
    }
    return nil
  }
}
