import Foundation

/// One tool call of the agent's (services/web/src/features/chat/lib/transcript.ts WorkRow).
public struct WorkRow: Sendable, Equatable {
  public let verb: String
  public let object: String
  public let result: String
  public let isError: Bool
}

/// The transcript as a person reads it (transcript.ts TranscriptBlock): their messages, the
/// agent's replies, the tool calls between them folded into one group, and quiet event rows.
public enum TranscriptBlock: Sendable, Equatable, Identifiable {
  case user(key: String, text: String)
  /// `isComment` was said between tool calls; what none follows is a reply, with actions of its own.
  case prose(key: String, text: String, isComment: Bool)
  case work(key: String, rows: [WorkRow], startedAt: Date?)
  /// `source` is github, bossanova, agent or automation.
  case event(key: String, source: String, actor: String, text: String, url: String, at: Date?)
  /// Another agent took the chat over.
  case handover(key: String, ChatHandover, at: Date?)
  /// What other agents sent while the chat's agent was at work.
  case sent(key: String, [AgentMessage])
  /// A stretch between agents, folded by the chat's computer.
  case agents(key: String, AgentTurns, startedAt: Date?, endedAt: Date?)

  public var id: String {
    switch self {
    case .user(let k, _), .prose(let k, _, _), .work(let k, _, _), .event(let k, _, _, _, _, _), .handover(let k, _, _), .sent(let k, _),
      .agents(let k, _, _, _):
      k
    }
  }
}

public enum TranscriptFolding {
  static let actors = ["github": "GitHub", "bossanova": "Bossanova", "agent": "Agent"]
  static let automation: [ChatRole: String] = [.build: "Build", .repair: "Repair", .verify: "Verify"]

  /// One of each for good: making one costs more than reading a hundred times with it.
  private nonisolated(unsafe) static let fractional = formatter([.withInternetDateTime, .withFractionalSeconds])
  private nonisolated(unsafe) static let whole = formatter([.withInternetDateTime])

  private static func formatter(_ options: ISO8601DateFormatter.Options) -> ISO8601DateFormatter {
    let f = ISO8601DateFormatter()
    f.formatOptions = options
    return f
  }

  public static func time(_ stamp: String) -> Date? {
    stamp.isEmpty ? nil : fractional.date(from: stamp) ?? whole.date(from: stamp)
  }

  /// Folds a transcript into what the Chats view draws (transcript.ts transcriptOf). The agent's
  /// calls fold; all it says shows. A chat an automation runs opens with that automation's command as
  /// an event. A repeat of the last GitHub link folds away. A question the agent still waits on
  /// docks over the reply box, so it is left out here.
  public static func blocks(_ messages: [ChatMessage], role: ChatRole) -> [TranscriptBlock] {
    var folder = Folder(automation: automation[role])
    let last = messages.last
    for m in messages {
      if let turns = m.agentTurns {
        folder.agents(m, turns)
        continue
      }
      if m.kind == "event" {
        folder.event(m)
        continue
      }
      switch m.role {
      case .event: folder.event(m)
      case .user: if m.isPersons { folder.person(m) } else { folder.agent(m) }
      case .assistant, .tool:
        if m.question != nil, m.id == last?.id { continue }
        folder.agent(m)
      case .system: break
      }
    }
    folder.endTurn()
    return folder.blocks
  }

  /// The person's own turns among the blocks, each under its block's name.
  public static func turns(_ blocks: [TranscriptBlock]) -> [(key: String, text: String, at: Date?)] {
    blocks.compactMap { if case .user(let key, let text) = $0 { (key, text, time(String(key.dropFirst("user-".count)))) } else { nil } }
  }

  struct Folder {
    var blocks: [TranscriptBlock] = []
    var turn: [ChatMessage] = []
    var anchor: Date?
    var lastLink = ""
    var named: [String: Int] = [:]
    let automation: String?

    /// A block's name comes from its first message, not its place: only the newest messages are read,
    /// so every place moves as the chat grows.
    mutating func name(_ kind: String, _ m: ChatMessage) -> String {
      let name = "\(kind)-\(m.timestamp.isEmpty ? String(blocks.count) : m.timestamp)"
      let before = named[name, default: 0]
      named[name] = before + 1
      return before == 0 ? name : "\(name)-\(before)"
    }

    /// All the agent said in the turn, with the calls between folded and what other agents sent over them.
    mutating func endTurn() {
      let lastStep = turn.lastIndex { $0.role == .tool } ?? -1
      var steps: [ChatMessage] = []
      var sent: [ChatMessage] = []
      for (at, m) in turn.enumerated() {
        if m.sender != nil {
          sent.append(m)
          continue
        }
        if m.role == .tool {
          steps.append(m)
          continue
        }
        send(sent)
        fold(steps)
        (steps, sent) = ([], [])
        say(m, isComment: at < lastStep)
      }
      send(sent)
      fold(steps)
      turn = []
    }

    mutating func send(_ messages: [ChatMessage]) {
      guard let first = messages.first else { return }
      blocks.append(.sent(key: name("sent", first), messages.map(AgentMessage.init)))
    }

    mutating func agents(_ m: ChatMessage, _ turns: AgentTurns) {
      endTurn()
      anchor = m.writtenAt
      blocks.append(.agents(key: name("agents", m), turns, startedAt: TranscriptFolding.time(m.timestamp), endedAt: anchor))
    }

    mutating func fold(_ steps: [ChatMessage]) {
      guard let first = steps.first else { return }
      let rows = steps.map { WorkRow(verb: $0.stepVerb ?? $0.text, object: $0.stepObject ?? "", result: $0.stepResult ?? "", isError: $0.isError) }
      blocks.append(.work(key: name("work", first), rows: rows, startedAt: anchor ?? TranscriptFolding.time(first.timestamp)))
    }

    mutating func say(_ m: ChatMessage, isComment: Bool) {
      let text = SignedOutAgent.isSaid(m.text) ? SignedOutAgent.words : m.text
      blocks.append(.prose(key: name("prose", m), text: text, isComment: isComment))
      anchor = TranscriptFolding.time(m.timestamp)
    }

    /// What another agent sends after the agent has answered begins a turn, and during its work does
    /// not.
    mutating func agent(_ m: ChatMessage) {
      if m.sender != nil, let last = turn.last, last.role == .assistant {
        endTurn()
        anchor = TranscriptFolding.time(m.timestamp)
      }
      turn.append(m)
    }

    mutating func event(_ m: ChatMessage) {
      if let handover = m.handover {
        endTurn()
        anchor = TranscriptFolding.time(m.timestamp)
        blocks.append(.handover(key: name("handover", m), handover, at: anchor))
        return
      }
      let source = m.eventSource == "github" || m.eventSource == "bossanova" ? m.eventSource ?? "agent" : "agent"
      if source == "github", m.text.hasPrefix("Linked ") {
        if m.text == lastLink { return }
        lastLink = m.text
      }
      endTurn()
      push(m, source: source, actor: TranscriptFolding.actors[source] ?? "Agent", text: m.text, url: m.eventURL ?? "")
    }

    mutating func person(_ m: ChatMessage) {
      endTurn()
      if let actor = automation, m.kind == "command", !blocks.contains(where: { if case .user = $0 { true } else { false } }) {
        push(m, source: "automation", actor: actor, text: "started \(m.text)", url: "")
        return
      }
      blocks.append(.user(key: name("user", m), text: HumanTask.words(ofAnswer: m.text) ?? m.text))
      anchor = TranscriptFolding.time(m.timestamp)
    }

    mutating func push(_ m: ChatMessage, source: String, actor: String, text: String, url: String) {
      let at = TranscriptFolding.time(m.timestamp)
      blocks.append(.event(key: name("event", m), source: source, actor: actor, text: text, url: url, at: at))
      anchor = at
    }
  }

  /// When a block's first message was written, which its name holds; nil for the few with no time.
  static func writtenAt(_ block: TranscriptBlock) -> Date? {
    let stamp = block.id.drop { $0 != "-" }.dropFirst()
    return time(String(stamp)) ?? stamp.lastIndex(of: "-").flatMap { time(String(stamp[..<$0])) }
  }

  /// When a block that can be news was written. What the person said is not news to them, and a
  /// fold of work, or what other agents sent, shows nothing to read yet.
  static func newsAt(_ block: TranscriptBlock) -> Date? {
    switch block {
    case .user, .work, .sent: nil
    case .agents(_, _, _, let endedAt): endedAt
    default: writtenAt(block)
    }
  }

  /// When the newest block that can be news was written.
  public static func newestNews(_ blocks: [TranscriptBlock]) -> Date? {
    blocks.reversed().lazy.compactMap(newsAt).first
  }

  /// The block the new part starts at: the first the agent or an event added after `since`, or the
  /// work since then that led to it. Nil when it would stand over the whole conversation, which
  /// marks nothing.
  public static func firstNew(_ blocks: [TranscriptBlock], since: Date?) -> String? {
    guard let since else { return nil }
    guard var at = blocks.firstIndex(where: { newsAt($0).map { $0 > since } ?? false }), at > 0 else { return nil }
    if case .work = blocks[at - 1], let began = writtenAt(blocks[at - 1]), began > since { at -= 1 }
    return at > 0 ? blocks[at].id : nil
  }

  /// "45s", "3m 10s", "41m", "1h 05m": how long the agent has been at work.
  public static func duration(_ seconds: TimeInterval) -> String {
    let s = max(0, Int(seconds.rounded()))
    if s < 60 { return "\(s)s" }
    let m = s / 60
    if m < 60 { return s % 60 == 0 ? "\(m)m" : "\(m)m \(String(format: "%02d", s % 60))s" }
    return m % 60 == 0 ? "\(m / 60)h" : "\(m / 60)h \(String(format: "%02d", m % 60))m"
  }

  /// "Working for 3m", over the calls of an agent at work.
  public static func workingLabel(since: Date?, now: Date) -> String {
    since.map { "Working for \(duration(now.timeIntervalSince($0)))" } ?? "Working"
  }

  /// How a fold counts the calls of a verb. Of the files a call names, each counts once.
  private static let counted: [(verbs: Set<String>, did: String, one: String, many: String, isFile: Bool)] = [
    (["Read"], "read", "file", "files", true),
    (["Edited", "Changed"], "edited", "file", "files", true),
    (["Wrote"], "wrote", "file", "files", true),
    (["Added"], "added", "file", "files", true),
    (["Deleted"], "deleted", "file", "files", true),
    (["Ran"], "ran", "command", "commands", false),
    (["Searched"], "ran", "search", "searches", false),
    (["Fetched"], "fetched", "page", "pages", false),
    (["Called"], "called", "tool", "tools", false),
  ]

  /// "Read 4 files, ran 1 command": what a fold of calls holds.
  public static func stepsLabel(_ rows: [WorkRow]) -> String {
    var parts: [String] = []
    var others = rows.count
    for kind in counted {
      let calls = rows.filter { kind.verbs.contains($0.verb) }
      guard !calls.isEmpty else { continue }
      others -= calls.count
      let named = calls.filter { kind.isFile && !$0.object.isEmpty }
      // OpenCode does not say which files a patch changed.
      if named.contains(where: { $0.object == "files" }) {
        parts.append("\(kind.did) \(kind.many)")
        continue
      }
      let n = Set(named.map(\.object)).count + calls.count - named.count
      parts.append("\(kind.did) \(n) \(n == 1 ? kind.one : kind.many)")
    }
    if others > 0 { parts.append("\(others) \(parts.isEmpty ? "" : "other ")\(others == 1 ? "step" : "steps")") }
    let label = parts.joined(separator: ", ")
    return label.prefix(1).uppercased() + label.dropFirst()
  }

  /// "09:17", "Yesterday 22:40", "Mon 10:02" or the date: an event row's time.
  public static func rowTime(_ at: Date, now: Date, calendar: Calendar = .current) -> String {
    let f = DateFormatter()
    f.calendar = calendar
    f.timeZone = calendar.timeZone
    f.dateFormat = "HH:mm"
    let time = f.string(from: at)
    let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: at), to: calendar.startOfDay(for: now)).day ?? 0
    if days == 0 { return time }
    if days == 1 { return "Yesterday \(time)" }
    f.dateFormat = days < 7 ? "EEE" : "yyyy-MM-dd"
    f.locale = Locale(identifier: "en_US_POSIX")
    return "\(f.string(from: at)) \(time)"
  }

  /// "Today at 09:12", else the row time: the stamp above a conversation, at its first message.
  public static func stamp(_ messages: [ChatMessage], now: Date, calendar: Calendar = .current) -> String? {
    guard let at = messages.first.flatMap({ time($0.timestamp) }) else { return nil }
    let row = rowTime(at, now: now, calendar: calendar)
    return calendar.isDate(at, inSameDayAs: now) ? "Today at \(row)" : row
  }
}

/// The line over the reply box (features/chat/lib/chatActivity.ts): a send on its way, the agent at
/// work, or a chat a reply wakes.
public enum ChatActivity: Sendable, Equatable {
  case starting, sending, working, asleep

  /// From the chat's status and whether a send is out; a chat with no live status has stopped.
  public static func of(status: ChatStatus, isSending: Bool, isRecorded: Bool) -> ChatActivity? {
    let stopped = status == .unknown || status == .stopped
    if isSending { return stopped || !isRecorded ? .starting : .sending }
    if status == .working { return .working }
    return stopped && isRecorded ? .asleep : nil
  }

  public func text(agent: String) -> String {
    switch self {
    case .starting: "Starting \(agent)…"
    case .sending: "Sending to \(agent)…"
    case .working: "\(agent) is working."
    case .asleep: "This chat is asleep. Sending a message wakes it."
    }
  }
}

extension Transcript {
  /// Whether the agent's last reply asks in plain words, which the reply box answers. A chat that
  /// waits without one waits on something its terminal shows (the web's `questionLine`).
  public var asksInWords: Bool { askedInWords != nil }

  /// The question in the agent's last reply, and the rest of what it said. A reply that asks is
  /// never folded into a stretch between agents, so one from before the stretch is not the last.
  public var askedInWords: (question: String, rest: String)? {
    guard let last = messages.last(where: { $0.agentTurns != nil || $0.role == .assistant && !$0.text.isEmpty }), last.agentTurns == nil else { return nil }
    let said = last.text
    let marks = CharacterSet.whitespaces.union(["*", "_"])
    var lines = said.split(separator: "\n", omittingEmptySubsequences: false)
    guard let at = lines.lastIndex(where: { $0.trimmingCharacters(in: marks).hasSuffix("?") }) else { return nil }
    let question = lines.remove(at: at).trimmingCharacters(in: marks)
    return (question, lines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines))
  }
}
