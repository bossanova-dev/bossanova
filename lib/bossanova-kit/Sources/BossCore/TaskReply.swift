import Foundation

/// A chat's own reply box answering what the chat asked the person for. Sent as a plain message, the
/// words would leave the task open, and the agent would not know which one they are about.
extension Session {
  /// The task a reply in this chat answers unless the person says otherwise: the one its card shows,
  /// when it is theirs to answer. None while the agent waits on a prompt, which takes the words; an
  /// agent that only ended its turn with a question is not such a one.
  public func taskForReply(in chatID: String, isPrompted: Bool) -> HumanTask? {
    guard !isPrompted, let task = openTask(in: chatID), isForReader(task) else { return nil }
    return task
  }

  /// Whether a chat waits for whoever reads the session, whatever its agent is doing.
  public func isAsking(_ chat: Chat) -> Bool {
    chat.status == .question || humanTasks.contains { $0.chatID == chat.id && isForReader($0) }
  }
}

extension HumanTask {
  /// Whether a reply can go as the answer alone. An answer carries no files and has a longest length.
  public static func isAnswer(_ words: String, hasFiles: Bool) -> Bool {
    !hasFiles && !words.isEmpty && words.count <= maxAnswer
  }

  /// The answer that closes a task when the reply had to go to the chat as a message.
  public static let sentAsMessage = "It is in the message I just sent you."

  /// The person's words in the turn that brought their answer, which names the task for the agent.
  /// The words are `AnswerHumanTask`'s in services/bossd/internal/domain/human_task.go.
  public static func words(ofAnswer turn: String) -> String? {
    guard let head = turn.prefixMatch(of: #/Answer to your task "[^\n]*" \([0-9A-Za-z-]+\), from a person:\n\n/#) else { return nil }
    let words = turn[head.range.upperBound...]
    return words.isEmpty ? nil : String(words)
  }
}
