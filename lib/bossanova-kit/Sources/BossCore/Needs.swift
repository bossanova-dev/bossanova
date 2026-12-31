import Foundation

/// Something a chat registered that it needs the person for, still open.
public struct HumanTask: Sendable, Equatable, Codable, Identifiable {
  public var id: String
  /// The chat that asked, which gets the answer.
  public var chatID: String
  public var title: String
  /// Agent-written Markdown, so untrusted.
  public var body: String
  /// Answers to offer; the person's own words are always allowed too.
  public var options: [String]
  public var createdAt: Date?
  /// The member it was handed to; empty for one that waits for whoever the session asks.
  public var assigneeUserID: String
  public var assigneeName: String

  /// The longest answer a machine takes, in characters.
  public static let maxAnswer = 8000

  /// Whether a machine takes words this long. It counts code points, so "\r\n" and many emoji are more than one.
  public static func fits(_ words: String) -> Bool { words.unicodeScalars.count <= maxAnswer }

  public init(
    id: String, chatID: String, title: String, body: String = "", options: [String] = [], createdAt: Date? = nil,
    assigneeUserID: String = "", assigneeName: String = ""
  ) {
    self.id = id
    self.chatID = chatID
    self.title = title
    self.body = body
    self.options = options
    self.createdAt = createdAt
    self.assigneeUserID = assigneeUserID
    self.assigneeName = assigneeName
  }

  public init(from decoder: any Decoder) throws {
    let values = try decoder.container(keyedBy: CodingKeys.self)
    self.init(
      id: try values.decode(String.self, forKey: .id), chatID: try values.decode(String.self, forKey: .chatID),
      title: try values.decode(String.self, forKey: .title), body: try values.decode(String.self, forKey: .body),
      options: try values.decode([String].self, forKey: .options), createdAt: try values.decodeIfPresent(Date.self, forKey: .createdAt),
      assigneeUserID: try values.decodeIfPresent(String.self, forKey: .assigneeUserID) ?? "",
      assigneeName: try values.decodeIfPresent(String.self, forKey: .assigneeName) ?? "")
  }
}

/// One thing a session needs the person for: what it asks itself, or a task a chat registered. A
/// port of the web's sessions/lib/needs.ts.
public struct Need: Sendable, Equatable, Identifiable {
  public var sessionID: String
  /// Nil for the session's own ask.
  public var task: HumanTask?

  /// The session's id, and for a task its own after a slash.
  public var id: String { task.map { Self.id(sessionID, task: $0.id) } ?? sessionID }

  static let separator: Character = "/"
  public static func id(_ sessionID: String, task: String) -> String { "\(sessionID)\(separator)\(task)" }
  /// The session a need's id is about.
  public static func sessionID(of id: String) -> String { String(id.prefix { $0 != separator }) }
}

extension Session {
  /// Whether a task waits for whoever reads the session, rather than for another member.
  public func isForReader(_ task: HumanTask) -> Bool {
    task.assigneeUserID.isEmpty || task.assigneeUserID == callerUserID
  }

  /// Whom a task waits for: the member it was handed to, else the machine's owner.
  public func holderID(_ task: HumanTask) -> String {
    task.assigneeUserID.isEmpty ? ownerUserID : task.assigneeUserID
  }

  /// The oldest task of a chat for whoever reads the session, else one it asked another member.
  public func openTask(in chatID: String) -> HumanTask? {
    let asked = humanTasks.filter { $0.chatID == chatID }
    return asked.first(where: isForReader) ?? asked.first
  }

  /// "Waiting for Sam Lee" for a task handed to another member, nil for one of the reader's own.
  public func waitingLine(_ task: HumanTask) -> String? {
    isForReader(task) ? nil : "Waiting for \(task.assigneeName.isEmpty ? "another member" : task.assigneeName)"
  }

  /// What the session needs the person for, its own ask first. An ask that only names one of the
  /// tasks is that task; a sealed session this device cannot open has the ask but not the task, so
  /// the ask stands in for it.
  public var needs: [Need] {
    guard ask != nil else { return [] }
    let tasks = humanTasks.filter(isForReader).map { Need(sessionID: id, task: $0) }
    let isTask = humanTasks.contains { $0.id == attention.humanTaskID }
    return isTask ? tasks : [Need(sessionID: id)] + tasks
  }

  /// One of the session's needs by its id, nil once it is no longer one.
  public func need(_ id: String) -> Need? { needs.first { $0.id == id } }

  /// What a row says it needs the person for, and how much more there is; for one that needs
  /// nobody, what happens next by itself.
  public var needLine: String {
    guard let ask else {
      return attention.kind == .inProgress ? attention.sentence.trimmingCharacters(in: .whitespacesAndNewlines) : ""
    }
    let more = needs.count - 1
    return [ask.reason, more > 0 ? "\(more) more" : ""].filter { !$0.isEmpty }.joined(separator: " · ")
  }
}

extension Sequence<Session> {
  /// The ids of all these sessions need the person for, in their order.
  public var needIDs: [String] { flatMap(\.needs).map(\.id) }
}
