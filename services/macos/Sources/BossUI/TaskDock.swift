import BossClient
import BossCore
import Sharing
import SwiftUI

/// What a chat registered that it needs the person for: its words, the answers it offers, and a
/// field for their own. The answer goes to the chat that asked; Dismiss tells it not to wait.
struct TaskDock: View {
  let task: HumanTask
  let session: Session
  let model: AppModel
  /// Shows each offered answer's key, where the digits pick them.
  var hasDigits = false
  @SharedReader(.organizations) var organizations
  @State private var isClosing = false
  /// Who it can be handed to; empty where nobody else could open it.
  @State private var takers: [OrganizationMember] = []
  @FocusState private var isFocused: Bool
  /// Where the card puts the focus when Return is pressed on it.
  var takesFocus: Binding<Bool> = .constant(false)

  var words: Binding<String> { model.draft(.task(task.id)) }
  var typed: String { words.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if let line = session.waitingLine(task) {
        Text(line).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
      }
      Text(task.title)
        .font(.system(size: Scale.fsRegular, weight: .semibold))
        .foregroundStyle(Token.text)
        .fixedSize(horizontal: false, vertical: true)
      if !task.body.isEmpty {
        ScrollView { MarkdownText(text: task.body).frame(maxWidth: .infinity, alignment: .leading) }
          .scrollBounceBehavior(.basedOnSize)
          .frame(maxHeight: Scale.sp48 * 5)
          .fixedSize(horizontal: false, vertical: true)
      }
      if !task.options.isEmpty {
        FlowLayout(spacing: Scale.sp6) {
          ForEach(Array(task.options.enumerated()), id: \.offset) { i, option in
            Button { close(option) } label: {
              if hasDigits { DigitChip(key: "\(i + 1)", isArmed: false) }
              Text(option)
            }
            .secondaryButton(.page, dims: false)
          }
        }
      }
      TextField(task.options.isEmpty ? "Write an answer" : "Or write your own answer", text: words, axis: .vertical)
        .textFieldStyle(.plain)
        .lineLimit(1...8)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Token.text)
        .focused($isFocused)
        .onSubmit(send)
        .onExitCommand { isFocused = false }
        .padding(.horizontal, Scale.sp12)
        .padding(.vertical, Scale.sp8)
        .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.chipBorder, lineWidth: 1))
        .accessibilityLabel("Your answer")
      // A chat list's column is too narrow for the long name beside Assign.
      ViewThatFits(in: .horizontal) {
        controls(send: "Send answer")
        controls(send: "Send")
      }
    }
    .disabled(isClosing || !model.capabilities.contains(.answerQuestions))
    .padding(.vertical, Scale.sp12)
    .padding(.horizontal, Scale.sp14)
    .frame(maxWidth: .infinity, alignment: .leading)
    .background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(Palette.accentSoft))
    .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.accent.opacity(0.45), lineWidth: 1))
    // Agent text is untrusted: its links open only when they are http, https or mailto.
    .environment(\.openURL, OpenURLAction { url in isSafeProseLink(url) ? .systemAction : .discarded })
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Task")
    .task(id: organization) { takers = await model.taskTakers(in: organization) }
    .onChange(of: takesFocus.wrappedValue) {
      guard takesFocus.wrappedValue else { return }
      isFocused = true
      takesFocus.wrappedValue = false
    }
  }

  func controls(send name: String) -> some View {
    HStack(spacing: Scale.sp6) {
      Spacer(minLength: 0)
      Button("Dismiss") { close(nil) }.secondaryButton()
      if !takers.isEmpty {
        DropdownMenu(edge: .trailing) {
          ForEach(takers) { member in
            MenuCheckRow(member.displayName, isOn: member.userID == session.holderID(task)) { assign(member) }
          }
        } label: {
          Text("Assign")
        }
        .secondaryButton()
      }
      Button(name, action: send).primaryButton().disabled(typed.isEmpty).accessibilityLabel("Send answer")
    }
  }

  func send() {
    if !typed.isEmpty { close(String(typed.prefix(HumanTask.maxAnswer))) }
  }

  var organization: Organization? { organizations.first { $0.id == session.organizationID } }

  func assign(_ member: OrganizationMember) {
    guard !isClosing else { return }
    isClosing = true
    Task {
      await model.assignTask(task, of: session, to: member)
      isClosing = false
    }
  }

  func close(_ answer: String?) {
    guard !isClosing else { return }
    isClosing = true
    Task {
      // Closed, it stays off until the list is read again without it.
      isClosing = await model.closeTask(task, of: session, answer: answer)
    }
  }
}

/// The task on its Catch up card, with the keys the card has.
struct CardTask: View {
  let task: HumanTask
  let session: Session
  let model: AppModel
  let keys: CardKeys
  let actions: [CardAction]
  @State private var takesFocus = false

  var body: some View {
    TaskDock(task: task, session: session, model: model, hasDigits: true, takesFocus: $takesFocus)
    CardActions(needID: Need.id(session.id, task: task.id), actions: actions, hasPrimary: false, keys: keys, digits: hidden)
  }

  /// Keys whose buttons are in the dock: a digit for each offered answer, and Return for the field.
  var hidden: [CardAction] {
    guard model.capabilities.contains(.answerQuestions) else { return [] }
    return task.options.enumerated().map { i, option in
      CardAction(title: option, key: "\(i + 1)") { Task { await model.closeTask(task, of: session, answer: option) } }
    } + [CardAction(title: "Write an answer", key: CardKeys.enter) { takesFocus = true }]
  }
}
