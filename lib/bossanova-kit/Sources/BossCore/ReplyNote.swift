/// The line under a reply that is not an ordinary sent one: where it stands, and what can be done.
public struct ReplyNote: Sendable, Equatable {
  public enum Action: Sendable, Equatable {
    case takeBack, edit, dismiss

    public var title: String {
      switch self {
      case .takeBack: "Take back"
      case .edit: "Edit"
      case .dismiss: "Dismiss"
      }
    }
  }

  public var status: String
  public var reason: String
  public var actions: [Action]
  public var isProblem: Bool

  public init(status: String, reason: String = "", actions: [Action] = [], isProblem: Bool = false) {
    self.status = status
    self.reason = reason
    self.actions = actions
    self.isProblem = isProblem
  }
}

extension Transcript {
  /// Whether words typed now join the queue rather than answering `question`: a reply behind waiting
  /// ones waits its turn, and bossd closes a menu to let words in only when it is a question of
  /// Claude's (`dismissQuestionMenu` in `services/bossd/api/daemon/question_menu_dismiss.go`).
  public func queuesReply(behind question: ChatQuestion?, agentName: String, replies: [OutboxEntry]) -> Bool {
    let isClaude = agentName.isEmpty || agentName == "claude"
    let isBlocking = question.map { $0.isPermission || !isClaude } ?? false
    return canHoldReplies && (isBlocking || replies.contains(where: \.isInQueue))
  }
}

extension OutboxEntry {
  /// The daemon still has it to type, so a later reply goes behind it.
  var isInQueue: Bool {
    guard case .held(let reply) = stage else { return false }
    return reply.state == .waiting || reply.state == .delivering
  }

  /// Nil for a reply drawn as any sent one. `isAnswerableHere` says the chat shows the prompt the
  /// replies wait behind, with its answers, so the daemon's reason (which names the terminal) is
  /// replaced. A working agent may have a reply it has not recorded yet, so its words are not offered.
  public func note(isAnswerableHere: Bool, isAgentWorking: Bool = false) -> ReplyNote? {
    switch stage {
    case .sending, .sent, .released, .gone: nil
    case .held(let reply): note(reply, actions: actions(reply.state), isAnswerableHere: isAnswerableHere)
    case .takingBack(let reply): note(reply, actions: [], isAnswerableHere: isAnswerableHere)
    case .unaccounted:
      ReplyNote(
        status: "Not confirmed",
        reason: "It may have been sent or taken back elsewhere. Check the chat before sending it again",
        actions: isAgentWorking ? [.dismiss] : [.edit, .dismiss])
    // It may be on its way in another chat, so its words are to read and copy, not to send again.
    case .left:
      ReplyNote(
        status: "No longer waiting here",
        reason: "Check this chat, or the one that replaced it, before sending it again", actions: [.dismiss])
    }
  }

  private func actions(_ state: HeldReply.State) -> [ReplyNote.Action] {
    switch state {
    // Taking back words this device cannot open would destroy them.
    case .waiting: isUnreadable ? [] : [.takeBack]
    case .delivering: []
    case .failed: isUnreadable ? [.dismiss] : [.edit]
    case .unconfirmed: [.dismiss]
    }
  }

  private func note(_ reply: HeldReply, actions: [ReplyNote.Action], isAnswerableHere: Bool) -> ReplyNote {
    switch reply.state {
    case .waiting:
      ReplyNote(status: "Waiting", reason: isAnswerableHere ? "Sends after you answer below" : reply.reason, actions: actions)
    case .delivering: ReplyNote(status: "Sending…")
    case .failed: ReplyNote(status: "Not sent", reason: reply.reason, actions: actions, isProblem: true)
    case .unconfirmed:
      ReplyNote(
        status: "Not confirmed",
        reason: reply.reason.isEmpty ? "The agent may have received this. Check the chat before sending it again" : reply.reason,
        actions: actions)
    }
  }

  /// The bubble's words, with the names of the files it carries, which the words leave out.
  public var bubbleText: String {
    let shown = ((attachments ?? []).map(\.name) + [text]).filter { !$0.isEmpty }.joined(separator: "\n")
    return shown.isEmpty ? "Encrypted reply" : shown
  }

  /// What a button under the reply says to VoiceOver, where several replies can offer the same one.
  public func accessibilityLabel(for action: ReplyNote.Action) -> String { "\(action.title) \(quoted)" }

  /// The start of its words on one line, to name it by.
  public var quoted: String {
    let words = bubbleText.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    return "“\(words.count > 60 ? "\(words.prefix(60))…" : words)”"
  }
}
