import Foundation

/// One row of a folded work group: a tool call, or something the agent said between calls
/// (services/web/src/features/chat/lib/transcript.ts WorkRow).
public enum WorkRow: Sendable, Equatable {
  case step(verb: String, object: String, result: String, isError: Bool)
  case note(String)
}

/// The transcript as a person reads it (transcript.ts TranscriptBlock): their messages, the
/// agent's replies, the agent's work between them folded into one group, and quiet event rows.
public enum TranscriptBlock: Sendable, Equatable, Identifiable {
  case user(key: String, text: String)
  case prose(key: String, text: String)
  case work(key: String, rows: [WorkRow], startedAt: Date?, endedAt: Date?)
  /// `source` is github, bossanova, agent or automation.
  case event(key: String, source: String, actor: String, text: String, url: String, at: Date?)
  /// Another agent took the chat over.
  case handover(key: String, ChatHandover, at: Date?)

  public var id: String {
    switch self {
    case .user(let k, _), .prose(let k, _), .work(let k, _, _, _), .event(let k, _, _, _, _, _), .handover(let k, _, _): k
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
  /// work in a turn folds; its first words to something the person said and the newest words of a
  /// turn still `running` show. A chat an automation runs opens with that automation's command as
  /// an event. A repeat of the last GitHub link folds away. A question the agent still waits on
  /// docks over the reply box, so it is left out here.
  public static func blocks(_ messages: [ChatMessage], role: ChatRole, running: Bool = false) -> [TranscriptBlock] {
    var folder = Folder(automation: automation[role])
    let last = messages.last
    for m in messages {
      if m.kind == "event" {
        folder.event(m)
        continue
      }
      switch m.role {
      case .event: folder.event(m)
      case .user: folder.person(m)
      case .assistant, .tool:
        if m.question != nil, m.id == last?.id { continue }
        folder.agent(m)
      case .system: break
      }
    }
    folder.endTurn(running: running)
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
    var answering = false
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

    static func isWords(_ m: ChatMessage) -> Bool { m.role != .tool }

    mutating func endTurn(running: Bool = false) {
      var shown = Set<Int>()
      if answering, let i = turn.firstIndex(where: Self.isWords) { shown.insert(i) }
      if running, let i = turn.lastIndex(where: Self.isWords) { shown.insert(i) }
      let lastCall = turn.lastIndex { $0.role == .tool } ?? -1
      var work: [ChatMessage] = []
      for (at, m) in turn.enumerated() {
        if at <= lastCall && !shown.contains(at) {
          work.append(m)
          continue
        }
        fold(work, next: m)
        work = []
        say(m)
      }
      fold(work, next: nil)
      turn = []
      answering = false
    }

    mutating func fold(_ work: [ChatMessage], next: ChatMessage?) {
      guard let first = work.first else { return }
      let rows = work.map { m -> WorkRow in
        m.role == .tool
          ? .step(verb: m.stepVerb ?? m.text, object: m.stepObject ?? "", result: m.stepResult ?? "", isError: m.isError)
          : .note(m.text)
      }
      blocks.append(
        .work(
          key: name("work", first), rows: rows, startedAt: anchor ?? TranscriptFolding.time(first.timestamp),
          endedAt: TranscriptFolding.time((next ?? work.last ?? first).timestamp)))
    }

    mutating func say(_ m: ChatMessage) {
      blocks.append(.prose(key: name("prose", m), text: SignedOutAgent.isSaid(m.text) ? SignedOutAgent.words : m.text))
      anchor = TranscriptFolding.time(m.timestamp)
    }

    mutating func agent(_ m: ChatMessage) { turn.append(m) }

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
      answering = true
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
  /// fold of work shows nothing to read yet.
  static func newsAt(_ block: TranscriptBlock) -> Date? {
    switch block {
    case .user, .work: nil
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

  /// "45s", "3m 10s", "41m", "1h 05m": how long a fold of work took.
  public static func duration(_ seconds: TimeInterval) -> String {
    let s = max(0, Int(seconds.rounded()))
    if s < 60 { return "\(s)s" }
    let m = s / 60
    if m < 60 { return s % 60 == 0 ? "\(m)m" : "\(m)m \(String(format: "%02d", s % 60))s" }
    return m % 60 == 0 ? "\(m / 60)h" : "\(m / 60)h \(String(format: "%02d", m % 60))m"
  }

  /// "Worked for 41m" once done, "Working for 3m" while running.
  public static func workLabel(startedAt: Date?, endedAt: Date?, live: Bool, now: Date) -> String {
    if live { return startedAt.map { "Working for \(duration(now.timeIntervalSince($0)))" } ?? "Working" }
    guard let startedAt, let endedAt else { return "Worked" }
    return "Worked for \(duration(endedAt.timeIntervalSince(startedAt)))"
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

  /// The question in the agent's last reply, and the rest of what it said.
  public var askedInWords: (question: String, rest: String)? {
    guard let said = messages.last(where: { $0.role == .assistant && !$0.text.isEmpty })?.text else { return nil }
    let marks = CharacterSet.whitespaces.union(["*", "_"])
    var lines = said.split(separator: "\n", omittingEmptySubsequences: false)
    guard let at = lines.lastIndex(where: { $0.trimmingCharacters(in: marks).hasSuffix("?") }) else { return nil }
    let question = lines.remove(at: at).trimmingCharacters(in: marks)
    return (question, lines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines))
  }
}
