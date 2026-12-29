import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// What a chat registered that it needs the person for: its words, the answers it offers, and a
/// field for their own. The answer goes to the chat that asked; Dismiss tells it not to wait.
struct TaskCard: View {
  let task: HumanTask
  let session: Session
  let model: AppModel
  let ground: AnswerGround
  @SharedReader(.organizations) var organizations
  @State private var isClosing = false
  @State private var openedAt = Date.now
  /// Set away from the chat that asked: its name, and the way into it.
  let asker: Asker?
  /// The reply box under it takes the person's own words.
  let isRepliedBelow: Bool
  /// It opened by itself where another was just answered: a second tap on that one is not for it.
  let isNext: Bool
  /// Puts the card away again, leaving the task open.
  let later: (() -> Void)?
  /// Set while the card's own field is typed in, when what else is over the chat makes way.
  @Binding var isAnswering: Bool
  /// Who it can be handed to; empty where nobody else could open it.
  @State private var takers: [OrganizationMember] = []
  /// Folded to its title over a chat, so the conversation it is about can be read first.
  @State private var isFolded: Bool
  /// Counts the answers given, each of them felt.
  @State private var answers = 0
  @FocusState private var isFocused: Bool

  /// A card under a question starts folded: open, the two leave no room for the chat.
  /// So does one over the list of chats, which it would push out of sight.
  init(
    task: HumanTask, session: Session, model: AppModel, ground: AnswerGround = .glass, isUnderQuestion: Bool = false, asker: Asker? = nil,
    isRepliedBelow: Bool = false, isAnswering: Binding<Bool> = .constant(false), isNext: Bool = false, later: (() -> Void)? = nil
  ) {
    self.task = task
    self.session = session
    self.model = model
    self.ground = ground
    self.asker = asker
    self.isRepliedBelow = isRepliedBelow
    self.isNext = isNext
    self.later = later
    _isAnswering = isAnswering
    _isFolded = State(initialValue: isUnderQuestion || ground == .box)
  }

  struct Asker {
    let name: String
    var more = 0
    var open: (() -> Void)?
  }

  var body: some View {
    Group {
      if ground == .glass {
        // The field stays under what scrolls, so a long answer is never typed out of sight.
        VStack(spacing: Scale.sp8) {
          ScrollingPart(height: isFocused ? Phone.roomOverField : hasField ? 340 : 420) { parts }
          if hasField { ownAnswer(lines: Phone.linesOverKeyboard).padding([.horizontal, .bottom], Scale.sp16) }
        }
        .animation(.snappy(duration: 0.25), value: isFocused)
      } else {
        parts
      }
    }
    .answerGround(ground)
    .disabled(isClosing || !model.capabilities.contains(.answerQuestions))
    .safeProseLinks()
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Task")
    .task(id: organization) { takers = await model.taskTakers(in: organization) }
    .sensoryFeedback(.impact(weight: .light), trigger: answers)
    .onChange(of: isFocused) { moving { isAnswering = isFocused } }
    .onDisappear { isAnswering = false }
  }

  var parts: some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      if ground != .page { head }
      if ground == .page || later != nil {
        title
      } else {
        Button { moving { isFolded.toggle() } } label: {
          HStack(alignment: .top, spacing: Scale.sp6) {
            title
            Spacer(minLength: 0)
            Image(web: .down, size: Scale.iconLg).foregroundStyle(Palette.secondary).rotationEffect(.degrees(isFolded ? 180 : 0))
          }
          .frame(minHeight: Scale.sp28)
          .reach(8)
        }
        .buttonStyle(.plain)
        .accessibilityValue(isFolded ? "Collapsed" : "Expanded")
      }
      if let line = session.waitingLine(task) { Text(line).font(Face.small).foregroundStyle(Palette.secondary) }
      if !isFolded { ask }
      if let open = asker?.open, isFolded { AnswerLine(open: open) { moving { isFolded = false } } }
    }
    .padding(ground == .page ? 0 : Scale.sp16)
    .padding(.bottom, ground == .glass && hasField ? -Scale.sp16 : 0)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  /// The person's own words are typed on the card.
  var hasField: Bool { !isRepliedBelow && !isFolded }

  func ownAnswer(lines: Int = 8) -> some View {
    OwnAnswer(
      prompt: task.options.isEmpty ? "Write an answer" : "Or write your own answer", words: model.draft(.task(task.id)), isFocused: $isFocused, lines: lines
    ) { close($0) }
  }

  /// Who asks, and what else can be done with it, quieter than the question under them.
  var head: some View {
    HStack(spacing: Scale.sp14) {
      AskerLine(name: asker?.name, more: asker?.more ?? 0).frame(maxWidth: .infinity, alignment: .leading)
      if !isFolded { acts }
      if let later { Button("Later", action: later).buttonStyle(QuietButton()) }
    }
  }

  @ViewBuilder var acts: some View {
    if !takers.isEmpty {
      Menu("Assign") {
        ForEach(takers) { member in
          Toggle(member.displayName, isOn: Binding(get: { member.userID == session.holderID(task) }, set: { _ in assign(member) }))
        }
      }
      .menuStyle(.button)
      .buttonStyle(QuietButton())
    }
    Button("Dismiss") { close(nil) }.buttonStyle(QuietButton())
  }

  var title: some View {
    Text(task.title).font(ground == .page ? .title2.weight(.semibold) : Face.heading).foregroundStyle(Palette.title).multilineTextAlignment(.leading)
      .fixedSize(horizontal: false, vertical: true)
  }

  @ViewBuilder var ask: some View {
    if !task.body.isEmpty { Markdown(text: task.body).frame(maxWidth: .infinity, alignment: .leading) }
    VStack(spacing: Scale.sp8) {
      ForEach(Array(task.options.enumerated()), id: \.offset) { _, option in
        Button(option) { close(option) }.buttonStyle(.answer)
      }
      if ground != .glass, hasField { ownAnswer() }
    }
    if ground == .page { HStack(spacing: Scale.sp20) { acts }.frame(maxWidth: .infinity) }
  }

  var organization: Organization? { organizations.first { $0.id == session.organizationID } }

  func assign(_ member: OrganizationMember) {
    guard !isClosing else { return }
    Keyboard.close()
    isClosing = true
    Task {
      await model.assignTask(task, of: session, to: member)
      isClosing = false
    }
  }

  func close(_ answer: String?) {
    guard !isClosing, !isNext || -openedAt.timeIntervalSinceNow > 0.5 else { return }
    Keyboard.close()
    isClosing = true
    if answer != nil { answers += 1 }
    Task {
      // Closed, it stays off until the list is read again without it.
      isClosing = await model.closeTask(task, of: session, answer: answer, askedBy: later == nil ? nil : asker?.name)
    }
  }
}

/// What else can be done with a question: small grey words, with a thumb's room around them.
struct QuietButton: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .font(Face.smallMedium)
      .foregroundStyle(configuration.isPressed ? Palette.title : Palette.secondary)
      .fixedSize()
      .reach(12, 6)
  }
}

/// Who asks, over a question; with no name, only that it is one.
struct AskerLine: View {
  let name: String?
  var more = 0

  var body: some View {
    HStack(spacing: Scale.sp6) {
      StatusGlyph(kind: .answer)
      Text(name.map { "\($0) asks" + (more > 0 ? " · \(more) more" : "") } ?? "Question").lineLimit(1)
    }
    .font(Face.smallMedium)
    .foregroundStyle(Palette.secondary)
    .accessibilityElement(children: .combine)
  }
}

/// The way into the chat that asks, and Answer.
struct AnswerLine: View {
  let open: () -> Void
  let answer: () -> Void

  var body: some View {
    HStack(spacing: Scale.sp8) {
      Spacer(minLength: 0)
      Button("Open the chat", action: open).buttonStyle(.pill)
      Button("Answer", action: answer).buttonStyle(.pillPrimary)
    }
  }
}

/// What the session's chats ask the person, at the top of their list: each open task, answered right
/// there, and the agent's own question, answered on its sheet.
struct ChatQuestions: View {
  let session: Session
  let model: AppModel
  let chats: [Chat]
  let labels: [String: String]

  /// The chat whose agent waits on a question of its own.
  var asking: Chat? {
    guard session.attention.kind == .question, session.needs.contains(where: { $0.task == nil }) else { return nil }
    return chats.first { $0.id == session.attention.targetChatID }
  }

  func name(_ id: String) -> String {
    guard let chat = chats.first(where: { $0.id == id }) else { return "A chat" }
    return labels[id] ?? chat.title
  }

  var body: some View {
    if let asking, let ask = session.ask {
      VStack(alignment: .leading, spacing: Scale.sp10) {
        AskerLine(name: name(asking.id))
        Text(ask.reason.unquoted).font(Face.heading).foregroundStyle(Palette.title).fixedSize(horizontal: false, vertical: true)
        AnswerLine { model.go(.chat(asking.id)) } answer: { model.answeringSession = session }
      }
      .padding(Scale.sp16)
      .frame(maxWidth: .infinity, alignment: .leading)
      .answerGround(.box)
      .accessibilityElement(children: .contain)
    }
    ForEach(session.humanTasks.filter(session.isForReader)) { task in
      TaskCard(
        task: task, session: session, model: model, ground: .box,
        asker: TaskCard.Asker(name: name(task.chatID), open: { model.go(.chat(task.chatID)) }))
    }
  }
}

/// A task on its Catch up card, with the way into the conversation it came from.
struct TaskPane: View {
  let task: HumanTask
  let session: Session
  let model: AppModel

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp14) {
      TaskCard(task: task, session: session, model: model, ground: .page)
      OpenChatLink { model.open(sessionID: session.id, tab: .chats, chatID: task.chatID) }
    }
  }
}

/// The way from a card into its conversation.
struct OpenChatLink: View {
  let action: () -> Void

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp6) {
        Image(web: .chat, size: Scale.iconLg)
        Text("Open the chat")
      }
      .font(Face.smallMedium)
      .foregroundStyle(Token.link)
      .frame(maxWidth: .infinity, minHeight: Phone.target)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
  }
}

/// Over the reply box while its chat has a task open: what the words will answer, and a tap to send
/// them as an ordinary message instead.
struct AnswersLine: View {
  let title: String
  @Binding var isOn: Bool

  var body: some View {
    Button { isOn.toggle() } label: {
      HStack(spacing: Scale.sp8) {
        Image(systemName: isOn ? "checkmark.circle.fill" : "circle")
          .font(.system(size: Scale.fs18)).foregroundStyle(isOn ? Token.accent : Palette.secondary)
        Text("Answers: \(title)").font(Face.smallMedium).foregroundStyle(isOn ? Palette.title : Palette.secondary).lineLimit(1)
        Spacer(minLength: 0)
      }
      .padding(.horizontal, Scale.sp14)
      .frame(minHeight: 40)
    }
    .buttonStyle(.plain)
    .glassEffect(.regular.tint(isOn ? Palette.accentSoft : nil).interactive(), in: .capsule)
    .reach(2, 0)
    .sensoryFeedback(.selection, trigger: isOn)
    .accessibilityLabel("Answers: \(title)")
    .accessibilityValue(isOn ? "On" : "Off, sent as an ordinary message")
    .accessibilityAddTraits(.isToggle)
  }
}
