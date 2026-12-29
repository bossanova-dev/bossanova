import BossApp
import BossClient
import BossCore
import SwiftUI

/// A question the agent waits on, over the reply box: who asks, what about, then the answers as
/// full-width buttons a thumb can reach. What it is about scrolls; the answers never leave the card.
struct QuestionCard: View {
  let question: ChatQuestion
  let agent: String
  let canAnswer: Bool
  /// On glass over a chat; a page's own content, as in Catch up, is flat.
  let isFloating: Bool
  /// The keyboard is up for the reply box, which would be left one line tall beside the whole card.
  let isMakingRoom: Bool
  let openTerminal: () -> Void
  /// Sends an answer; false when it did not go, which the banner says.
  let answer: (QuestionAnswer) async -> Bool
  /// What is typed under the choices, kept until the question is answered.
  @Binding var words: String
  /// Set while the card's own field is typed in, when what else is over the chat makes way.
  @Binding var isAnswering: Bool
  @State private var ticked: Set<Int>
  /// Folded to its first line, so the conversation it is about can be read before answering.
  @State private var isFolded = false
  /// The answer on its way, whose button says so.
  @State private var giving: QuestionAnswer?
  /// Counts the answers given, each of them felt.
  @State private var answers = 0
  /// When the agent refuses the request by itself, on this phone's clock.
  @State private var deadline: Date?
  @Environment(\.dynamicTypeSize) private var typeSize
  @FocusState private var isFieldFocused: Bool

  init(
    question: ChatQuestion, agent: String, canAnswer: Bool, words: Binding<String>, isFloating: Bool = true, isMakingRoom: Bool = false, isAnswering: Binding<Bool> = .constant(false), openTerminal: @escaping () -> Void,
    answer: @escaping (QuestionAnswer) async -> Bool
  ) {
    self.isFloating = isFloating
    self.isMakingRoom = isMakingRoom
    self.question = question
    self.agent = agent
    self.canAnswer = canAnswer
    _words = words
    _isAnswering = isAnswering
    self.openTerminal = openTerminal
    self.answer = answer
    _ticked = State(initialValue: Set(question.selectedOptionIndexes))
  }

  var isPickable: Bool { canAnswer && question.isAnswerable && giving == nil }
  /// Words someone typed in the terminal are theirs: shown, never replaced.
  var isTypedElsewhere: Bool { !question.freeText.isEmpty }
  var typed: String { isTypedElsewhere ? "" : words.trimmingCharacters(in: .whitespacesAndNewlines) }
  var caution: QuestionCaution { question.caution }
  var hasSubject: Bool { !question.detail.isEmpty || !caution.text.isEmpty || question.isPlan }
  /// Typing an answer over the keyboard, which leaves less room for what is asked.
  var isTyping: Bool { isFloating && isFieldFocused }
  /// Saying what to change in a plan: the plan stays and its answers make way.
  var isWriting: Bool { question.isPlan && isTyping }
  var heading: String {
    question.isPlan ? "\(agent) has a plan ready" : question.isPermission ? "\(agent) needs your permission" : "\(agent) has a question"
  }
  /// Grok's plan is a message of its own, just over its approval.
  var isPlanInChat: Bool { question.isPlan && question.detail.isEmpty }
  /// Over a detail that is not all here.
  var missingPart: String? {
    guard question.isDetailTruncated, !question.detail.isEmpty else { return nil }
    return question.isPlan ? "Only a part is shown" : "Only the end is shown"
  }

  var body: some View {
    Group {
      if isFloating {
        card.answerGround(.glass)
      } else {
        card
      }
    }
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Question")
    .onChange(of: isFieldFocused) { moving { isAnswering = isFieldFocused } }
    .onDisappear { isAnswering = false }
    .onChange(of: isMakingRoom) { moving { isFolded = isMakingRoom } }
    .onChange(of: caution.secondsLeft, initial: true) { _, left in deadline = left.map { Date(timeIntervalSinceNow: Double($0)) } }
    .sensoryFeedback(.impact(weight: .light), trigger: answers)
  }

  func give(_ a: QuestionAnswer) {
    guard giving == nil else { return }
    answers += 1
    giving = a
    Task {
      // Taken, it stays so until the card goes; the chat's status can be a moment behind.
      if await answer(a) { try? await Task.sleep(for: .seconds(8)) }
      giving = nil
    }
  }

  var card: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      // Alone on its page there is nothing to fold it out of the way of.
      if isFloating || question.isPermission { header }
      if !isFolded {
        // At the largest text sizes the answers alone can fill the card, so there it all scrolls.
        if !isFloating {
          subject
          ask
          own.staysOverKeyboard(isFieldFocused)
        } else if typeSize.isAccessibilitySize {
          ScrollingPart(height: isTyping ? Phone.roomOverField : 420) { VStack(alignment: .leading, spacing: Scale.sp10) { subject; ask } }
          own
        } else {
          if hasSubject { ScrollingPart(height: question.isPlan ? Phone.screenHeight * (isTyping ? 0.17 : 0.34) : isTyping ? Phone.roomOverField / 2 : 220) { subject } }
          if !isWriting { ScrollingPart(height: isTyping ? Phone.roomOverField : 320) { ask } }
          // Under what scrolls, so a long answer is never typed out of sight.
          own
        }
      }
    }
    .padding(.horizontal, isFloating ? Scale.sp16 : 0)
    .padding(.top, isFloating ? Scale.sp10 : 0)
    .padding(.bottom, !isFloating ? 0 : isFolded ? Scale.sp10 : Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  var header: some View {
    Button { moving { isFolded.toggle() } } label: {
      HStack(spacing: Scale.sp6) {
        StatusGlyph(kind: .answer)
        Text(heading)
        Spacer(minLength: 0)
        if isFloating { Image(web: .down, size: Scale.iconLg).rotationEffect(.degrees(isFolded ? 180 : 0)) }
      }
      .font(Face.miniMedium)
      .foregroundStyle(Palette.secondary)
      .frame(minHeight: Scale.sp28)
      .reach(8)
    }
    .buttonStyle(.plain)
    .allowsHitTesting(isFloating)
    .accessibilityValue(!isFloating ? "" : isFolded ? "Collapsed" : "Expanded")
  }

  /// What the answer is about: the agent's own warning, then its plan or the command it wants to run.
  @ViewBuilder var subject: some View {
    if hasSubject {
      VStack(alignment: .leading, spacing: Scale.sp10) {
        if !caution.text.isEmpty { CautionNote(caution.text) }
        if isPlanInChat { Text("The plan is in the chat").font(Face.small).foregroundStyle(Palette.secondary) }
        if !question.detail.isEmpty {
          VStack(alignment: .leading, spacing: 0) {
            if let missingPart {
              Button(action: openTerminal) {
                HStack(spacing: Scale.sp6) {
                  Text(missingPart).foregroundStyle(Palette.secondary)
                  Spacer(minLength: Scale.sp8)
                  Text("Read it all").foregroundStyle(Token.link)
                }
                .font(Face.miniMedium)
                .padding(.horizontal, Scale.sp12)
                .frame(minHeight: Phone.target)
                .contentShape(Rectangle())
              }
              .buttonStyle(.plain)
              .accessibilityHint("Opens the terminal")
            }
            detail
              .frame(maxWidth: .infinity, alignment: .leading)
              .padding([.horizontal, .bottom], Scale.sp12)
              .padding(.top, missingPart == nil ? Scale.sp12 : 0)
          }
          .codeBox()
        }
      }
    }
  }

  /// A plan reads as the agent's prose; a command or a change as it is.
  @ViewBuilder var detail: some View {
    if question.isPlan {
      Markdown(text: question.detail)
    } else {
      Text(verbatim: question.detail).font(Face.monoMini).foregroundStyle(Palette.body).textSelection(.enabled)
    }
  }

  var ask: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if !question.title.isEmpty, !question.isPlan {
        Text(question.title).font(question.isTitleALabel ? Face.smallMedium : isFloating ? Face.heading : .title2.weight(.semibold))
          .foregroundStyle(question.isTitleALabel ? Palette.secondary : Palette.title)
          .padding(.bottom, question.isTitleALabel ? -Scale.sp6 : 0)
      }
      if !question.text.isEmpty, !isWriting { Text(LocalizedStringKey(question.text)).font(question.isPermission ? Face.body : isFloating ? Face.heading : .title2.weight(.semibold)).foregroundStyle(Palette.title) }
      if question.isMultiSelect { choices } else { options }
      if let deadline { TimeLeft(deadline: deadline, agent: agent) }
      if canAnswer, !question.isAnswerable {
        Button("\(agent) asked in its terminal menu. Open the terminal to answer.", action: openTerminal)
          .font(Face.small).foregroundStyle(Token.link).multilineTextAlignment(.leading)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  /// Two short answers, as Yes and No, sit side by side.
  var isPair: Bool { question.options.count == 2 && question.options.allSatisfy { $0.count <= 10 } && !typeSize.isAccessibilitySize }

  @ViewBuilder var options: some View {
    VStack(spacing: Scale.sp8) {
      let row = isPair ? AnyLayout(HStackLayout(spacing: Scale.sp8)) : AnyLayout(VStackLayout(spacing: Scale.sp8))
      if !isWriting {
        row {
          ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
            Button { give(.option(i)) } label: {
              HStack(spacing: Scale.sp8) {
                Text(option)
                Spacer(minLength: 0)
                if giving == .option(i) { ProgressView().accessibilityLabel("Sending") }
              }
            }
            .buttonStyle(.answer)
            .disabled(!isPickable)
          }
        }
      }
    }
  }

  /// The person's own words, and Submit where several answers can be ticked.
  @ViewBuilder var own: some View {
    if question.isMultiSelect {
      VStack(spacing: Scale.sp8) {
        if question.hasFreeText { field }
        Button(giving == nil ? "Submit" : "Sending…") { give(.choices(ticked.sorted(), text: typed)) }
          .buttonStyle(.widePrimary)
          .disabled(ticked.isEmpty && typed.isEmpty)
      }
      .disabled(!isPickable)
    } else if question.hasFreeText {
      HStack(alignment: .bottom, spacing: Scale.sp8) {
        field
        if !typed.isEmpty {
          Button("Send") { give(.text(typed)) }.buttonStyle(.pillPrimary).frame(minHeight: 50).disabled(!isPickable).accessibilityLabel("Send answer")
        }
      }
    }
  }

  @ViewBuilder var choices: some View {
    VStack(spacing: Scale.sp4) {
      ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
        Button { if ticked.remove(i) == nil { ticked.insert(i) } } label: {
          HStack(spacing: Scale.sp10) {
            RoundedRectangle(cornerRadius: Scale.rSm).strokeBorder(ticked.contains(i) ? Token.accent : Token.cbBorder, lineWidth: 1.5)
              .background(RoundedRectangle(cornerRadius: Scale.rSm).fill(ticked.contains(i) ? Token.accent : .clear))
              .overlay { if ticked.contains(i) { Image(web: .check, size: Scale.iconMd).foregroundStyle(Token.onAccent) } }
              .frame(width: 22, height: 22)
            Text(option).font(Face.body).foregroundStyle(Palette.title).multilineTextAlignment(.leading)
            Spacer(minLength: 0)
          }
          .frame(minHeight: Phone.target)
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(ticked.contains(i) ? .isSelected : [])
      }
    }
    .disabled(!isPickable)
  }

  var field: some View {
    TextField(question.isPlan ? "Say what to change" : "Type something", text: isTypedElsewhere ? .constant(question.freeText) : $words, axis: .vertical)
      .lineLimit(1...(isFloating ? Phone.linesOverKeyboard : 8))
      .focused($isFieldFocused)
      .font(Face.body)
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp12)
      .frame(minHeight: 50)
      .fixedSize(horizontal: false, vertical: true)
      .background(RoundedRectangle(cornerRadius: Scale.sp14, style: .continuous).fill(Token.field))
      .overlay(RoundedRectangle(cornerRadius: Scale.sp14, style: .continuous).strokeBorder(Token.fieldBorder, lineWidth: 1))
      .accessibilityLabel(question.isPlan ? "What to change" : "Your answer")
      .disabled(!isPickable || isTypedElsewhere)
  }
}

/// Something to weigh before answering, which is not an error.
struct CautionNote: View {
  let text: String
  init(_ text: String) { self.text = text }

  var body: some View {
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp6) {
      Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Token.orange)
      Text(text).foregroundStyle(Palette.body).fixedSize(horizontal: false, vertical: true)
    }
    .font(Face.small)
    .accessibilityElement(children: .combine)
  }
}

/// Counts down to the moment the agent refuses its own request.
private struct TimeLeft: View {
  let deadline: Date
  let agent: String

  var body: some View {
    TimelineView(.periodic(from: .now, by: 1)) { at in
      let left = Int(deadline.timeIntervalSince(at.date).rounded(.up))
      Text(left > 0 ? "\(agent) refuses this by itself in \(QuestionCaution.clock(left))" : "\(agent) is refusing this now")
        .monospacedDigit()
        .contentTransition(.numericText(countsDown: true))
    }
    .font(Face.mini)
    .foregroundStyle(Palette.secondary)
    .frame(maxWidth: .infinity)
    .accessibilityElement(children: .combine)
  }
}
