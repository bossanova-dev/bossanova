import AppKit
import BossCore
import Sharing
import SwiftUI

/// What the session's other chats ask, on one line over the reply box (OtherChatAsk.tsx). Answer
/// unfolds a task's card there, and the ones after it, one by one; any other question is answered in
/// its own chat.
struct OtherChatAsk: View {
  let session: Session
  /// The chat shown, whose own question is not another chat's.
  let shownChatID: String
  let model: AppModel
  @SharedReader var chats: ChatList
  /// The task the person opened; the ones after it open by themselves.
  @State var pressedID: String?

  init(session: Session, shownChatID: String, model: AppModel) {
    self.session = session
    self.shownChatID = shownChatID
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  func name(_ id: String) -> String? { chats.labels(sessionTitle: session.title)[id] }

  var body: some View {
    let asks = session.asks(beside: shownChatID, in: chats.chats)
    if let ask = asks.first {
      let from = name(ask.chatID)
      if let task = ask.task, model.answeringInChatID == shownChatID {
        card(task, from: from ?? "the chat", more: asks.count - 1).id(task.id)
      } else {
        OtherAskLine(from: from ?? "A chat", words: ask.words, more: asks.count - 1) {
          if let task = ask.task { unfold(task) } else { model.selectedChatID = ask.chatID }
        }
      }
    }
  }

  func card(_ task: HumanTask, from: String, more: Int) -> some View {
    TaskDock(
      task: task, session: session, model: model,
      head: Text("\(Text(from).foregroundStyle(Palette.body).fontWeight(.medium)) asks\(more > 0 ? " · \(more) more" : "")"),
      askedBy: from, hasDigits: true, later: fold, isNext: task.id != pressedID)
  }

  /// The card's keys work while no field has the keyboard, so the reply box gives it up. What is
  /// typed is then the card's, though the person had left the box for the shortcuts.
  func unfold(_ task: HumanTask) {
    NSApp?.keyWindow?.makeFirstResponder(nil)
    model.hasLeftReply = false
    pressedID = task.id
    model.answeringInChatID = shownChatID
  }

  func fold() {
    model.answeringInChatID = nil
    model.replyFocusRequest += 1
  }
}

/// The line itself: who asks, what, how many more, and Answer.
struct OtherAskLine: View {
  let from: String
  let words: String
  let more: Int
  let answer: () -> Void
  @State var isHovered = false
  @State var isNarrow = false

  var body: some View {
    Button(action: answer) {
      HStack(spacing: Scale.sp8) {
        StatusGlyph(kind: .answer)
        Text(from).foregroundStyle(Palette.secondary).lineLimit(1).frame(maxWidth: 180).fixedSize()
        Text(words).fontWeight(.medium).foregroundStyle(Token.text).lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
        if more > 0, !isNarrow { Text("\(more) more").font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).fixedSize() }
        Text("Answer")
          .font(.system(size: Scale.fsSmall, weight: .medium))
          .foregroundStyle(Token.onAccent)
          .padding(.horizontal, Scale.sp12)
          .frame(height: Scale.hCtl)
          .background(RoundedRectangle(cornerRadius: Scale.hCtl / 2 - 1).fill(isHovered ? Token.accentHover : Token.accent))
          .fixedSize()
      }
      .font(.system(size: Scale.fs14))
      .padding(.leading, Scale.sp14)
      .padding(.trailing, Scale.sp8)
      .frame(minHeight: Scale.hRow)
      .answerGround(isLit: isHovered)
      .contentShape(RoundedRectangle(cornerRadius: Scale.rGroup))
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .onGeometryChange(for: Bool.self) { $0.size.width < 480 } action: { isNarrow = $0 }
    .help(words)
    .accessibilityLabel("\(from) asks: \(words)")
    .accessibilityHint("Answer")
  }
}
