import AppKit
import BossClient
import BossCore
import Carbon.HIToolbox
import Sharing
import SwiftUI

/// What a chat registered that it needs the person for: its words, the answers it offers, and a
/// field for their own. The answer goes to the chat that asked; Dismiss tells it not to wait.
struct TaskDock<Foot: View>: View {
  let task: HumanTask
  let session: Session
  let model: AppModel
  /// Who asks, over the question. A Catch up card says so itself, and has `foot` instead.
  var head: Text?
  /// Names the chat that asked once it has the answer, where another chat is open.
  var askedBy: String?
  /// Shows each offered answer's key, where the digits pick them.
  var hasDigits = false
  /// The reply box under it takes the person's own words.
  var isRepliedBelow = false
  /// Folds the card again, leaving the task open. One that folds has keys of its own.
  var later: (() -> Void)?
  /// It opened by itself where another was just answered: a second click on that one is not for it.
  var isNext = false
  /// The field takes the keyboard as the card opens, when there is nothing to pick instead.
  var isReadyToType = false
  /// Where the card puts the focus when Return is pressed on it.
  var takesFocus: Binding<Bool> = .constant(false)
  var onDone: () -> Void = {}
  /// The card's own buttons, before the task's.
  @ViewBuilder let foot: Foot
  @SharedReader(.organizations) var organizations
  @State private var isClosing = false
  @State private var openedAt = Date.now
  /// Who it can be handed to; empty where nobody else could open it.
  @State private var takers: [OrganizationMember] = []
  @FocusState private var isFocused: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if let head {
        HStack(spacing: Scale.sp6) {
          StatusGlyph(kind: .answer)
          head.lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
          acts.fixedSize()
          if let later { Button("Later", action: later).quietButton() }
        }
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.secondary)
        .padding(.trailing, -Scale.sp6)
      }
      if let line = session.waitingLine(task) {
        Text(line).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
      }
      Text(task.title)
        .font(.system(size: Scale.fs18, weight: .semibold))
        .foregroundStyle(Token.text)
        .fixedSize(horizontal: false, vertical: true)
      if !task.body.isEmpty {
        ScrollView { MarkdownText(text: task.body).frame(maxWidth: .infinity, alignment: .leading) }
          .scrollBounceBehavior(.basedOnSize)
          .frame(maxHeight: Scale.sp48 * 5)
          .fixedSize(horizontal: false, vertical: true)
      }
      if !task.options.isEmpty { AnswerOptions(options: task.options, digits: hasDigits ? ChatQuestion.maxDigit : 0) { close(task.options[$0]) } }
      if !isRepliedBelow {
        OwnAnswer(
          prompt: task.options.isEmpty ? "Write an answer" : "Or write your own answer", words: model.draft(.task(task.id)), isFocused: $isFocused,
          takesFocus: isReadyToType && task.options.isEmpty
        ) { close($0) }
      }
      if head == nil {
        HStack(spacing: Scale.sp6) {
          foot
          Spacer(minLength: 0)
          // On the line of the card's own, which stand off from the answer.
          acts.fixedSize().padding(.top, Scale.sp10)
        }
      }
    }
    .answerBox()
    .background { if later != nil { TakesKeys(take: take) } }
    .disabled(isClosing || !model.capabilities.contains(.answerQuestions))
    // Agent text is untrusted: its links open only when they are http, https or mailto.
    .environment(\.openURL, OpenURLAction { url in isSafeProseLink(url) ? .systemAction : .discarded })
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Task")
    .task(id: organization) { takers = await model.taskTakers(in: organization) }
    // What is typed here is the answer's, though the person had left the reply box for the shortcuts.
    .onChange(of: isFocused) { if isFocused { model.hasLeftReply = false } }
    .onChange(of: takesFocus.wrappedValue) {
      guard takesFocus.wrappedValue else { return }
      isFocused = true
      takesFocus.wrappedValue = false
    }
  }

  @ViewBuilder var acts: some View {
    HStack(spacing: 0) {
      if !takers.isEmpty {
        DropdownMenu(edge: .trailing) {
          ForEach(takers) { member in
            MenuCheckRow(member.displayName, isOn: member.userID == session.holderID(task)) { assign(member) }
          }
        } label: {
          Text("Assign")
        }
        .quietButton()
      }
      Button("Dismiss") { close(nil) }.quietButton()
    }
  }

  /// Heard while no field has the keyboard: a number answers, Return goes to the field, Esc folds.
  func take(_ event: NSEvent) -> Bool {
    if StrayTyping.drop(event, model: model) { return true }
    guard event.modifierFlags.isDisjoint(with: [.command, .control, .option]), !event.isARepeat else { return false }
    switch Int(event.keyCode) {
    case kVK_Escape: later?()
    case kVK_Return, kVK_ANSI_KeypadEnter: isFocused = true
    default:
      // A card over a reply box the person left for the shortcuts leaves the numbers to those.
      guard hasDigits, later == nil || !model.hasLeftReply, model.capabilities.contains(.answerQuestions), let n = Int(event.charactersIgnoringModifiers ?? ""),
        (1...ChatQuestion.maxDigit).contains(n), n <= task.options.count
      else { return false }
      close(task.options[n - 1])
    }
    return true
  }

  var organization: Organization? { organizations.first { $0.id == session.organizationID } }

  func assign(_ member: OrganizationMember) {
    guard !isClosing else { return }
    isClosing = true
    Task {
      if await model.assignTask(task, of: session, to: member) { onDone() }
      isClosing = false
    }
  }

  func close(_ answer: String?) {
    guard !isClosing, !isNext || -openedAt.timeIntervalSinceNow > NSEvent.doubleClickInterval else { return }
    isClosing = true
    Task {
      // Closed, it stays off until the list is read again without it.
      isClosing = await model.closeTask(task, of: session, answer: answer, askedBy: askedBy)
      if isClosing { onDone() }
    }
  }
}

extension TaskDock where Foot == EmptyView {
  init(
    task: HumanTask, session: Session, model: AppModel, head: Text, askedBy: String? = nil, hasDigits: Bool = false, isRepliedBelow: Bool = false,
    later: (() -> Void)? = nil, isNext: Bool = false
  ) {
    // One that opens by itself leaves the keyboard in the field the person types in, or to the shortcuts.
    let isTaken = isNext && (model.hasLeftReply || NSApp?.keyWindow?.firstResponder is NSTextView)
    self.init(
      task: task, session: session, model: model, head: head, askedBy: askedBy, hasDigits: hasDigits, isRepliedBelow: isRepliedBelow,
      later: later, isNext: isNext, isReadyToType: later != nil && !isTaken) {}
  }
}

/// The task on its Catch up card, with the keys the card has.
struct CardTask: View {
  let task: HumanTask
  let session: Session
  let model: AppModel
  let keys: CardKeys
  let actions: [CardAction]
  let isAlone: Bool
  @State var takesFocus = false

  var body: some View {
    TaskDock(task: task, session: session, model: model, hasDigits: true, isReadyToType: isAlone, takesFocus: $takesFocus) {
      CardActions(needID: Need.id(session.id, task: task.id), actions: actions, hasPrimary: false, keys: keys, digits: hidden)
    }
  }

  /// Keys whose buttons are in the dock: a digit for each offered answer, and Return for the field.
  var hidden: [CardAction] {
    guard model.capabilities.contains(.answerQuestions) else { return [] }
    return task.options.enumerated().map { i, option in
      CardAction(title: option, key: "\(i + 1)") { Task { await model.closeTask(task, of: session, answer: option) } }
    } + [CardAction(title: "Write an answer", key: CardKeys.enter) { takesFocus = true }]
  }
}
