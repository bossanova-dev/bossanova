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
  /// Who it can be handed to; empty where nobody else could open it.
  @State private var takers: [OrganizationMember] = []
  /// Folded to its title over a chat, so the conversation it is about can be read first.
  @State private var isFolded: Bool
  /// Counts the answers given, each of them felt.
  @State private var answers = 0
  @FocusState private var isFocused: Bool

  /// A card under a question starts folded: open, the two leave no room for the chat.
  init(task: HumanTask, session: Session, model: AppModel, isFloating: Bool = true, isUnderQuestion: Bool = false) {
    self.task = task
    self.session = session
    self.model = model
    self.isFloating = isFloating
    _isFolded = State(initialValue: isUnderQuestion)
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
      if isFloating {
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
