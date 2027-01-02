import AppKit
import BossClient
import BossCore
import SwiftUI

/// One block of a conversation as the web draws it (features/chat/components/TranscriptBlocks.tsx):
/// the person's message in a bubble, the agent's reply with copy and quote, its calls folded into
/// "Ran 3 commands", and quiet event rows.
struct TranscriptBlockView: View {
  let block: TranscriptBlock
  /// The fold still running, which reads "Working for".
  let isLive: Bool
  let now: Date
  /// The files a message of the person's went with.
  var files: [ShownFile] = []
  /// In an opened box of messages between agents, where a reply has no actions.
  var isInside = false
  /// A jump just went to it.
  var isFound = false
  let quote: (String) -> Void

  var body: some View {
    switch block {
    case .user(_, let text): UserBubble(text: text, files: files, isFound: isFound)
    case .prose(_, let text, let isComment): AgentReply(text: text, isComment: isComment || isInside, quote: quote)
    case .work(_, let rows, let startedAt):
      WorkFold(rows: rows, label: isLive ? TranscriptFolding.workingLabel(since: startedAt, now: now) : TranscriptFolding.stepsLabel(rows), isLive: isLive)
    case .event(_, let source, let actor, let text, let url, let at): EventRow(source: source, actor: actor, text: text, url: url, at: at, now: now)
    case .handover(_, let handover, let at): HandoverCard(handover: handover, at: at, now: now)
    case .sent(_, let messages): AgentLines(messages: messages, now: now, isInside: isInside)
    case .agents(_, let turns, let startedAt, let endedAt): AgentsBox(turns: turns, startedAt: startedAt, endedAt: endedAt, now: now)
    }
  }
}

/// `.chat-umsg`: the person's words on the bubble fill, at the right, at most three quarters of
/// the column wide. A reply to a review page shows as its quotes and replies, never its tags.
struct UserBubble: View {
  let text: String
  var files: [ShownFile] = []
  /// The space under it, before the next turn.
  var gap: CGFloat = Scale.sp24
  /// A jump just went to it, which a short ring says.
  var isFound = false
  @State var isExpanded = false

  /// A message this long folds to `foldedLines` lines until the reader opens it. The transcript's
  /// rows are laid out as they scroll into view and the rest measured by estimate; a few rows
  /// thousands of lines tall among one-line replies throw that estimate out, and the page grows
  /// tenfold under the reader's scrolling. The web, laying all its rows out at once, has no such limit.
  static let foldedLines = 24
  var isLong: Bool { text.utf8.count > 4_000 || text.utf8.lazy.filter { $0 == UInt8(ascii: "\n") }.count >= 40 }

  var body: some View {
    VStack(alignment: .trailing, spacing: Scale.sp6) {
      if !text.isEmpty { words }
      if !files.isEmpty { TrailingFraction(fraction: 0.75) { SentFilesView(files: files) } }
    }
    .padding(.bottom, gap)
  }

  var words: some View {
    TrailingFraction(fraction: 0.75) {
      Group {
        if let quoted = QuotedReply.parse(text) {
          QuotedBody(reply: quoted)
        } else {
          VStack(alignment: .leading, spacing: Scale.sp6) {
            Text(verbatim: text)
              .lineSpacing(Metrics.chatLineSpacing)
              .lineLimit(isLong && !isExpanded ? Self.foldedLines : nil)
            if isLong {
              Button(isExpanded ? "Show less" : "Show all") { isExpanded.toggle() }
                .buttonStyle(.plain)
                .font(.system(size: Scale.fsMini))
                .foregroundStyle(Token.link)
                .linkCursor()
            }
          }
        }
      }
      .foregroundStyle(Palette.body)
      .textSelection(.enabled)
      .padding(.vertical, Scale.sp8)
      .padding(.horizontal, Scale.sp12)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.bubble))
      .overlay(RoundedRectangle(cornerRadius: Scale.rControl).inset(by: -1).stroke(Token.accent, lineWidth: 2).opacity(isFound ? 1 : 0))
    }
  }
}

/// `.chat-quoted`: each quote quiet above its reply, then the other comments. A quote keeps two
/// lines behind Linear's 4pt rounded bar. The quotes came from an untrusted page, so they are
/// only ever text.
struct QuotedBody: View {
  let reply: QuotedReply

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      ForEach(Array(reply.items.enumerated()), id: \.offset) { _, item in
        VStack(alignment: .leading, spacing: Scale.sp4) {
          Text(verbatim: item.quote)
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .lineSpacing(Metrics.quoteLineSpacing)
            .lineLimit(2)
            // Left to the bubble's layout, the quote measures one line.
            .fixedSize(horizontal: false, vertical: true)
            // The web's line box: half the added leading above the first line and below the last.
            .padding(.vertical, Metrics.quoteLineSpacing / 2)
            .padding(.leading, Scale.sp16)
            .overlay(alignment: .leading) {
              RoundedRectangle(cornerRadius: Scale.r2xs).fill(Token.quoteBar).frame(width: Scale.sp4).padding(.vertical, Scale.sp2)
            }
          if !item.reply.isEmpty { Text(verbatim: item.reply).lineSpacing(Metrics.chatLineSpacing) }
        }
      }
      if !reply.comments.isEmpty { Text(verbatim: reply.comments).lineSpacing(Metrics.chatLineSpacing) }
    }
  }
}

/// Takes the width it is offered and sets its one subview at the trailing edge, at most `fraction`
/// of that width wide (CSS `max-width: 75%` in a right-aligned column).
struct TrailingFraction: Layout {
  let fraction: CGFloat

  func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
    guard let child = subviews.first else { return .zero }
    let size = child.sizeThatFits(ProposedViewSize(width: proposal.width.map { $0 * fraction }, height: nil))
    return CGSize(width: proposal.width ?? size.width, height: size.height)
  }

  func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
    guard let child = subviews.first else { return }
    let size = child.sizeThatFits(ProposedViewSize(width: bounds.width * fraction, height: nil))
    child.place(at: CGPoint(x: bounds.maxX, y: bounds.minY), anchor: .topTrailing, proposal: ProposedViewSize(size))
  }
}

/// `.chat-amsg`: the agent's reply, then Copy and Quote in reply under it. What it says while at work
/// has neither.
struct AgentReply: View {
  let text: String
  var isComment = false
  let quote: (String) -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      MarkdownText(text: text)
      if !isComment {
        HStack(spacing: Scale.sp2) {
          CopyAction(words: text)
          ReplyAction(icon: .sendback, label: "Quote in reply") { quote(text) }
        }
        .padding(.leading, 3.5)
      }
    }
    .padding(.horizontal, Scale.sp10)
    .padding(.bottom, isComment ? Scale.sp16 : 22)
  }
}

struct ReplyAction: View {
  let icon: WebIconName
  let label: String
  /// Its own colour, where it says more than the pointer does.
  var ink: Color?
  let action: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: action) {
      Image(web: icon, size: Scale.iconMd)
        .foregroundStyle(ink ?? (isHovered ? Token.text : Token.chatText4))
        .frame(width: Scale.hCtlSm, height: Scale.hCtlSm)
        .background(Capsule().fill(isHovered ? Token.actHover : .clear))
        .contentShape(Capsule())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .help(label)
    .accessibilityLabel(label)
  }
}

/// `.chat-worked`: "Ran 3 commands ▸", the calls between two things the agent said, folded until opened, then each call with
/// the web's icon for its verb behind a rule.
struct WorkFold: View {
  let rows: [WorkRow]
  let label: String
  let isLive: Bool
  @State var isOpen = false

  static let icons: [String: WebIconName] = [
    "Read": .eye, "Edited": .pencil, "Wrote": .pencil, "Added": .pencil, "Deleted": .pencil, "Searched": .search,
    "Listed": .search, "Ran": .terminal, "Fetched": .ext, "Called": .ext,
  ]

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Button { isOpen.toggle() } label: {
        HStack(spacing: Scale.sp3) {
          if isLive { SpinningIcon(name: .sparkle, size: Scale.iconSm, color: Token.chatText3).padding(Scale.sp3) }
          Text(label)
          Image(web: .caretR, size: Scale.iconSm).rotationEffect(.degrees(isOpen ? 90 : 0)).padding(Scale.sp3)
        }
        .font(.system(size: Scale.fsRegular))
        .foregroundStyle(Token.chatText3)
        .padding(.vertical, Scale.sp2)
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
      .padding(.bottom, isOpen ? Scale.sp12 : Scale.sp16)
      if isOpen {
        VStack(alignment: .leading, spacing: 0) {
          ForEach(Array(rows.enumerated()), id: \.offset) { _, row in step(row) }
        }
        .padding(.leading, Scale.sp12)
        .overlay(alignment: .leading) { Rectangle().fill(Token.border2).frame(width: 1) }
        .padding(.leading, Scale.sp10)
        .padding(.bottom, Scale.sp16)
      }
    }
  }

  func step(_ row: WorkRow) -> some View {
    HStack(spacing: Scale.sp8) {
      Image(web: Self.icons[row.verb] ?? .sparkle, size: Scale.iconLg)
      HStack(spacing: Scale.sp4) {
        Text(verbatim: row.verb)
        if !row.object.isEmpty { Text(verbatim: row.object).font(.system(size: Scale.fsMini, design: .monospaced)) }
      }
      .lineLimit(1)
      .truncationMode(.tail)
      Spacer(minLength: Scale.sp8)
      let shown = row.result.isEmpty && row.isError ? "failed" : row.result
      if !shown.isEmpty {
        Text(verbatim: shown)
          .font(.system(size: Scale.fsMicro, design: .monospaced))
          .foregroundStyle(row.isError ? Token.red : Palette.secondary)
          .lineLimit(1)
      }
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.secondary)
    .frame(minHeight: Scale.hCtlSm)
  }
}

/// `.chat-act`: who did what, as a link when it names a page, a rule, and when.
struct EventRow: View {
  let source: String
  let actor: String
  let text: String
  let url: String
  let at: Date?
  let now: Date

  var icon: WebIconName { ["github": .pr, "automation": .clock, "bossanova": .bolt][source] ?? .sparkle }

  var body: some View {
    HStack(spacing: Scale.sp8) {
      Image(web: icon, size: Scale.iconMd)
      // The words take the row before the rule does, as `.chat-act-ln` only fills what is left.
      words.layoutPriority(1)
      Rectangle().fill(Token.border2).frame(height: 1).frame(minWidth: Scale.sp12)
      if let at { Text(TranscriptFolding.rowTime(at, now: now)).fixedSize() }
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.secondary)
    .padding(.leading, Scale.sp10)
    .padding(.bottom, Scale.sp18)
  }

  @ViewBuilder var words: some View {
    let line = Text(verbatim: actor).fontWeight(.medium).foregroundStyle(Palette.body) + Text(verbatim: " \(text)")
    if let link = URL(string: url), ["http", "https"].contains(link.scheme?.lowercased() ?? "") {
      Button { NSWorkspace.shared.open(link) } label: { line.multilineTextAlignment(.leading) }.buttonStyle(.plain)
    } else {
      line
    }
  }
}
