import BossClient
import BossCore
import SwiftUI

extension EnvironmentValues {
  /// Whether a question draws its own box. On a Catch up card it does not: the card is the box.
  @Entry var isAnswerBoxed = true
}

extension View {
  /// The box around a question over a reply box (HumanTaskPane.css, QuestionDock.css `.chat-qbox`): a
  /// card under the accent's hairline.
  func answerBox() -> some View { modifier(AnswerBox()) }
}

private struct AnswerBox: ViewModifier {
  @Environment(\.isAnswerBoxed) var isBoxed

  func body(content: Content) -> some View {
    if isBoxed {
      content
        .padding(.top, Scale.sp12)
        .padding(.bottom, Scale.sp16)
        .padding(.horizontal, Scale.sp16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .answerGround()
    } else {
      content.frame(maxWidth: .infinity, alignment: .leading)
    }
  }
}

extension View {
  func answerGround(isLit: Bool = false) -> some View {
    background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(isLit ? Token.cardHover : Token.card))
      .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.border2, lineWidth: 1))
      .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.accent.opacity(0.4), lineWidth: 1))
  }
}

/// The answers a question offers, each on a line of its own; two short ones share one.
struct AnswerOptions: View {
  let options: [String]
  /// How many of them a digit picks, each with its digit shown.
  var digits = 0
  /// The one a digit in the reply box names, until Return sends it.
  var armed: Int?
  let pick: (Int) -> Void
  @Environment(\.isAnswerBoxed) var isBoxed

  var body: some View {
    if options.count == 2, isBoxed {
      ViewThatFits(in: .horizontal) {
        HStack(alignment: .top, spacing: Scale.sp6) { buttons.frame(minWidth: 160) }
        VStack(spacing: Scale.sp6) { buttons }
      }
    } else {
      VStack(spacing: Scale.sp6) { buttons }
    }
  }

  var buttons: some View {
    ForEach(Array(options.enumerated()), id: \.offset) { i, option in
      Button { pick(i) } label: {
        if i < digits { DigitChip(key: armed == i ? "↩" : "\(i + 1)") }
        Text(option)
        Spacer(minLength: 0)
      }
      .buttonStyle(AnswerOptionStyle(isArmed: armed == i))
    }
  }
}

private struct AnswerOptionStyle: ButtonStyle {
  let isArmed: Bool
  func makeBody(configuration: Configuration) -> some View { AnswerOptionBody(configuration: configuration, isArmed: isArmed) }
}

private struct AnswerOptionBody: View {
  let configuration: ButtonStyleConfiguration
  let isArmed: Bool
  @Environment(\.isEnabled) var isEnabled
  @Environment(\.isAnswerBoxed) var isBoxed
  @State var isHovered = false

  var body: some View {
    let isLit = isEnabled && (isHovered || configuration.isPressed)
    let shape = RoundedRectangle(cornerRadius: Scale.rControl)
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp8) { configuration.label }
      .font(.system(size: Scale.fs14, weight: .medium))
      .foregroundStyle(Token.text)
      .multilineTextAlignment(.leading)
      .padding(.horizontal, Scale.sp12)
      .padding(.vertical, Scale.sp6)
      .frame(maxWidth: .infinity, minHeight: isBoxed ? Scale.hCtlLg : Scale.hCtlXl, alignment: .leading)
      .background(shape.fill(isLit ? Token.hover : Token.btn))
      .overlay(shape.strokeBorder(isArmed ? Token.accent : isLit ? Token.accent.opacity(0.55) : Token.chipBorder, lineWidth: isArmed ? 1.5 : 1))
      .contentShape(shape)
      .modifier(Pressed(isPressed: configuration.isPressed))
      .onHover { isHovered = $0 }
  }
}

/// The key that picks an answer, on its button.
struct DigitChip: View {
  let key: String

  var body: some View {
    Text(verbatim: key)
      .font(.system(size: Scale.fsMicro))
      .monospacedDigit()
      .foregroundStyle(Palette.secondary)
      .frame(minWidth: Scale.sp18)
      .overlay(RoundedRectangle(cornerRadius: Scale.rXs).strokeBorder(Token.menuBorder, lineWidth: 1))
      .accessibilityHidden(true)
  }
}

/// The person's own words, with a button to send them once there are some.
struct OwnAnswer: View {
  let prompt: String
  @Binding var words: String
  var isFocused: FocusState<Bool>.Binding
  /// Ready to type in as it appears.
  var takesFocus = false
  let send: (String) -> Void

  var typed: String { words.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    HStack(alignment: .bottom, spacing: Scale.sp6) {
      TextField(prompt, text: $words, prompt: Text(prompt).foregroundStyle(Palette.secondary), axis: .vertical)
        .textFieldStyle(.plain)
        .lineLimit(1...8)
        .font(.system(size: Scale.fs14))
        .foregroundStyle(Token.text)
        .focused(isFocused)
        .onSubmit(submit)
        .onExitCommand { isFocused.wrappedValue = false }
        .padding(.horizontal, Scale.sp12)
        .padding(.vertical, Scale.sp8)
        // What is typed while no field has the keyboard is an answer, not a message to the chat.
        .background { ReplyBoxMark() }
        .overlay(
          RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(isFocused.wrappedValue ? Token.accent : Token.chipBorder, lineWidth: 1))
        .accessibilityLabel("Your answer")
        .task {
          // Asked for before the field is in its window, the focus is dropped.
          for _ in 0..<20 where takesFocus && !isFocused.wrappedValue {
            isFocused.wrappedValue = true
            try? await Task.sleep(for: .milliseconds(50))
          }
        }
      if !typed.isEmpty { Button("Send answer", action: submit).primaryButton(.large) }
    }
  }

  func submit() {
    if !typed.isEmpty { send(String(typed.prefix(HumanTask.maxAnswer))) }
  }
}
