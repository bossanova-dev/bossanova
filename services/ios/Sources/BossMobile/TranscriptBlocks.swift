import BossApp
import BossClient
import BossCore
import SwiftUI

/// One block of a conversation: the person's message in a bubble, the agent's reply with copy and
/// quote, its calls folded into "Ran 3 commands", and quiet event rows.
struct BlockView: View, Equatable {
  let block: TranscriptBlock
  let isLive: Bool
  let now: Date
  /// The files of the person's own message.
  var files: [ShownFile] = []
  /// In an opened box of messages between agents, where a reply has no actions.
  var isInside = false
  /// A jump just went to it.
  var isFound = false
  let copy: @MainActor (String) -> Void
  let quote: (String) -> Void

  /// Drawn again only for what it shows, and not for each key typed under the chat. The clock moves
  /// the time on live work, and by the hour the day an event names.
  nonisolated static func == (a: Self, b: Self) -> Bool {
    func hour(_ d: Date) -> Int { Int(d.timeIntervalSinceReferenceDate / 3600) }
    return a.block == b.block && a.files == b.files && a.isFound == b.isFound && a.isLive == b.isLive && (a.isLive ? a.now == b.now : hour(a.now) == hour(b.now))
  }

  var body: some View {
    switch block {
    case .user(_, let text): UserBubble(text: RecordedFiles(text).words, files: files, isFound: isFound)
    case .prose(_, let text, let isComment):
      VStack(alignment: .leading, spacing: Scale.sp4) {
        Markdown(text: text, copy: copy)
        if !isComment, !isInside { actions(on: text) }
      }
      .padding(.bottom, Scale.sp12)
    case .work(_, let rows, let startedAt):
      WorkFold(rows: rows, label: isLive ? TranscriptFolding.workingLabel(since: startedAt, now: now) : TranscriptFolding.stepsLabel(rows), isLive: isLive)
    case .event(_, let source, let actor, let text, let url, let at):
      event(source, Text(verbatim: actor).fontWeight(.medium).foregroundStyle(Palette.body) + Text(verbatim: " \(text)"), url, at)
    case .handover(_, let handover, let at): HandoverCard(handover: handover, at: at, now: now)
    case .sent(_, let messages): AgentLines(messages: messages, now: now, isInside: isInside, copy: copy)
    case .agents(_, let turns, let startedAt, let endedAt): AgentsBox(turns: turns, startedAt: startedAt, endedAt: endedAt, now: now, copy: copy)
    }
  }

  func actions(on text: String) -> some View {
    HStack(spacing: 0) {
      CopyButton { copy(text) } label: { CopyIcon(isCopied: $0, color: Palette.tertiary).actionSize() }
        .buttonStyle(.plain)
        .accessibilityLabel("Copy")
      Button { quote(text) } label: { Image(web: .sendback, size: Scale.iconLg).foregroundStyle(Palette.tertiary).actionSize() }
        .buttonStyle(.plain)
        .accessibilityLabel("Quote in reply")
    }
    .padding(.leading, -Scale.sp10)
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

private extension View {
  /// The room an icon under a message takes, and the touches it takes.
  func actionSize() -> some View { frame(width: 40, height: 36).reach(4, 2) }
}

/// The person's words at the right, at most four fifths of the column. A reply to a review page
/// shows as its quotes and replies. A very long message folds.
struct UserBubble: View {
  let text: String
  var files: [ShownFile] = []
  /// A jump just went to it, which a short ring says.
  var isFound = false
  @State private var isExpanded = false

  var isLong: Bool { text.utf8.count > 4_000 || text.utf8.lazy.filter { $0 == UInt8(ascii: "\n") }.count >= 40 }

  var body: some View {
    VStack(alignment: .trailing, spacing: Scale.sp6) {
      if !text.isEmpty { words }
      if !files.isEmpty { SentFilesView(files: files).padding(.leading, Scale.sp48 + Scale.sp12) }
    }
    .frame(maxWidth: .infinity, alignment: .trailing)
    .padding(.bottom, Scale.sp20)
  }

  var words: some View {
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
      .overlay(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).stroke(Token.accent, lineWidth: 2).opacity(isFound ? 1 : 0))
    }
  }
}

/// A message that has not gone yet, faded as the web's, with what it waits for.
struct HeldBubble: View {
  let text: String
  var files: [ShownFile] = []
  let reason: String
  /// Nil for one the app put together, which the reply box could not show as it was written.
  let edit: (() -> Void)?
  let cancel: () -> Void

  var body: some View {
    VStack(alignment: .trailing, spacing: 0) {
      if !text.isEmpty { words }
      if !files.isEmpty { SentFilesView(files: files).opacity(0.6).padding(.top, text.isEmpty ? 0 : Scale.sp6) }
      HStack(spacing: Scale.sp14) {
        HStack(spacing: Scale.sp4) {
          Image(web: .clock, size: Scale.iconMd)
          Text(reason)
        }
        .foregroundStyle(Palette.secondary)
        Group {
          if let edit { Button("Take back", action: edit).accessibilityHint("Puts the message back in the reply box") }
          Button("Cancel", action: cancel).accessibilityLabel("Cancel the waiting message")
        }
        .buttonStyle(.plain)
        .fontWeight(.semibold)
        .foregroundStyle(Token.link)
        .frame(minHeight: Phone.target)
        .contentShape(Rectangle())
      }
      .font(Face.mini)
      .padding(.trailing, Scale.sp4)
    }
    .frame(maxWidth: .infinity, alignment: .trailing)
    .padding(.bottom, Scale.sp10)
  }

  var words: some View {
    Text(verbatim: QuotedReply.parse(text)?.plain ?? text)
      .font(Face.body)
      .foregroundStyle(Palette.title)
      .lineSpacing(3)
      .lineLimit(12)
      .padding(.vertical, Scale.sp10)
      .padding(.horizontal, Scale.sp16)
      .background(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).fill(Token.bubble))
      .opacity(0.6)
      .padding(.leading, Scale.sp48 + Scale.sp12)
      .accessibilityLabel("Message, not sent yet: \(text)")
  }
}

/// A quoted passage behind the web's quote bar, always as plain text.
struct QuotedText: View {
  let text: String
  var lines: Int?

  var body: some View {
    Text(verbatim: text).font(Face.small).foregroundStyle(Palette.secondary).lineLimit(lines).fixedSize(horizontal: false, vertical: true)
      .quoteBar()
  }
}

/// "Working for 12s" with no step to open yet. It looks like the fold that takes its place.
struct WorkingLine: View {
  let label: String

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Spinner(name: .sparkle, size: Scale.iconMd)
      Text(label)
    }
    .font(Face.body)
    .foregroundStyle(Palette.secondary)
    .frame(minHeight: 36)
    .accessibilityElement(children: .combine)
    .padding(.bottom, Scale.sp10)
  }
}

/// "Ran 3 commands", which opens to each call the agent made.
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
      Button { moving { isOpen.toggle() } } label: {
        HStack(spacing: Scale.sp6) {
          if isLive { Spinner(name: .sparkle, size: Scale.iconMd) }
          Text(label)
          Image(web: .caretR, size: Scale.iconMd).rotationEffect(.degrees(isOpen ? 90 : 0))
        }
        .font(Face.body)
        .foregroundStyle(Palette.secondary)
        .frame(minHeight: 36)
        .reach(4)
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

  func step(_ row: WorkRow) -> some View {
    HStack(spacing: Scale.sp8) {
      Image(web: Self.icons[row.verb] ?? .sparkle, size: Scale.iconMd)
      Text(verbatim: row.verb).fixedSize()
      if !row.object.isEmpty { Text(verbatim: row.object).font(Face.monoMini).lineLimit(1).truncationMode(.middle) }
      Spacer(minLength: Scale.sp4)
      let shown = row.result.isEmpty && row.isError ? "failed" : row.result
      if !shown.isEmpty { Text(verbatim: shown).font(Face.monoMini).foregroundStyle(row.isError ? Token.red : Palette.secondary).lineLimit(1).frame(maxWidth: 110, alignment: .trailing) }
    }
    .font(Face.mini)
    .foregroundStyle(Palette.secondary)
  }
}

/// An agent's message: paragraphs and lists with inline markdown, headings, quotes, tables, and
/// code in blocks that scroll sideways.
struct Markdown: View {
  let text: String
  /// Set where a code block offers to be copied.
  var copy: (@MainActor (String) -> Void)?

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
    case .paragraph(let p): inline(p).fixedSize(horizontal: false, vertical: true)
    case .heading(let level, let h): inline(h).font(level <= 2 ? Face.heading : Face.body.weight(.semibold)).foregroundStyle(Palette.title).fixedSize(horizontal: false, vertical: true)
    case .listItem(let marker, let item):
      HStack(alignment: .firstTextBaseline, spacing: Scale.sp8) {
        Text(marker).monospacedDigit().foregroundStyle(Palette.secondary).frame(minWidth: Scale.sp16, alignment: .trailing)
        inline(item).fixedSize(horizontal: false, vertical: true)
      }
    case .quote(let q):
      inline(q).foregroundStyle(Palette.secondary).quoteBar()
    case .code(_, let code):
      ScrollView(.horizontal, showsIndicators: false) {
        Text(verbatim: code).font(Face.mono).textSelection(.enabled).padding(Scale.sp14).padding(.trailing, copy == nil ? 0 : Scale.sp32)
      }
        .frame(maxWidth: .infinity, alignment: .leading)
        .codeBox(Scale.r2xl)
        .overlay(alignment: .topTrailing) { if let copy { CopyCode(code: code, copy: copy) } }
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

/// Copies a whole code block, with what runs off the screen. Long lines fade out under it.
private struct CopyCode: View {
  let code: String
  let copy: @MainActor (String) -> Void

  var body: some View {
    CopyButton { copy(code) } label: {
      CopyIcon(isCopied: $0).frame(width: 40, height: 40)
        // The code's ground is see-through, so the page's goes under it.
        .background { RoundedRectangle(cornerRadius: Scale.rXl, style: .continuous).fill(Token.codeBg).background(Palette.content, in: .rect(cornerRadius: Scale.rXl)) }
        .shadow(color: Palette.content.opacity(0.9), radius: 6, x: -6)
        .reach(2, 2)
    }
    .buttonStyle(.plain)
    .padding(Scale.sp2)
    .accessibilityLabel("Copy code")
  }
}
