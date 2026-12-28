import BossApp
import BossCore
import SwiftUI

/// Which task the words in the reply box answer (ReplyColumn.tsx `.chat-answers`), on until the
/// person says the message is about something else.
struct AnswersLine: View {
  let title: String
  @Binding var isOn: Bool

  var body: some View {
    Button { isOn.toggle() } label: {
      HStack(spacing: Scale.sp6) {
        Image(web: .check, size: Scale.iconSm).opacity(isOn ? 1 : 0)
        Text("Answers: \(title)").lineLimit(1).strikethrough(!isOn)
      }
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(isOn ? Token.link : Palette.secondary)
      .padding(.horizontal, Scale.sp8)
      .padding(.vertical, Scale.sp2)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isOn ? Palette.accentSoft : .clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .help(isOn ? "Send this as an ordinary message instead" : "Send this as the answer")
    .accessibilityLabel("Answers: \(title)")
    .accessibilityValue(isOn ? "On" : "Off, sent as an ordinary message")
    .accessibilityAddTraits(.isToggle)
  }
}

extension TranscriptView {
  /// The agent waits on something only its terminal shows, which takes the words.
  var isPromptHidden: Bool {
    openQuestion == nil && transcript.exists && !transcript.isAwaitingAnswer && chat.status == .question && !transcript.asksInWords
  }

  /// The task the words in the reply box can answer, and whether they will.
  var askedTask: HumanTask? {
    guard compose == nil, model.capabilities.contains(.answerQuestions) else { return nil }
    return session.taskForReply(in: chat.id, isPrompted: openQuestion != nil || isPromptHidden)
  }
  var answering: HumanTask? { askedTask.flatMap { $0.id == setAside ? nil : $0 } }

  /// Sends the box's words as the task's answer, when they can go as one.
  func sendAnswer() -> Bool {
    let text = draft
    let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard let task = answering, HumanTask.isAnswer(words, hasFiles: !files.items.isEmpty) else { return false }
    guard !isSending else { return true }
    isSending = true
    draft = ""
    Task {
      let isTaken = await model.answerTask(task, of: session, reply: words)
      isSending = false
      guard isTaken != true else { return }
      let isUntouched = draft.isEmpty
      if isUntouched { draft = text }
      // Somebody closed it first: the words go as an ordinary message.
      if isTaken == false, isUntouched {
        setAside = task.id
        send()
      }
    }
    return true
  }
}

/// The oldest question the person has not answered, at the top of a one-pane window's list of the
/// session's chats, which has the window's width.
struct ListedTask: View {
  let session: Session
  let model: AppModel
  let labels: [String: String]

  var body: some View {
    let tasks = session.humanTasks.filter(session.isForReader)
    if let task = tasks.first {
      let from = labels[task.chatID] ?? "A chat"
      TaskDock(
        task: task, session: session, model: model,
        head: Text("\(Text(from).foregroundStyle(Palette.body).fontWeight(.medium)) asks\(tasks.count > 1 ? " · \(tasks.count - 1) more" : "")"),
        askedBy: labels[task.chatID] ?? "the chat")
        .id(task.id)
        .padding(.horizontal, Scale.sp8)
        .padding(.bottom, Scale.sp8)
    }
  }
}
