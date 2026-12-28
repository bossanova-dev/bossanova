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

  /// What a chat waits to be told, in its words; empty when it asks nothing, or they are not known.
  public func question(of chat: Chat) -> String {
    if let task = humanTasks.first(where: { $0.chatID == chat.id && isForReader($0) }) { return task.title }
    guard chat.status == .question, attention.kind == .question, attention.targetChatID == chat.id else { return "" }
    return attention.sentence.unquoted
  }

  /// What the session's other chats ask while `shown` is open: its open tasks, oldest first, then
  /// the questions their agents wait on.
  public func asks(beside shown: String, in chats: [Chat]) -> [ChatAsk] {
    let tasks = humanTasks.filter { $0.chatID != shown && isForReader($0) }
    let asked = Set(tasks.map(\.chatID))
    return tasks.map { ChatAsk(chatID: $0.chatID, words: $0.title, task: $0) }
      + chats.filter { $0.id != shown && !asked.contains($0.id) }.map { ChatAsk(chatID: $0.id, words: question(of: $0)) }.filter { !$0.words.isEmpty }
  }

  /// Whether a chat waits for whoever reads the session, whatever its agent is doing.
  public func isAsking(_ chat: Chat) -> Bool {
    chat.status == .question || humanTasks.contains { $0.chatID == chat.id && isForReader($0) }
  }
}

/// What one of a session's chats asks the person.
public struct ChatAsk: Sendable, Equatable {
  public var chatID: String
  public var words: String
  /// The task it registered; nil for its agent's own question, answered in the chat.
  public var task: HumanTask?

  public init(chatID: String, words: String, task: HumanTask? = nil) {
    self.chatID = chatID
    self.words = words
    self.task = task
  }
}

extension String {
  /// A question's sentence without the quotes the daemon wraps it in.
  public var unquoted: String { trimmingCharacters(in: CharacterSet(charactersIn: "“”")) }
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
