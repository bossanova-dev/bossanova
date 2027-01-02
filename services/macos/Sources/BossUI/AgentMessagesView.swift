import BossApp
import BossCore
import SwiftUI

/// The line that opens and closes something other agents wrote: a caret, what it is, and when.
private struct AgentRow<Words: View>: View {
  let isOpen: Bool
  /// What VoiceOver reads, with the time and the last words after it.
  let label: String
  let at: String
  var last = ""
  var isBoxed = false
  let toggle: () -> Void
  @ViewBuilder let words: Words
  @Environment(\.rowResizing) private var resizing
  @State private var isHovered = false

  var body: some View {
    Button {
      // Only a box reads what it holds.
      resizing?.willResize(isReading: isBoxed && !isOpen)
      toggle()
    } label: {
      VStack(alignment: .leading, spacing: Scale.sp2) {
        HStack(spacing: Scale.sp8) {
          Image(web: .caretR, size: Scale.iconSm).rotationEffect(.degrees(isOpen ? 90 : 0))
          words.frame(maxWidth: .infinity, alignment: .leading)
          Text(at).font(.system(size: Scale.fsMini)).foregroundStyle(Token.chatText3).fixedSize()
        }
        if !last.isEmpty {
          Text(verbatim: last).foregroundStyle(Token.chatText3).padding(.leading, Scale.iconSm + Scale.sp8)
        }
      }
      .lineLimit(1)
      .font(.system(size: Scale.fsRegular))
      .foregroundStyle(isBoxed ? Palette.secondary : Token.chatText3)
      .padding(.vertical, isBoxed ? Scale.sp10 : Scale.sp4)
      .padding(.horizontal, isBoxed ? Scale.sp14 : Scale.sp6)
      .background(RoundedRectangle(cornerRadius: isBoxed ? Scale.rGroup : Scale.rControl).fill(isHovered ? Token.hover : .clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .accessibilityLabel(label)
    .accessibilityValue([at, last, isOpen ? "Expanded" : "Collapsed"].filter { !$0.isEmpty }.joined(separator: ", "))
  }
}

/// A message from another agent: one quiet line, and its whole text once opened.
struct AgentLine: View {
  let message: AgentMessage
  let now: Date
  var onOpen: () -> Void = {}
  @State private var isOpen = false

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      AgentRow(isOpen: isOpen, label: "\(message.from): \(message.text.prefix(400))", at: message.at.map { TranscriptFolding.rowTime($0, now: now) } ?? "") {
        isOpen.toggle()
        onOpen()
      } words: {
        // One text, so that a long name leaves the words their room.
        Text(verbatim: message.from).fontWeight(.medium).foregroundStyle(Palette.secondary)
          + Text(verbatim: isOpen ? "" : "  \(message.text.prefix(400).replacing("\n", with: " "))")
      }
      if isOpen {
        MarkdownText(text: message.text)
          .padding(.vertical, Scale.sp10)
          .padding(.horizontal, Scale.sp14)
          .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.border2, lineWidth: 1))
          .padding(.top, Scale.sp4)
          .padding(.bottom, Scale.sp10)
          .padding(.leading, Scale.sp24)
      }
    }
  }
}

/// What agents sent while the chat's agent was at work: a line each, or one for many.
struct AgentLines: View {
  let messages: [AgentMessage]
  let now: Date
  /// In an opened box, which is already the place to read each.
  var isInside = false
  @State private var isOpen = false
  /// A line the reader opened stays as it is when more come.
  @State private var isKept = false

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      if isInside || isKept || messages.count < AgentMessage.many {
        lines { isKept = true }
      } else {
        AgentRow(isOpen: isOpen, label: AgentMessage.label(messages), at: TranscriptFolding.timeRange(messages.first?.at, messages.last?.at, now: now)) {
          isOpen.toggle()
        } words: {
          Text(AgentMessage.label(messages))
        }
        if isOpen { VStack(alignment: .leading, spacing: 0) { lines {} }.padding(.leading, Scale.sp16) }
      }
    }
    .padding(.bottom, Scale.sp14)
  }

  func lines(onOpen: @escaping () -> Void) -> some View {
    ForEach(Array(messages.enumerated()), id: \.offset) { AgentLine(message: $1, now: now, onOpen: onOpen) }
  }
}

/// A stretch between agents as one closed box: how many messages, when, and what the chat's agent
/// said last.
struct AgentsBox: View {
  let turns: AgentTurns
  let startedAt: Date?
  let endedAt: Date?
  let now: Date
  @State private var isOpen = false

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      AgentRow(
        isOpen: isOpen, label: AgentTurns.label(messages: turns.messageCount, senders: turns.senderCount),
        at: TranscriptFolding.timeRange(startedAt, endedAt, now: now), last: isOpen ? "" : turns.lastText, isBoxed: true
      ) {
        isOpen.toggle()
      } words: {
        Text(AgentTurns.label(messages: turns.messageCount, senders: turns.senderCount))
      }
      if isOpen {
        Rectangle().fill(Token.border2).frame(height: 1)
        AgentsInsideView(turns: turns, now: now)
      }
    }
    .background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(Token.card))
    .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.border2, lineWidth: 1))
    .padding(.bottom, Scale.sp24)
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Messages between agents")
  }
}

private struct AgentsInsideView: View {
  let turns: AgentTurns
  let now: Date
  @Environment(\.readAgentTurns) private var reader
  @Environment(\.rowResizing) private var resizing
  @State private var inside = AgentTurnsInside()

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      if let error = inside.error {
        HStack(spacing: Scale.sp6) {
          Text(error)
          Button("Try again") { read() }.buttonStyle(.plain).foregroundStyle(Token.link).linkCursor()
        }
        .quietLine()
      } else if inside.blocks == nil {
        Text("Loading the messages…").quietLine()
      }
      if inside.hasEarlier {
        Button("Show earlier messages") { inside.showEarlier() }.buttonStyle(.plain).foregroundStyle(Token.link).linkCursor().quietLine()
      } else if inside.isCut {
        Text("Earlier messages are not shown here.").quietLine()
      }
      ForEach(inside.shown) { TranscriptBlockView(block: $0, isLive: false, now: now, isInside: true) { _ in } }
    }
    .padding([.horizontal, .top], Scale.sp14)
    // Not a task of the view's: one that grows faster than it is read would never show.
    .onChange(of: turns, initial: true) { read() }
  }

  func read() {
    Task {
      await inside.read(turns.id, with: reader)
      resizing?.didRead()
    }
  }
}

private extension View {
  func quietLine() -> some View { font(.system(size: Scale.fsRegular)).foregroundStyle(Token.chatText3).padding(.bottom, Scale.sp14) }
}

/// To the person's message before the one on screen, and to their next.
struct JumpButtons: View {
  /// The room under the chat's last line, so that they cover nothing there.
  static let room = Scale.hCtlLg + Scale.sp6

  let jump: (_ isNext: Bool) -> Void

  var body: some View {
    HStack(spacing: Scale.sp6) {
      button("Your message before this one", isNext: false)
      button("Your next message", isNext: true)
    }
    .padding(.horizontal, Scale.sp16)
    .padding(.bottom, Scale.sp12)
  }

  func button(_ label: String, isNext: Bool) -> some View {
    Button { jump(isNext) } label: {
      Image(web: .up, size: Scale.iconLg)
        .rotationEffect(.degrees(isNext ? 180 : 0))
        .foregroundStyle(Palette.secondary)
        .frame(width: Scale.hCtlLg, height: Scale.hCtlLg)
        .background(Circle().fill(Token.menu).shadow(color: Palette.cardShadow, radius: 4, y: 1))
        .overlay(Circle().strokeBorder(Token.menuBorder, lineWidth: 1))
        .contentShape(Circle())
    }
    .buttonStyle(.plain)
    .help(label)
    .accessibilityLabel(label)
  }
}
