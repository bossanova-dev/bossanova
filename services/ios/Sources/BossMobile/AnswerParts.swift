import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI
import UIKit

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
  /// It grows to this many lines, then scrolls inside itself with the cursor.
  var lines = 8
  let send: (String) -> Void

  var typed: String { words.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    HStack(alignment: .bottom, spacing: Scale.sp8) {
      TextField(prompt, text: $words, axis: .vertical)
        .font(Face.body)
        .lineLimit(1...lines)
        .focused(isFocused)
        .padding(.horizontal, Scale.sp16)
        .padding(.vertical, Scale.sp12)
        .frame(minHeight: 50)
        .fixedSize(horizontal: false, vertical: true)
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
    .staysOverKeyboard(isFocused.wrappedValue)
  }
}

extension Phone {
  /// Over the keyboard, a card's field and what is asked share the room: the field keeps this many
  /// lines, and what is asked scrolls over it in this much of the screen.
  static let linesOverKeyboard = 5
  @MainActor static var roomOverField: CGFloat { screenHeight * 0.17 }
}

/// What a card over the chat asks, as tall as it is up to `height`, where it starts to scroll.
struct ScrollingPart<Content: View>: View {
  let height: CGFloat
  @ViewBuilder let content: Content

  var body: some View {
    UpTo(height: height) {
      ScrollView { content.frame(maxWidth: .infinity, alignment: .leading) }
        .scrollBounceBehavior(.basedOnSize)
        .scrollIndicatorsFlash(onAppear: true)
    }
  }

  /// Less than its height where the screen has less, so the field under it keeps its lines.
  struct UpTo: Layout {
    let height: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
      let whole = subviews.first?.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil)) ?? .zero
      return CGSize(width: whole.width, height: min(whole.height, height, proposal.height ?? .infinity))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
      subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
    }
  }
}

extension View {
  /// Keeps a field on a scrolling page, and the button beside it, over the keyboard as it grows:
  /// the page itself only scrolls to a field when it is first tapped.
  func staysOverKeyboard(_ isTyping: Bool) -> some View { background(FieldFollower(isTyping: isTyping)) }
}

private struct FieldFollower: UIViewRepresentable {
  let isTyping: Bool

  final class Marker: UIView {
    var isTyping = false
    private var height: CGFloat = 0

    override init(frame: CGRect) {
      super.init(frame: frame)
      isUserInteractionEnabled = false
      NotificationCenter.default.addObserver(self, selector: #selector(follow), name: UIResponder.keyboardDidShowNotification, object: nil)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("Made in code only") }

    override func layoutSubviews() {
      super.layoutSubviews()
      guard bounds.height != height else { return }
      height = bounds.height
      // The page learns its new length after this.
      DispatchQueue.main.async { [weak self] in self?.follow() }
    }

    @objc private func follow() {
      guard isTyping else { return }
      var above = superview
      while let view = above, !(view is UIScrollView) { above = view.superview }
      guard let scroll = above as? UIScrollView else { return }
      let hidden = convert(bounds, to: scroll).maxY + Scale.sp12 - (scroll.bounds.maxY - scroll.adjustedContentInset.bottom)
      guard hidden > 0 else { return }
      UIView.animate(withDuration: 0.2) { scroll.contentOffset.y += hidden }
    }
  }

  func makeUIView(context: Context) -> Marker { Marker() }
  func updateUIView(_ marker: Marker, context: Context) { marker.isTyping = isTyping }
}

/// What the session's other chats ask, on one line over the reply box. A task's card unfolds in its
/// place; any other question is answered in its own chat.
struct OtherChatAsk: View {
  let session: Session
  /// The chat shown, whose own question is not another chat's.
  let shownChatID: String
  let model: AppModel
  @Binding var isAnswering: Bool
  @SharedReader var chats: ChatList
  /// The task the person opened; the ones after it open by themselves.
  @State private var pressedID: String?

  init(session: Session, shownChatID: String, model: AppModel, isAnswering: Binding<Bool>) {
    _isAnswering = isAnswering
    self.session = session
    self.shownChatID = shownChatID
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  var body: some View {
    let asks = session.asks(beside: shownChatID, in: chats.chats)
    if let ask = asks.first {
      let from = chats.labels(sessionTitle: session.title)[ask.chatID]
      if let task = ask.task, model.answeringInChatID == shownChatID {
        TaskCard(
          task: task, session: session, model: model, asker: TaskCard.Asker(name: from ?? "A chat", more: asks.count - 1),
          isAnswering: $isAnswering, isNext: task.id != pressedID, later: { moving { model.answeringInChatID = nil } }
        ).id(task.id)
      } else {
        line(ask, from: from ?? "A chat", more: asks.count - 1)
      }
    }
  }

  func unfold(_ task: HumanTask) {
    pressedID = task.id
    moving { model.answeringInChatID = shownChatID }
  }

  func line(_ ask: ChatAsk, from: String, more: Int) -> some View {
    Button {
      if let task = ask.task { unfold(task) } else { model.go(.chat(ask.chatID)) }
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
