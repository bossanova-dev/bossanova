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
  /// On glass over a chat; a page's own content, as in Catch up, is flat.
  let isFloating: Bool
  @SharedReader(.organizations) var organizations
  @State private var isClosing = false
  /// Set in a session's list of chats: the chat that asked, and the way into it.
  let asker: Asker?
  /// Who it can be handed to; empty where nobody else could open it.
  @State private var takers: [OrganizationMember] = []
  /// Folded to its title over a chat, so the conversation it is about can be read first.
  @State private var isFolded: Bool
  /// Counts the answers given, each of them felt.
  @State private var answers = 0
  @FocusState private var isFocused: Bool

  /// A card under a question starts folded: open, the two leave no room for the chat.
  /// So does one over the list of chats, which it would push out of sight.
  init(task: HumanTask, session: Session, model: AppModel, isFloating: Bool = true, isUnderQuestion: Bool = false, asker: Asker? = nil) {
    self.task = task
    self.session = session
    self.model = model
    self.isFloating = isFloating
    self.asker = asker
    _isFolded = State(initialValue: isUnderQuestion || asker != nil)
  }

  struct Asker {
    let name: String
    let open: () -> Void
  }

  var words: Binding<String> { model.draft(.task(task.id)) }
  var typed: String { words.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    Group {
      if isFloating {
        ViewThatFits(in: .vertical) {
          parts
          ScrollView { parts }
        }
        .frame(maxHeight: 420)
        .fixedSize(horizontal: false, vertical: true)
        .glassEffect(.regular.tint(Palette.accentSoft), in: .rect(cornerRadius: 26))
      } else {
        parts.background(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).fill(Palette.accentSoft))
      }
    }
    .disabled(isClosing || !model.capabilities.contains(.answerQuestions))
    .safeProseLinks()
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Task")
    .task(id: organization) { takers = await model.taskTakers(in: organization) }
    .sensoryFeedback(.impact(weight: .light), trigger: answers)
  }

  var parts: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if let asker { AskerLine(name: asker.name) }
      if isFloating || asker != nil {
        Button { moving { isFolded.toggle() } } label: {
          HStack(alignment: .top, spacing: Scale.sp6) {
            title
            Spacer(minLength: 0)
            Image(web: .down, size: Scale.iconLg).foregroundStyle(Token.link).rotationEffect(.degrees(isFolded ? 180 : 0))
          }
          .frame(minHeight: Scale.sp28)
          .reach(8)
        }
        .buttonStyle(.plain)
        .accessibilityValue(isFolded ? "Collapsed" : "Expanded")
      } else {
        title
      }
      if let line = session.waitingLine(task) { Text(line).font(Face.small).foregroundStyle(Palette.secondary) }
      if !isFolded { ask }
      if let asker, isFolded { AnswerLine(open: asker.open) { moving { isFolded = false } } }
    }
    .padding(Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  var title: some View {
    Text(task.title).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title).multilineTextAlignment(.leading)
      .fixedSize(horizontal: false, vertical: true)
  }

  @ViewBuilder var ask: some View {
    if !task.body.isEmpty { Markdown(text: task.body).frame(maxWidth: .infinity, alignment: .leading) }
    VStack(spacing: Scale.sp8) {
      ForEach(Array(task.options.enumerated()), id: \.offset) { _, option in
        Button { close(option) } label: { Text(option).lineLimit(3).multilineTextAlignment(.center).padding(.vertical, Scale.sp6) }
          .buttonStyle(.wide)
      }
      TextField(task.options.isEmpty ? "Write an answer" : "Or write your own answer", text: words, axis: .vertical)
        .font(Face.body)
        .lineLimit(1...8)
        .focused($isFocused)
        .padding(.horizontal, Scale.sp14)
        .padding(.vertical, Scale.sp10)
        .frame(minHeight: Phone.target)
        .background(RoundedRectangle(cornerRadius: Phone.target / 2, style: .continuous).fill(Token.field))
        .overlay(RoundedRectangle(cornerRadius: Phone.target / 2, style: .continuous).strokeBorder(Token.fieldBorder, lineWidth: 1))
        .accessibilityLabel("Your answer")
    }
    HStack(spacing: Scale.sp8) {
      Spacer(minLength: 0)
      Button("Dismiss") { close(nil) }.buttonStyle(.pill)
      if !takers.isEmpty {
        Menu("Assign") {
          ForEach(takers) { member in
            Toggle(member.displayName, isOn: Binding(get: { member.userID == session.holderID(task) }, set: { _ in assign(member) }))
          }
        }
        .menuStyle(.button)
        .buttonStyle(.pill)
      }
      Button("Send answer") { close(String(typed.prefix(HumanTask.maxAnswer))) }.buttonStyle(.pillPrimary).disabled(typed.isEmpty)
    }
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
    guard !isClosing else { return }
    Keyboard.close()
    isClosing = true
    if answer != nil { answers += 1 }
    Task {
      // Closed, it stays off until the list is read again without it.
      isClosing = await model.closeTask(task, of: session, answer: answer)
    }
  }
}

/// Who asks, over a question at the top of a session's list of chats.
struct AskerLine: View {
  let name: String

  var body: some View {
    HStack(spacing: Scale.sp6) {
      StatusGlyph(kind: .answer)
      Text("\(name) asks").lineLimit(1)
    }
    .font(Face.smallMedium)
    .foregroundStyle(Token.link)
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
        Text(ask.reason).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title).fixedSize(horizontal: false, vertical: true)
        AnswerLine { model.go(.chat(asking.id)) } answer: { model.answeringSession = session }
      }
      .padding(Scale.sp16)
      .frame(maxWidth: .infinity, alignment: .leading)
      .background(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).fill(Palette.accentSoft))
      .accessibilityElement(children: .contain)
    }
    ForEach(session.humanTasks.filter(session.isForReader)) { task in
      TaskCard(
        task: task, session: session, model: model, isFloating: false,
        asker: TaskCard.Asker(name: name(task.chatID)) { model.go(.chat(task.chatID)) })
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
      TaskCard(task: task, session: session, model: model, isFloating: false)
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
