import Foundation

/// An agent's message split into the blocks a transcript draws: paragraphs (with inline markdown
/// left for the renderer), fenced code, headings, list items, quotes and pipe tables. Only the
/// structure is read here; nothing is interpreted as HTML.
public enum MarkdownBlock: Sendable, Equatable {
  case paragraph(String)
  case code(language: String, text: String)
  case heading(level: Int, text: String)
  case listItem(marker: String, text: String)
  case quote(String)
  /// A GitHub pipe table. Each cell keeps its inline markdown, and every row has the header's width.
  case table(header: [String], alignments: [TableAlignment], rows: [[String]])

  public enum TableAlignment: Sendable, Equatable {
    case leading, center, trailing
  }

  public static func parse(_ text: String) -> [MarkdownBlock] {
    var blocks: [MarkdownBlock] = []
    var paragraph: [String] = []
    var code: (fence: String, language: String, lines: [String])?
    var table: (header: [String], alignments: [TableAlignment], rows: [[String]])?

    func flush() {
      if let t = table { blocks.append(.table(header: t.header, alignments: t.alignments, rows: t.rows)) }
      table = nil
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
      if let t = table, trimmed.contains("|") {
        let cells = tableCells(trimmed)
        table?.rows.append((0..<t.header.count).map { $0 < cells.count ? cells[$0] : "" })
        continue
      }
      // A delimiter row turns the paragraph's last line into a table's header.
      if let alignments = delimiterRow(trimmed), let last = paragraph.last, last.contains("|") {
        let header = tableCells(last.trimmingCharacters(in: .whitespaces))
        if header.count == alignments.count {
          paragraph.removeLast()
          flush()
          table = (header, alignments, [])
          continue
        }
      }
      if table != nil { flush() }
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

  /// A row's cells: outer pipes dropped, split on unescaped pipes, each cell trimmed, and `\|`
  /// read as a literal pipe, as GitHub does even inside code spans.
  static func tableCells(_ row: String) -> [String] {
    var body = Substring(row)
    if body.hasPrefix("|") { body = body.dropFirst() }
    if body.hasSuffix("|") && !body.hasSuffix("\\|") { body = body.dropLast() }
    var cells: [String] = []
    var cell = ""
    var escaped = false
    for ch in body {
      if escaped {
        cell.append(ch == "|" ? "|" : "\\\(ch)")
        escaped = false
      } else if ch == "\\" {
        escaped = true
      } else if ch == "|" {
        cells.append(cell.trimmingCharacters(in: .whitespaces))
        cell = ""
      } else {
        cell.append(ch)
      }
    }
    if escaped { cell.append("\\") }
    cells.append(cell.trimmingCharacters(in: .whitespaces))
    return cells
  }

  /// The column alignments a table's delimiter row (`|---|:-:|--:|`) sets, or nil for any other line.
  static func delimiterRow(_ line: String) -> [TableAlignment]? {
    guard line.contains("|") else { return nil }
    var alignments: [TableAlignment] = []
    for cell in tableCells(line) {
      let dashes = cell.trimmingCharacters(in: CharacterSet(charactersIn: ":"))
      guard !dashes.isEmpty, dashes.allSatisfy({ $0 == "-" }), cell.count - dashes.count <= 2 else { return nil }
      switch (cell.hasPrefix(":"), cell.hasSuffix(":")) {
      case (true, true): alignments.append(.center)
      case (false, true): alignments.append(.trailing)
      default: alignments.append(.leading)
      }
    }
    return alignments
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
