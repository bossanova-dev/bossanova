import Foundation

/// One thing the watch shows about a session: what it asks, and what can be said back from the wrist. The
/// iPhone makes it, from the session list or from a notification, so the watch holds no keys and
/// asks no server.
public struct WatchItem: Codable, Sendable, Hashable, Identifiable {
  public enum Kind: String, Codable, Sendable {
    case question, permission, fix, merge, review, working
  }

  public struct Choice: Codable, Sendable, Hashable, Identifiable {
    /// Its place in the agent's question.
    public let index: Int
    public let title: String
    public var id: Int { index }

    public init(index: Int, title: String) { (self.index, self.title) = (index, title) }
  }

  public let kind: Kind
  public let sessionID: String
  /// The chat words go to; empty when the phone has to find it.
  public var chatID: String
  /// Empty unless an open question asks for one of its own answers.
  public var questionID: String
  /// Empty unless this is a task a chat registered.
  public var taskID = ""
  public let session: String
  public let agent: String
  /// A small line over `text`, such as "Claude wants to run".
  public var lead = ""
  public var text = ""
  /// `text` is a command, to be read letter by letter.
  public var isCode = false
  /// More about it, under `text`.
  public var note = ""
  public var choices: [Choice] = []
  /// Several choices may be ticked.
  public var takesSeveral = false
  public var takesWords = false
  /// Why this one has to be dealt with on the iPhone; empty when the watch can do it.
  public var phoneOnly = ""
  /// The commit a merge was offered at, so no later one is merged unseen.
  public var head = ""
  public var since: Date?

  /// As `Need` has it: a session's own ask goes by the session's id, and each of its tasks by its own.
  public var id: String { taskID.isEmpty ? sessionID : Need.id(sessionID, task: taskID) }

  /// What was asked, whenever it was read: a question keeps its mark though an older computer gives
  /// it a new id each second.
  public var mark: String { ([kind.rawValue, chatID, taskID, lead, text, head] + choices.map(\.title)).joined(separator: "\u{1F}") }

  /// The longest text the watch is sent. A longer command is not approved from there.
  static let textLimit = 700
  static let noteLimit = 280
  /// All a computer takes as a task's body, since the answer is given from it.
  static let taskLimit = 2000

  public init(kind: Kind, sessionID: String, chatID: String = "", questionID: String = "", session: String, agent: String, since: Date? = nil) {
    (self.kind, self.sessionID, self.chatID, self.questionID) = (kind, sessionID, chatID, questionID)
    (self.session, self.agent, self.since) = (session, agent, since)
  }

  /// The watch app is updated after the iPhone's, so either can meet an item the other's older or
  /// newer version made. All but what it is and whose may be missing.
  public init(from decoder: any Decoder) throws {
    let c = try decoder.container(keyedBy: CodingKeys.self)
    func text(_ key: CodingKeys) throws -> String { try c.decodeIfPresent(String.self, forKey: key) ?? "" }
    func flag(_ key: CodingKeys) throws -> Bool { try c.decodeIfPresent(Bool.self, forKey: key) ?? false }
    self.init(
      kind: try c.decode(Kind.self, forKey: .kind), sessionID: try c.decode(String.self, forKey: .sessionID), chatID: try text(.chatID),
      questionID: try text(.questionID), session: try text(.session), agent: try text(.agent), since: try c.decodeIfPresent(Date.self, forKey: .since))
    (taskID, lead, self.text, note, phoneOnly, head) = (try text(.taskID), try text(.lead), try text(.text), try text(.note), try text(.phoneOnly), try text(.head))
    (isCode, takesSeveral, takesWords) = (try flag(.isCode), try flag(.takesSeveral), try flag(.takesWords))
    choices = try c.decodeIfPresent([Choice].self, forKey: .choices) ?? []
  }

  /// An agent's own question. `said` is what it wrote just before asking.
  public init(_ question: ChatQuestion, sessionID: String, chatID: String, session: String, agent: String, said: String = "", since: Date? = nil) {
    self.init(
      kind: question.isPermission ? .permission : .question, sessionID: sessionID, chatID: chatID, questionID: question.id, session: session,
      agent: agent, since: since)
    takesWords = question.hasFreeText
    let detail = question.detail.trimmingCharacters(in: .whitespacesAndNewlines)
    guard question.isPermission else {
      text = Self.cut(Self.plain(question.text.isEmpty ? question.title : question.text), Self.textLimit)
      note = Self.cut(Self.plain(said), Self.noteLimit)
      takesSeveral = question.isMultiSelect
      choices = question.options.enumerated().map { Choice(index: $0.offset, title: Self.plain($0.element)) }
      if !question.isAnswerable { phoneOnly = "\(agent) asked this in its terminal" }
      return
    }
    if question.isPlan {
      (lead, phoneOnly) = ("\(agent) has a plan ready", "Read the plan on your phone")
      text = Self.cut(Self.plain(detail), Self.textLimit)
      return
    }
    lead = question.title.hasPrefix("Bash command") ? "\(agent) wants to run" : question.title.isEmpty ? "\(agent) needs your permission" : question.title
    isCode = !detail.isEmpty
    text = Self.cut(isCode ? detail : question.text, Self.textLimit)
    // Nobody should approve what the watch does not show in full, or was warned about.
    let offered = QuestionNotice.actions(question, isCut: false)
    if question.isDetailTruncated || detail.count > Self.textLimit {
      phoneOnly = "Too long to read here"
    } else if !question.caution.text.isEmpty {
      (note, phoneOnly) = (Self.cut(question.caution.text, Self.noteLimit), "Read this one in full first")
    } else {
      choices = offered.compactMap { if case .option(let i) = $0.kind { Choice(index: i, title: $0.title) } else { nil } }
      if choices.isEmpty { phoneOnly = "\(agent) asked this in its terminal" }
    }
  }

  /// A task a chat registered. Whatever is said back is only ever its answer: it approves no merge
  /// and no permission.
  /// `isCut` says a notification had no room for all of its details, until the iPhone sends them.
  public init(_ task: HumanTask, sessionID: String, session: String, agent: String, isCut: Bool = false) {
    self.init(kind: .question, sessionID: sessionID, chatID: task.chatID, session: session, agent: agent, since: task.createdAt)
    taskID = task.id
    text = Self.cut(Self.plain(task.title), Self.textLimit)
    note = Self.cut(Self.plain(task.body), Self.taskLimit)
    // Nobody should answer from half of it.
    guard !isCut else {
      phoneOnly = "Too long to read here"
      return
    }
    takesWords = true
    choices = task.options.enumerated().map { Choice(index: $0.offset, title: Self.plain($0.element)) }
  }

  /// All `s` needs from the person, its own ask first, or what it is busy with. `chats` are its own,
  /// and `chat` the one its ask is about.
  public static func all(_ s: Session, chat: Chat? = nil, chats: [Chat] = [], transcript: Transcript? = nil) -> [WatchItem] {
    guard s.ask != nil else { return WatchItem(s, chat: chat, transcript: transcript).map { [$0] } ?? [] }
    return s.needs.compactMap { need in
      guard let task = need.task else { return WatchItem(s, chat: chat, transcript: transcript) }
      return WatchItem(task, sessionID: s.id, session: s.displayTitle, agent: agent(of: s, in: chats.first { $0.id == task.chatID }))
    }
  }

  /// Whether `s` says its chat has a question to pick an answer to, and `items` were made before the
  /// chat said which.
  public static func lacksQuestion(_ items: [WatchItem], of s: Session) -> Bool {
    s.ask?.primary == .answer && items.contains { $0.kind == .question && $0.questionID.isEmpty && $0.taskID.isEmpty }
  }

  private static func agent(of s: Session, in chat: Chat?) -> String {
    let name = chat.map(\.agentName).flatMap { $0.isEmpty ? nil : $0 } ?? s.agentName
    return name.isEmpty ? "The agent" : AgentChoice.agentLabel(name)
  }

  /// What `session` itself needs from the person, or what it is busy with; nil when it is neither.
  /// `chat` is where words to its agent go and `transcript` that chat's, where they are known.
  public init?(_ s: Session, chat known: Chat? = nil, transcript: Transcript? = nil) {
    let agent = Self.agent(of: s, in: known)
    let chat = known?.id ?? s.attention.targetChatID
    let since = s.attention.since ?? s.updatedAt
    let said = Self.paragraphs(transcript?.lastSaid ?? "")
    guard let ask = s.ask else {
      guard s.group == .working, s.hasActiveChat else { return nil }
      self.init(kind: .working, sessionID: s.id, chatID: chat, session: s.displayTitle, agent: agent, since: s.updatedAt)
      text = Self.cut(said.joined(separator: "\n"), Self.textLimit)
      takesWords = !chat.isEmpty
      return
    }
    // The chat's own status says when a question is over; until it is read, the session asks.
    if ask.kind == .question, known.map({ $0.status == .question }) ?? true, let asked = transcript?.openQuestion {
      self.init(asked, sessionID: s.id, chatID: chat, session: s.displayTitle, agent: agent, said: transcript?.lastSaid ?? "", since: since)
      return
    }
    let kinds: [AskKind: Kind] = [.question: .question, .fix: .fix, .merge: .merge, .review: .review]
    self.init(kind: kinds[ask.kind] ?? .question, sessionID: s.id, chatID: chat, session: s.displayTitle, agent: agent, since: since)
    takesWords = !chat.isEmpty
    switch ask.kind {
    case .question:
      // Asked in words alone: the question is the last thing said that ends with one.
      let at = said.lastIndex { $0.hasSuffix("?") } ?? said.indices.last
      text = Self.cut(at.map { said[$0] } ?? (ask.reason.isEmpty ? SessionNeed.answer.notice : ask.reason), Self.textLimit)
      note = at.flatMap { $0 > 0 ? Self.cut(said[$0 - 1], Self.noteLimit) : nil } ?? ""
    case .fix:
      text = Self.cut(ask.reason.isEmpty ? SessionNeed.unblock.notice : ask.reason, Self.textLimit)
    case .merge, .review:
      let size = s.prAddedLines + s.prDeletedLines > 0 ? "+\(s.prAddedLines) −\(s.prDeletedLines)" : ""
      note = [s.checks == .passed ? "Checks pass" : s.checks == .failed ? "Checks fail" : s.checks == .pending ? "Checks are running" : "", size]
        .filter { !$0.isEmpty }.joined(separator: " · ")
      text = ask.kind == .merge ? "Ready to merge" : "Needs your review"
      head = s.prHeadSHA
      if ask.kind == .review {
        phoneOnly = "See its review page"
      } else if s.attention.isUnverified {
        phoneOnly = "Not verified yet"
      } else if head.isEmpty || ask.primary != .merge {
        phoneOnly = "See its review page"
      }
    }
  }

  /// From a notification that says only what the session needs, until the iPhone tells the watch more.
  public init(_ need: SessionNeed, sessionID: String, session: String, agent: String, since: Date? = Date()) {
    let kinds: [SessionNeed: Kind] = [.answer: .question, .unblock: .fix, .merge: .merge, .review: .review]
    self.init(kind: kinds[need] ?? .question, sessionID: sessionID, session: session, agent: agent, since: since)
    text = need.notice
  }

  /// Agents write Markdown, which a watch has no room for.
  static func plain(_ text: String) -> String {
    var out = text.replacing(/```[\s\S]*?(?:```|$)/, with: " ")
    out = out.replacing(/!?\[([^\]]*)\]\([^)]*\)/) { String($0.output.1) }
    out = out.replacing(/(\*\*|__|`)/, with: "")
    out = out.split(separator: "\n").map { line in
      String(line).replacing(/^\s*(?:#{1,6}|>)\s+/, with: "").trimmingCharacters(in: .whitespaces)
    }.filter { !$0.isEmpty }.joined(separator: "\n")
    return out.trimmingCharacters(in: .whitespacesAndNewlines)
  }

  private static func paragraphs(_ text: String) -> [String] { plain(text).split(separator: "\n").map(String.init) }

  /// Ends at a word, with an ellipsis, when it is over `limit`.
  static func cut(_ text: String, _ limit: Int) -> String {
    guard text.count > limit else { return text }
    let head = text.prefix(limit)
    let end = head.lastIndex(where: \.isWhitespace) ?? head.endIndex
    return head[..<end].trimmingCharacters(in: .whitespacesAndNewlines) + "…"
  }

  /// The choice someone spoke by its name, its number or its place, as "the second one".
  public func choice(spoken words: String) -> Choice? {
    guard !takesSeveral, kind == .question else { return nil }
    func bare(_ s: String) -> String { s.lowercased().split { !$0.isLetter && !$0.isNumber }.joined(separator: " ") }
    let said = bare(words)
    if let named = choices.first(where: { bare($0.title) == said }) { return named }
    let places = ["first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth"]
    let numbers = ["one", "two", "three", "four", "five", "six", "seven", "eight"]
    let place = choices.indices.first { i in
      guard i < places.count else { return false }
      let ways = [places[i], "the \(places[i])", "\(places[i]) one", "the \(places[i]) one", "\(i + 1)", numbers[i], "option \(i + 1)", "option \(numbers[i])", "number \(i + 1)", "number \(numbers[i])"]
      return ways.contains(said)
    }
    return place.map { choices[$0] }
  }
}

extension Transcript {
  /// The question still waiting: the last one asked, unless the person has written since.
  public var openQuestion: ChatQuestion? { messages.reversed().prefix { $0.role != .user }.first { $0.question != nil }?.question }
}
