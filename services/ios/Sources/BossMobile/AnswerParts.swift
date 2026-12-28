import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// Where a question stands: on glass over a chat, in a box of its own on a page, or straight on a
/// page that is all about it, as in Catch up.
enum AnswerGround { case glass, box, page }

extension View {
  /// The question's ground, under the accent's hairline wherever it has an edge.
  @ViewBuilder func answerGround(_ ground: AnswerGround) -> some View {
    switch ground {
    case .glass:
      glassEffect(.regular, in: .rect(cornerRadius: 26))
        .overlay(RoundedRectangle(cornerRadius: 26, style: .continuous).strokeBorder(Token.accent.opacity(0.4), lineWidth: 1))
    case .box:
      background(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).fill(Token.card))
        .overlay(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).strokeBorder(Token.accent.opacity(0.4), lineWidth: 1))
    case .page: self
    }
  }
}

/// One of a question's answers: the width of the card, its words from the left.
struct AnswerButton: ButtonStyle {
  @Environment(\.isEnabled) private var isEnabled

  func makeBody(configuration: Configuration) -> some View {
    let shape = RoundedRectangle(cornerRadius: Scale.sp14, style: .continuous)
    configuration.label
      .font(Face.bodyMedium)
      .foregroundStyle(Palette.title)
      .multilineTextAlignment(.leading)
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp10)
      .frame(maxWidth: .infinity, minHeight: 50, alignment: .leading)
      .background(shape.fill(configuration.isPressed ? Token.hover : Token.btn))
      .overlay(shape.strokeBorder(configuration.isPressed ? Token.accent : Token.chipBorder, lineWidth: 1))
      .contentShape(shape)
      .opacity(isEnabled ? 1 : 0.6)
      .animation(.snappy(duration: 0.15), value: configuration.isPressed)
  }
}

extension ButtonStyle where Self == AnswerButton {
  static var answer: AnswerButton { AnswerButton() }
}

/// The person's own words, with a button to send them once there are some.
struct OwnAnswer: View {
  let prompt: String
  @Binding var words: String
  var isFocused: FocusState<Bool>.Binding
  let send: (String) -> Void

  var typed: String { words.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    HStack(alignment: .bottom, spacing: Scale.sp8) {
      TextField(prompt, text: $words, axis: .vertical)
        .font(Face.body)
        .lineLimit(1...8)
        .focused(isFocused)
        .padding(.horizontal, Scale.sp16)
        .padding(.vertical, Scale.sp12)
        .frame(minHeight: 50)
        .background(RoundedRectangle(cornerRadius: Scale.sp14, style: .continuous).fill(Token.field))
        .overlay(
          RoundedRectangle(cornerRadius: Scale.sp14, style: .continuous)
            .strokeBorder(isFocused.wrappedValue ? Token.accent : Token.fieldBorder, lineWidth: 1))
        .accessibilityLabel("Your answer")
      if !typed.isEmpty {
        Button("Send") { send(String(typed.prefix(HumanTask.maxAnswer))) }.buttonStyle(.pillPrimary)
          .frame(minHeight: 50)
          .accessibilityLabel("Send answer")
      }
    }
    .animation(.snappy(duration: 0.2), value: typed.isEmpty)
  }
}

/// What the session's other chats ask, on one line over the reply box. A task's card unfolds in its
/// place; any other question is answered in its own chat.
struct OtherChatAsk: View {
  let session: Session
  /// The chat shown, whose own question is not another chat's.
  let shownChatID: String
  let model: AppModel
  @SharedReader var chats: ChatList
  @State private var openID: String?

  init(session: Session, shownChatID: String, model: AppModel) {
    self.session = session
    self.shownChatID = shownChatID
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  var body: some View {
    let asks = session.asks(beside: shownChatID, in: chats.chats)
    if let ask = asks.first {
      let from = chats.labels(sessionTitle: session.title)[ask.chatID]
      if let task = ask.task, task.id == openID {
        TaskCard(
          task: task, session: session, model: model, asker: TaskCard.Asker(name: from ?? "A chat", more: asks.count - 1),
          later: { moving { openID = nil } }
        ).id(task.id)
      } else {
        line(ask, from: from ?? "A chat", more: asks.count - 1)
      }
    }
  }

  func line(_ ask: ChatAsk, from: String, more: Int) -> some View {
    Button {
      if let task = ask.task { moving { openID = task.id } } else { model.go(.chat(ask.chatID)) }
    } label: {
      HStack(spacing: Scale.sp10) {
        StatusGlyph(kind: .answer)
        VStack(alignment: .leading, spacing: 0) {
          Text("\(from) asks\(more > 0 ? " · \(more) more" : "")").font(Face.mini).foregroundStyle(Palette.secondary)
          Text(ask.words).font(Face.smallMedium).foregroundStyle(Palette.title)
        }
        .lineLimit(1)
        .frame(maxWidth: .infinity, alignment: .leading)
        Text("Answer").font(Face.smallMedium).foregroundStyle(Token.onAccent)
          .padding(.horizontal, Scale.sp14).frame(minHeight: 34)
          .background(Capsule().fill(Token.accent))
          .fixedSize()
      }
      .padding(.leading, Scale.sp16)
      .padding(.trailing, Scale.sp10)
      .frame(minHeight: 54)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .answerGround(.glass)
    .accessibilityElement(children: .combine)
    .accessibilityHint("Answer")
  }
}
