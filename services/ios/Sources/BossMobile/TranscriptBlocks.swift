import BossApp
import BossCore
import SwiftUI

/// One block of a conversation: the person's message in a bubble, the agent's reply with copy and
/// quote, its work folded into "Worked for 41m", and quiet event rows.
struct BlockView: View {
  let block: TranscriptBlock
  let isLive: Bool
  let now: Date
  let copy: @MainActor (String) -> Void
  let quote: (String) -> Void

  var body: some View {
    switch block {
    case .user(_, let text): UserBubble(text: text)
    case .prose(_, let text):
      VStack(alignment: .leading, spacing: Scale.sp4) {
        Markdown(text: text)
        HStack(spacing: 0) {
          action(.copy, "Copy") { copy(text) }
          action(.sendback, "Quote in reply") { quote(text) }
        }
        .padding(.leading, -Scale.sp10)
      }
      .padding(.bottom, Scale.sp12)
    case .work(_, let rows, let startedAt, let endedAt):
      WorkFold(rows: rows, label: TranscriptFolding.workLabel(startedAt: startedAt, endedAt: endedAt, live: isLive, now: now), isLive: isLive)
    case .event(_, let source, let actor, let text, let url, let at):
      event(source, Text(verbatim: actor).fontWeight(.medium).foregroundStyle(Palette.body) + Text(verbatim: " \(text)"), url, at)
    }
  }

  func action(_ icon: WebIconName, _ label: String, _ run: @escaping () -> Void) -> some View {
    Button(action: run) {
      Image(web: icon, size: Scale.iconLg).foregroundStyle(Palette.tertiary).frame(width: 38, height: 36).contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .accessibilityLabel(label)
  }

  func event(_ source: String, _ line: Text, _ url: String, _ at: Date?) -> some View {
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp8) {
      Image(web: ["github": .pr, "automation": .clock, "bossanova": .bolt][source] ?? .sparkle, size: Scale.iconMd)
      if let link = URL(string: url), ["http", "https"].contains(link.scheme?.lowercased() ?? "") {
        Link(destination: link) { line.multilineTextAlignment(.leading) }
      } else {
        line
      }
      Spacer(minLength: Scale.sp4)
      if let at { Text(TranscriptFolding.rowTime(at, now: now)).fixedSize() }
    }
    .font(Face.mini)
    .foregroundStyle(Palette.secondary)
    .padding(.bottom, Scale.sp18)
  }
}

/// The person's words at the right, at most four fifths of the column. A reply to a review page
/// shows as its quotes and replies. A very long message folds.
struct UserBubble: View {
  let text: String
  @State private var isExpanded = false

  var isLong: Bool { text.utf8.count > 4_000 || text.utf8.lazy.filter { $0 == UInt8(ascii: "\n") }.count >= 40 }

  var body: some View {
    HStack(spacing: 0) {
      Spacer(minLength: Scale.sp48 + Scale.sp12)
      VStack(alignment: .leading, spacing: Scale.sp8) {
        if let quoted = QuotedReply.parse(text) {
          ForEach(Array(quoted.items.enumerated()), id: \.offset) { _, item in
            QuotedText(text: item.quote, lines: 2)
            if !item.reply.isEmpty { Text(verbatim: item.reply) }
          }
          if !quoted.comments.isEmpty { Text(verbatim: quoted.comments) }
        } else {
          Text(verbatim: text).lineLimit(isLong && !isExpanded ? 24 : nil)
          if isLong {
            Button(isExpanded ? "Show less" : "Show all") { isExpanded.toggle() }.font(Face.miniMedium).foregroundStyle(Token.link).buttonStyle(.plain)
          }
        }
      }
      .font(Face.body)
      .foregroundStyle(Palette.title)
      .lineSpacing(3)
      .textSelection(.enabled)
      .padding(.vertical, Scale.sp10)
      .padding(.horizontal, Scale.sp16)
      .background(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).fill(Token.bubble))
    }
    .padding(.bottom, Scale.sp20)
  }
}

/// A quoted passage behind the web's quote bar, always as plain text.
struct QuotedText: View {
  let text: String
  var lines: Int?

  var body: some View {
    Text(verbatim: text).font(Face.small).foregroundStyle(Palette.secondary).lineLimit(lines).fixedSize(horizontal: false, vertical: true)
      .padding(.leading, Scale.sp12)
      .overlay(alignment: .leading) { Capsule().fill(Token.quoteBar).frame(width: Scale.sp3) }
  }
}

/// "Worked for 41m", which opens to each call the agent made.
struct WorkFold: View {
  let rows: [WorkRow]
  let label: String
  let isLive: Bool
  @State private var isOpen = false

  static let icons: [String: WebIconName] = [
    "Read": .eye, "Edited": .pencil, "Wrote": .pencil, "Added": .pencil, "Deleted": .pencil, "Searched": .search, "Listed": .search,
    "Ran": .terminal, "Fetched": .ext, "Called": .ext,
  ]

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Button { withAnimation(.snappy) { isOpen.toggle() } } label: {
        HStack(spacing: Scale.sp6) {
          if isLive { Spinner(name: .sparkle, size: Scale.iconMd) }
          Text(label)
          Image(web: .caretR, size: Scale.iconMd).rotationEffect(.degrees(isOpen ? 90 : 0))
        }
        .font(Face.body)
        .foregroundStyle(Palette.secondary)
        .frame(minHeight: 36)
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
      if isOpen {
        VStack(alignment: .leading, spacing: Scale.sp8) { ForEach(Array(rows.enumerated()), id: \.offset) { _, r in step(r) } }
          .padding(.leading, Scale.sp14)
          .overlay(alignment: .leading) { Rectangle().fill(Token.border2).frame(width: 1) }
          .padding(.leading, Scale.sp6)
          .padding(.vertical, Scale.sp6)
      }
    }
    .padding(.bottom, Scale.sp10)
  }

  @ViewBuilder func step(_ row: WorkRow) -> some View {
    switch row {
    case .note(let text): Text(verbatim: text).font(Face.mini).foregroundStyle(Palette.secondary)
    case .step(let verb, let object, let result, let isError):
      HStack(spacing: Scale.sp8) {
        Image(web: Self.icons[verb] ?? .sparkle, size: Scale.iconMd)
        Text(verbatim: verb).fixedSize()
        if !object.isEmpty { Text(verbatim: object).font(Face.monoMini).lineLimit(1).truncationMode(.middle) }
        Spacer(minLength: Scale.sp4)
        let shown = result.isEmpty && isError ? "failed" : result
        if !shown.isEmpty { Text(verbatim: shown).font(Face.monoMini).foregroundStyle(isError ? Token.red : Palette.secondary).lineLimit(1).frame(maxWidth: 110, alignment: .trailing) }
      }
      .font(Face.mini)
      .foregroundStyle(Palette.secondary)
    }
  }
}

/// An agent's message: paragraphs and lists with inline markdown, headings, quotes, tables, and
/// code in blocks that scroll sideways.
struct Markdown: View {
  let text: String

  var body: some View {
    let blocks = MarkdownBlock.parse(text)
    VStack(alignment: .leading, spacing: 0) {
      ForEach(Array(blocks.enumerated()), id: \.offset) { at, b in
        block(b).padding(.top, at == 0 ? 0 : gap(blocks[at - 1], b))
      }
    }
    .font(Face.body)
    .lineSpacing(4)
    .foregroundStyle(Palette.body)
    .textSelection(.enabled)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  func gap(_ a: MarkdownBlock, _ b: MarkdownBlock) -> CGFloat {
    if case .listItem = a { if case .listItem = b { return Scale.sp6 } }
    return Scale.sp14
  }

  @ViewBuilder func block(_ b: MarkdownBlock) -> some View {
    switch b {
    case .paragraph(let p): inline(p)
    case .heading(let level, let h): inline(h).font(level <= 2 ? Face.heading : Face.body.weight(.semibold)).foregroundStyle(Palette.title)
    case .listItem(let marker, let item):
      HStack(alignment: .firstTextBaseline, spacing: Scale.sp8) {
        Text(marker).monospacedDigit().foregroundStyle(Palette.secondary).frame(minWidth: Scale.sp16, alignment: .trailing)
        inline(item)
      }
    case .quote(let q):
      inline(q).foregroundStyle(Palette.secondary).padding(.leading, Scale.sp12)
        .overlay(alignment: .leading) { Capsule().fill(Token.quoteBar).frame(width: Scale.sp3) }
    case .code(_, let code):
      ScrollView(.horizontal, showsIndicators: false) { Text(verbatim: code).font(Face.mono).textSelection(.enabled).padding(Scale.sp14) }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Scale.r2xl, style: .continuous).fill(Token.codeBg))
    case .table(let header, _, let rows):
      // A table keeps its columns and scrolls, rather than wrapping each cell to a word a line.
      ScrollView(.horizontal, showsIndicators: false) {
        Grid(alignment: .topLeading, horizontalSpacing: Scale.sp20, verticalSpacing: Scale.sp8) {
          GridRow { ForEach(Array(header.enumerated()), id: \.offset) { _, c in inline(c).fontWeight(.semibold) } }
          ForEach(Array(rows.enumerated()), id: \.offset) { _, r in
            Rectangle().fill(Token.border2).frame(height: 1).gridCellUnsizedAxes(.horizontal)
            GridRow { ForEach(Array(r.enumerated()), id: \.offset) { _, c in inline(c).frame(maxWidth: 220, alignment: .leading) } }
          }
        }
        .font(Face.small)
        .padding(Scale.sp14)
      }
      .overlay(RoundedRectangle(cornerRadius: Scale.r2xl, style: .continuous).strokeBorder(Token.border2, lineWidth: 1))
    }
  }

  func inline(_ s: String) -> Text {
    var a = (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(s)
    for run in a.runs where run.inlinePresentationIntent?.contains(.code) == true {
      a[run.range].font = Face.mono
      a[run.range].backgroundColor = Token.codeBg
    }
    for run in a.runs where run.link != nil { a[run.range].foregroundColor = Token.link }
    return Text(a)
  }
}
