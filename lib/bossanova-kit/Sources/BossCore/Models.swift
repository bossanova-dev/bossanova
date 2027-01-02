import Foundation

public enum ChatStatus: String, Sendable, Codable, CaseIterable {
  case unknown, working, idle, stopped, question, limited, waiting

  /// Whether the chat's agent is running, mid-reply or not.
  public var isRunning: Bool { self != .stopped && self != .unknown }

  /// A short word for a chat row.
  public var label: String {
    switch self {
    case .unknown: ""
    case .working: "Working"
    case .idle: "Idle"
    case .stopped: "Stopped"
    case .question: "Question"
    case .limited: "Rate limited"
    case .waiting: "Waiting"
    }
  }
}

/// One agent conversation inside a session.
public struct Chat: Sendable, Equatable, Identifiable, Codable {
  /// The agent session id; every chat RPC addresses a chat by it.
  public var id: String
  public var sessionID: String
  public var title: String
  public var agentName: String
  public var preview: String
  public var status: ChatStatus
  public var waitingReason: String
  public var createdAt: Date?
  public var updatedAt: Date?
  public var lastOutputAt: Date?
  /// The tmux session the chat's agent runs in, when the backend is on the same machine.
  public var tmuxSessionName: String?
  public var role: ChatRole
  /// Its name is encrypted, and the key to it is on its way to this device.
  public var isNameLoading = false

  private enum CodingKeys: String, CodingKey {
    case id, sessionID, title, agentName, preview, status, waitingReason, createdAt, updatedAt, lastOutputAt
    case tmuxSessionName, role
  }

  public init(
    id: String, sessionID: String, title: String, agentName: String = "", preview: String = "",
    status: ChatStatus = .unknown, waitingReason: String = "", createdAt: Date? = nil,
    updatedAt: Date? = nil, lastOutputAt: Date? = nil, tmuxSessionName: String? = nil, role: ChatRole = .unspecified
  ) {
    self.id = id
    self.sessionID = sessionID
    self.title = title
    self.agentName = agentName
    self.preview = preview
    self.status = status
    self.waitingReason = waitingReason
    self.createdAt = createdAt
    self.updatedAt = updatedAt
    self.lastOutputAt = lastOutputAt
    self.tmuxSessionName = tmuxSessionName
    self.role = role
  }
}

/// A session's chats and their live state.
public struct ChatList: Sendable, Equatable, Codable {
  public var chats: [Chat]
  /// True while the machine running the session is offline.
  public var isDaemonOffline: Bool
  /// Whether the stream behind this list has sent a change since it opened. Its opening snapshot and
  /// offline marker are not changes: an offline machine's stream sends exactly those and closes.
  public var hasStreamedChange = false

  private enum CodingKeys: String, CodingKey { case chats, isDaemonOffline }

  public init(chats: [Chat] = [], isDaemonOffline: Bool = false) {
    self.chats = chats
    self.isDaemonOffline = isDaemonOffline
  }

  /// The chat to open first: the one asking, else one working, else the first.
  public var defaultChat: Chat? {
    chats.first { $0.status == .question } ?? chats.first { $0.status == .working } ?? newestFirst.first
  }
}

public struct ChatQuestion: Sendable, Hashable, Codable {
  public var id: String
  public var title: String
  public var text: String
  public var options: [String]
  public var isAnswerable: Bool
  public var isMultiSelect: Bool
  public var hasFreeText: Bool
  /// "permission" for a tool approval; empty for an ordinary question.
  public var kind: String
  /// The verbatim command, diff or tool payload a permission asks to approve.
  public var detail: String
  public var warning: String
  /// The top of `detail` was cut off in the terminal capture.
  public var isDetailTruncated: Bool
  /// The boxes the pane already shows ticked, for a question that takes several choices.
  public var selectedOptionIndexes: [Int]
  /// Words someone already typed in the terminal's free-text row.
  public var freeText: String

  public init(
    id: String, title: String = "", text: String, options: [String] = [], isAnswerable: Bool = true,
    isMultiSelect: Bool = false, hasFreeText: Bool = false, kind: String = "", detail: String = "",
    warning: String = "", isDetailTruncated: Bool = false, selectedOptionIndexes: [Int] = [], freeText: String = ""
  ) {
    self.id = id
    self.title = title
    self.text = text
    self.options = options
    self.isAnswerable = isAnswerable
    self.isMultiSelect = isMultiSelect
    self.hasFreeText = hasFreeText
    self.kind = kind
    self.detail = detail
    self.warning = warning
    self.isDetailTruncated = isDetailTruncated
    self.selectedOptionIndexes = selectedOptionIndexes
    self.freeText = freeText
  }

  public var isPermission: Bool { kind == "permission" }

  /// A plan to approve: the one permission that also takes words, as what to change. Its detail is
  /// the plan, in Markdown.
  public var isPlan: Bool { isPermission && hasFreeText }

  /// The last answer a digit can pick.
  public static let maxDigit = 9
  /// Whether the title only names what is asked, as "Retry policy" does over its question. A
  /// permission's title says what it wants to do, and its text only asks whether it may.
  public var isTitleALabel: Bool { !isPermission && !text.isEmpty }

  /// The answer `typed` picks when it is one digit and nothing else, as "2" for the second. Any
  /// other words are an answer of their own, even when they start with a number.
  public func option(forDigit typed: String) -> Int? {
    let words = typed.trimmingCharacters(in: .whitespacesAndNewlines)
    guard isAnswerable, !isMultiSelect, words.count == 1, let digit = Int(words), options.indices.contains(digit - 1)
    else { return nil }
    return digit - 1
  }
}

/// What answers a chat's question: one option, the menu's own typed answer, or several ticked
/// options with optional words.
public enum QuestionAnswer: Sendable, Equatable {
  case option(Int)
  case text(String)
  case choices([Int], text: String)

  /// What a task that offers `options` is told: a task takes its answer as words. Nil for an option it
  /// does not have, and for several.
  public func words(from options: [String]) -> String? {
    switch self {
    case .option(let i): options.indices.contains(i) ? options[i] : nil
    case .text(let said): String(said.prefix(HumanTask.maxAnswer))
    case .choices: nil
    }
  }
}

/// What a sent message's answer says about delivery. The web's `sendNotice` reads the same three
/// fields the same way.
public enum SendOutcome: Sendable, Equatable {
  /// The agent has the message.
  case delivered
  /// It may have gone in, so resending could type it twice.
  case unconfirmed
  /// bossd acted on it itself (a `/boss switch`) and never passed it on.
  case handled(String)
  /// The daemon keeps it and will type it when the terminal can take it; never resend it.
  case held(id: String)

  public static let unconfirmedText =
    "Bossanova could not confirm the agent got the message. Check the chat before resending."

  /// `deliveryState` is the wire enum's raw value; 3 is UNCONFIRMED, 5 HELD.
  public init(delivered: Bool, deliveryState: Int, noticeText: String, heldReplyID: String = "") {
    if delivered {
      self = .delivered
    } else if deliveryState == 5 {
      self = .held(id: heldReplyID)
    } else if deliveryState == 3 {
      self = .unconfirmed
    } else {
      self = .handled(noticeText.isEmpty ? "The agent did not take the message." : noticeText)
    }
  }

  /// What to tell the person, or nil when there is nothing to say.
  public var notice: String? {
    switch self {
    case .delivered, .held: nil
    case .unconfirmed: Self.unconfirmedText
    case .handled(let text): text
    }
  }
}

/// One entry in a chat transcript.
public struct ChatMessage: Sendable, Equatable, Identifiable, Codable {
  public enum Role: String, Sendable, Codable {
    case user, assistant, tool, event, system
  }

  public var id: Int
  public var role: Role
  public var text: String
  public var timestamp: String
  /// For tool steps: the verb ("Read", "Edit") and its object.
  public var stepVerb: String?
  public var stepObject: String?
  public var isError: Bool
  public var question: ChatQuestion?
  /// The transcript's kind for it ("text", "step", "command", "question", "event"); optional so
  /// transcripts stored before it was kept still read.
  public var kind: String?
  /// For tool steps: the agent's short summary of what the call returned.
  public var stepResult: String?
  /// For events: where it came from (github, bossanova, agent) and the page it names.
  public var eventSource: String?
  public var eventURL: String?
  /// For an event that another agent took the chat over.
  public var handover: ChatHandover?
  /// For a user turn that no person wrote.
  public var sender: ChatSender?
  /// For a stretch between agents, folded into this one entry.
  public var agentTurns: AgentTurns?

  public init(
    id: Int, role: Role, text: String, timestamp: String = "", stepVerb: String? = nil,
    stepObject: String? = nil, isError: Bool = false, question: ChatQuestion? = nil, kind: String? = nil,
    stepResult: String? = nil, eventSource: String? = nil, eventURL: String? = nil,
    handover: ChatHandover? = nil, sender: ChatSender? = nil, agentTurns: AgentTurns? = nil
  ) {
    self.id = id
    self.role = role
    self.text = text
    self.timestamp = timestamp
    self.stepVerb = stepVerb
    self.stepObject = stepObject
    self.isError = isError
    self.question = question
    self.kind = kind
    self.stepResult = stepResult
    self.eventSource = eventSource
    self.eventURL = eventURL
    self.handover = handover
    self.sender = sender
    self.agentTurns = agentTurns
  }
}

public struct Transcript: Sendable, Equatable, Codable {
  /// How many of a chat's newest messages a read asks for, as the web's `TRANSCRIPT_LIMIT`. A long
  /// chat's whole transcript is megabytes, read again on every poll; the terminal has all of it.
  public static let readLimit = 400

  public var messages: [ChatMessage]
  /// False when the chat has no transcript yet; `reason` says why.
  public var exists: Bool
  public var reason: String
  /// True until a read answers, so a chat still loading is not mistaken for one with nothing said.
  public var isAwaitingAnswer = false
  /// Replies the daemon keeps for this chat, oldest first. Live only, so never stored.
  public var heldReplies: [HeldReply] = []
  /// A send to this chat may ask to be held. False from a daemon or relay that cannot, which would
  /// refuse the signed request that asked. Live only, so never stored.
  public var canHoldReplies = false

  /// The agents that can take the chat over now, the one with the most left first. Live only.
  public var agentOptions: [ChatAgentOption] = []
  /// The limit the chat's own agent is at. Live only.
  public var agentLimit: ChatAgentLimit?

  /// The replies the daemon holds, or nil when it could not read them: it then lists none and does not
  /// say that it can hold.
  var queue: [HeldReply]? { canHoldReplies || !heldReplies.isEmpty ? heldReplies : nil }

  private enum CodingKeys: String, CodingKey {
    case messages, exists, reason
  }

  public init(
    messages: [ChatMessage] = [], exists: Bool = true, reason: String = "", isAwaitingAnswer: Bool = false,
    heldReplies: [HeldReply] = [], canHoldReplies: Bool = false
  ) {
    self.canHoldReplies = canHoldReplies
    self.heldReplies = heldReplies
    self.messages = messages
    self.exists = exists
    self.reason = reason
    self.isAwaitingAnswer = isAwaitingAnswer
  }

  /// The question the agent last asked, open while its chat waits on one.
  public var lastQuestion: ChatQuestion? { messages.last { $0.question != nil }?.question }

  /// The agent's last words, leaving out the question itself, for whoever answers without
  /// opening the chat; empty where it said none since the person last spoke. After a stretch
  /// between agents they are in it, and only their first line is here.
  public var lastSaid: String {
    for message in messages.reversed() {
      if let turns = message.agentTurns { return turns.lastText }
      if message.role == .user { return "" }
      if message.role == .assistant, message.question == nil, !message.text.isEmpty { return message.text }
    }
    return ""
  }

  /// The value a chat's transcript holds before its first read answers.
  public static let awaitingAnswer = Transcript(exists: false, isAwaitingAnswer: true)
}

/// A machine running bossd. The web calls these daemons.
public struct Machine: Sendable, Equatable, Identifiable, Codable {
  public var id: String
  public var hostname: String
  public var isOnline: Bool
  public var organizationID: String
  public var activeSessions: Int
  /// Whether unverified cloud clients are refused; nil when the backend does not report it.
  public var isEncryptionRequired: Bool?
  /// When a registered machine that is not connected last connected; nil when not recorded.
  public var lastConnectedAt: Date?

  public init(
    id: String, hostname: String, isOnline: Bool, organizationID: String = "", activeSessions: Int = 0,
    isEncryptionRequired: Bool? = nil, lastConnectedAt: Date? = nil
  ) {
    self.id = id
    self.hostname = hostname
    self.isOnline = isOnline
    self.organizationID = organizationID
    self.activeSessions = activeSessions
    self.isEncryptionRequired = isEncryptionRequired
    self.lastConnectedAt = lastConnectedAt
  }
}

public struct Repository: Sendable, Equatable, Identifiable, Codable {
  /// The normalised origin URL, which identifies a repository across machines.
  public var id: String
  public var displayName: String
  public var originURL: String
  public var defaultBranch: String
  public var organizationID: String
  /// Per-machine repository ids, keyed by machine id. A local daemon has one entry.
  public var machineRepoIDs: [String: String]
  /// How each machine looks after pull requests opened elsewhere; none for one too old to.
  public var lookAfter: [String: LookAfter] = [:]
  /// The machines that suggest a merge rule.
  public var suggestingMachineIDs: Set<String> = []

  public init(
    id: String, displayName: String, originURL: String, defaultBranch: String = "main",
    organizationID: String = "", machineRepoIDs: [String: String] = [:]
  ) {
    self.id = id
    self.displayName = displayName
    self.originURL = originURL
    self.defaultBranch = defaultBranch
    self.organizationID = organizationID
    self.machineRepoIDs = machineRepoIDs
  }

  /// A URL git can clone: the origin as recorded, or an https URL when it carries no scheme.
  public var cloneURL: String {
    let origin = originURL.isEmpty ? id : originURL
    return origin.contains("://") || origin.contains("@") ? origin : "https://\(origin)"
  }

  /// The comparable key for an origin URL, as the web's `normalizeOriginUrl` and bosso's
  /// `stream.NormalizeOriginURL` compute it, step for step: lowercase; strip an https, http, ssh
  /// or git scheme; turn a scheme-less `user@host:owner/repo` into `host/owner/repo`; drop a
  /// leading `user@`; trim one trailing `/`, then `.git`.
  public static func key(originURL: String) -> String {
    if originURL.isEmpty { return "" }
    var s = originURL.lowercased()
    var hadScheme = false
    for scheme in ["https://", "http://", "ssh://", "git://"] where s.hasPrefix(scheme) {
      s.removeFirst(scheme.count)
      hadScheme = true
      break
    }
    if !hadScheme, let at = s.firstIndex(of: "@"), let colon = s.firstIndex(of: ":"), at < colon {
      let rest = s[s.index(after: at)...]
      if let c = rest.firstIndex(of: ":") {
        s = String(rest[..<c]) + "/" + String(rest[rest.index(after: c)...])
      } else {
        s = String(rest)
      }
    }
    if let at = s.firstIndex(of: "@") {
      let slash = s.firstIndex(of: "/")
      if slash == nil || at < slash! { s = String(s[s.index(after: at)...]) }
    }
    if s.hasSuffix("/") { s.removeLast() }
    if s.hasSuffix(".git") { s.removeLast(4) }
    return s
  }
}

public struct Organization: Sendable, Equatable, Identifiable, Codable {
  public var id: String
  public var name: String
  public var isPersonal: Bool
  /// Owners see Webhooks and Billing; members do not.
  public var isOwner: Bool
  public var memberCount: Int
  /// Members can see and open each other's sessions.
  public var isMemberSessionSharingEnabled: Bool

  public init(
    id: String, name: String, isPersonal: Bool = false, isOwner: Bool = true, memberCount: Int = 1,
    isMemberSessionSharingEnabled: Bool = false
  ) {
    self.id = id
    self.name = name
    self.isPersonal = isPersonal
    self.isOwner = isOwner
    self.memberCount = memberCount
    self.isMemberSessionSharingEnabled = isMemberSessionSharingEnabled
  }
}

/// The session list as a backend returns it, with any organization it could not read.
public struct SessionList: Sendable, Equatable, Codable {
  public var sessions: [Session]
  public var failedOrganizations: [String]
  /// The list was cleared for another backend that has not answered yet: show it loading, not
  /// empty. Never saved in a snapshot.
  public var isAwaitingAnswer = false

  enum CodingKeys: String, CodingKey { case sessions, failedOrganizations }

  public init(sessions: [Session] = [], failedOrganizations: [String] = [], isAwaitingAnswer: Bool = false) {
    self.sessions = sessions
    self.failedOrganizations = failedOrganizations
    self.isAwaitingAnswer = isAwaitingAnswer
  }
}

/// One step of a session's history.
public struct TimelineStep: Sendable, Equatable, Codable, Identifiable {
  public enum State: String, Sendable, Codable { case pending, done, current, failed }

  public var id: Int
  public var at: Date?
  public var title: String
  public var detail: String
  public var state: State

  public init(id: Int, at: Date?, title: String, detail: String = "", state: State = .done) {
    self.id = id
    self.at = at
    self.title = title
    self.detail = detail
    self.state = state
  }
}

/// What the daemon found at a folder the operator picked to register.
public struct RepoCheck: Sendable, Equatable {
  public var isValid: Bool
  public var error: String
  public var originURL: String
  public var defaultBranch: String

  public init(isValid: Bool, error: String = "", originURL: String = "", defaultBranch: String = "main") {
    self.isValid = isValid
    self.error = error
    self.originURL = originURL
    self.defaultBranch = defaultBranch
  }
}

/// A scheduled job: a prompt an agent runs on a cron schedule in one repository.
public struct ScheduledJob: Sendable, Equatable, Codable, Identifiable {
  public enum LastRun: String, Sendable, Codable { case none, idle, running, failed, gated, gating, waiting }

  public var id: String
  public var machineID: String
  public var machineName: String
  public var repoID: String
  public var name: String
  public var prompt: String
  public var schedule: String
  public var timezone: String
  public var isEnabled: Bool
  public var lastRun: LastRun
  public var lastRunAt: Date?
  public var nextRunAt: Date?
  /// Empty, or `boss-project:<slug>` for a schedule a repository's .boss-project.json defines.
  public var managedBy = ""
  /// The chat each run posts into; empty when each run starts a session.
  public var targetChatID = ""
  /// The chat the daemon holds, so a save names a target only when it changes.
  public var storedTargetChatID = ""
  /// Why the daemon paused the job itself; empty when a person did.
  public var disabledReason = ""
  /// The stored job cancels a run still going, which one that wakes a chat cannot.
  public var cancelsInProgress = false
  /// How many of its runs may work at once; 0 is no limit. A job that skips or cancels keeps to 1.
  public var mostRuns = 1
  /// The limit the daemon holds, so a save sends one only when it changes.
  public var storedMostRuns = 1
  /// Scheduled runs wait while the computer is short of processor or memory.
  public var respectsSystemLoad = false

  /// The limit a save sends. A job that wakes a chat has none: its chat does one thing at a time.
  public var changedMostRuns: Int? { targetChatID.isEmpty && mostRuns != storedMostRuns ? mostRuns : nil }

  /// The limits a form offers, with a stored one the list lacks in its place.
  public static func mostRunsChoices(current: Int) -> [(value: Int, label: String)] {
    let counts = Set([1, 2, 3, 4, 5, 10, current]).subtracting([0]).sorted()
    return counts.map { ($0, String($0)) } + [(0, ScheduleWords.noLimit)]
  }

  /// The target a save names, or nil to leave the daemon's as it is.
  public var changedTargetChatID: String? { targetChatID == storedTargetChatID ? nil : targetChatID }

  /// A schedule from a repository's .boss-project.json, which only that file changes.
  public var isProjectFile: Bool { managedBy.hasPrefix("boss-project:") }

  /// What a fire runs: the skill a prompt names ("/boss-build …" runs boss-build), else empty.
  public var skill: String {
    let p = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
    guard p.hasPrefix("/") else { return "" }
    return String(p.dropFirst().split(whereSeparator: \.isWhitespace).first ?? "")
  }

  /// Common schedules, offered beside the cron field.
  public static let presets: [(label: String, schedule: String)] = [
    ("Every hour", "0 * * * *"), ("Every day at 9:00", "0 9 * * *"), ("Weekdays at 9:00", "0 9 * * 1-5"),
    ("Mondays at 9:00", "0 9 * * 1"), ("Every night at 2:00", "0 2 * * *"),
  ]

  /// The time zone choices: the daemon's own, common zones, this Mac's, and the saved one.
  public static func timezoneChoices(current: String, local: String = TimeZone.current.identifier) -> [String] {
    var seen = Set<String>()
    // The daemon's own zone is the empty value; the rest are listed once each.
    return ["", "UTC", "Asia/Tokyo", "Europe/London", "America/New_York", local, current]
      .filter { seen.insert($0).inserted }
  }

  public init(
    id: String, machineID: String = "", machineName: String = "", repoID: String = "", name: String,
    prompt: String = "", schedule: String, timezone: String = "", isEnabled: Bool = true,
    lastRun: LastRun = .none, lastRunAt: Date? = nil, nextRunAt: Date? = nil, targetChatID: String = ""
  ) {
    self.id = id
    self.machineID = machineID
    self.machineName = machineName
    self.repoID = repoID
    self.name = name
    self.prompt = prompt
    self.schedule = schedule
    self.timezone = timezone
    self.isEnabled = isEnabled
    self.lastRun = lastRun
    self.lastRunAt = lastRunAt
    self.nextRunAt = nextRunAt
    self.targetChatID = targetChatID
  }
}

/// Something agents in an organization should know.
public struct OrganizationNote: Sendable, Equatable, Codable, Identifiable {
  public var id: String
  public var body: String
  public var createdAt: Date?

  public init(id: String, body: String, createdAt: Date? = nil) {
    self.id = id
    self.body = body
    self.createdAt = createdAt
  }

  /// The body the web writes: the title, a blank line, then the detail.
  public static func compose(title: String, detail: String) -> String {
    let head = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let rest = detail.trimmingCharacters(in: .whitespacesAndNewlines)
    return rest.isEmpty ? head : "\(head)\n\n\(rest)"
  }

  /// The first non-blank line, and the rest on one line.
  public var parts: (title: String, detail: String) {
    let lines = body.split(separator: "\n", omittingEmptySubsequences: false).map { $0.trimmingCharacters(in: .whitespaces) }
    guard let i = lines.firstIndex(where: { !$0.isEmpty }) else { return ("", "") }
    let rest = lines[(i + 1)...].filter { !$0.isEmpty }.joined(separator: " ")
    return (lines[i], rest)
  }
}

public struct OrganizationMember: Sendable, Equatable, Codable, Identifiable {
  public var id: String
  public var name: String
  public var email: String
  public var isOwner: Bool
  public var isInvitePending: Bool
  /// Accepted but not yet signed in: still in the Invited band, with nothing left to revoke.
  public var isInviteAccepted: Bool
  public var joinedAt: Date?
  public var lastSeenAt: Date?
  /// What a role change or a removal names the member by; an invitation by its own id.
  public var userID: String
  public var workosMembershipID: String
  public var invitationID: String

  public init(
    id: String, name: String, email: String, isOwner: Bool = false, isInvitePending: Bool = false,
    isInviteAccepted: Bool = false, joinedAt: Date? = nil, lastSeenAt: Date? = nil, userID: String = "",
    workosMembershipID: String = "", invitationID: String = ""
  ) {
    self.id = id
    self.name = name
    self.email = email
    self.isOwner = isOwner
    self.isInvitePending = isInvitePending
    self.isInviteAccepted = isInviteAccepted
    self.joinedAt = joinedAt
    self.lastSeenAt = lastSeenAt
    self.userID = userID
    self.workosMembershipID = workosMembershipID
    self.invitationID = invitationID
  }
}

/// A repository's settings on one machine.
public struct RepoSettings: Sendable, Equatable, Codable {
  public enum MergeStrategy: String, Sendable, Codable, CaseIterable {
    case merge, rebase, squash

    public var label: String {
      switch self {
      case .merge: "Merge commit"
      case .rebase: "Rebase"
      case .squash: "Squash"
      }
    }
  }

  public var displayName: String
  public var mergeStrategy: MergeStrategy
  /// Mark ready when checks pass.
  public var canAutoMerge: Bool
  public var canAutoMergeDependabot: Bool
  public var canAutoRepair: Bool
  public var shouldKeepBranchesCurrent: Bool
  public var shouldArchiveSessionsAfterMerge: Bool
  /// Archive a session a day after its pull request closes unmerged.
  public var shouldArchiveSessionsAfterPrClose: Bool = false
  /// Archive a session with no pull request after 7 idle days.
  public var shouldArchiveIdleSessions: Bool = false
  /// Copy the project's .env files that are not in git into each new session.
  public var shouldCopyEnvFiles: Bool = false
  /// Stack an agent-started session on an older one that changes the same function. nil for a
  /// computer too old to have the switch.
  public var shouldStackSameCode: Bool?
  public var canAutoDeleteBranches: Bool
  public var canAutoRotate: Bool
  public var isTrusted: Bool
  public var setupScript: String
  public var serveScript: String
  /// The daemon sent the scripts sealed and this client cannot open them, so the empty
  /// `setupScript` and `serveScript` are not their values and a save must leave them alone.
  public var hasSealedScripts: Bool
  /// nil for a computer too old to look after any.
  public var lookAfter: LookAfter?
  /// nil for a computer that has not read them. Changed one by one, never by a save.
  public var mergeRules: MergeRules?
  /// The version the server holds; a save names it so a concurrent edit is refused, not lost.
  public var updatedAt: Date?

  public init(
    displayName: String, mergeStrategy: MergeStrategy = .merge, canAutoMerge: Bool = false,
    canAutoMergeDependabot: Bool = false, canAutoRepair: Bool = false, shouldKeepBranchesCurrent: Bool = false,
    shouldArchiveSessionsAfterMerge: Bool = false, canAutoDeleteBranches: Bool = false, canAutoRotate: Bool = false,
    isTrusted: Bool = false, setupScript: String = "", serveScript: String = "", hasSealedScripts: Bool = false,
    updatedAt: Date? = nil
  ) {
    self.displayName = displayName
    self.mergeStrategy = mergeStrategy
    self.canAutoMerge = canAutoMerge
    self.canAutoMergeDependabot = canAutoMergeDependabot
    self.canAutoRepair = canAutoRepair
    self.shouldKeepBranchesCurrent = shouldKeepBranchesCurrent
    self.shouldArchiveSessionsAfterMerge = shouldArchiveSessionsAfterMerge
    self.canAutoDeleteBranches = canAutoDeleteBranches
    self.canAutoRotate = canAutoRotate
    self.isTrusted = isTrusted
    self.setupScript = setupScript
    self.serveScript = serveScript
    self.hasSealedScripts = hasSealedScripts
    self.updatedAt = updatedAt
  }
}

/// Whether an organization's review pages are hosted on Bossanova, and who may open them.
public struct ProofHosting: Sendable, Equatable {
  public var isEnabled: Bool
  /// Anyone with the link, rather than signed-in members only.
  public var isLinkSharingEnabled: Bool

  public init(isEnabled: Bool, isLinkSharingEnabled: Bool) {
    self.isEnabled = isEnabled
    self.isLinkSharingEnabled = isLinkSharingEnabled
  }

  /// What a daemon does with its review pages, as the web words it: its own bucket wins, else
  /// it follows the organization's hosting. Unknown until both reads answer.
  public static func publishing(ownBucket: Bool?, hosting: ProofHosting?, isOnline: Bool) -> String {
    if ownBucket == true { return "Publishing to its own bucket" }
    guard let hosting, ownBucket != nil else { return isOnline ? "Online" : "Offline" }
    return hosting.isEnabled ? "Publishing to Bossanova hosting" : "Not publishing"
  }
}

/// A machine's daemon settings. A field is nil where the backend cannot read or change it.
public struct MachineSettings: Sendable, Equatable, Codable {
  public var name: String?
  public var worktreeBaseDir: String
  public var pollIntervalSeconds: Int
  public var defaultAgent: String
  public var isNotificationsEnabled: Bool?
  public var isAccountRotationEnabled: Bool?
  public var isProofPagesEnabled: Bool?
  public var isErrorTrackingEnabled: Bool
  public var isEventTracingEnabled: Bool
  /// How much Bossanova Cloud may do on this machine; set on the machine itself, read-only here.
  public var cloudControl: String?
  /// It publishes review pages to a bucket of its own rather than Bossanova's hosting.
  public var hasOwnProofBucket: Bool?
  /// Whether unverified cloud clients are refused; nil when the daemon does not report it.
  public var isEncryptionRequired: Bool?
  public var planLeft: PlanLeftSettings?
  /// The agents a person added to it, which it can also lose again.
  public var addedAgents: [AddedAgent]

  public init(
    name: String? = nil, worktreeBaseDir: String = "", pollIntervalSeconds: Int = 0, defaultAgent: String = "",
    isNotificationsEnabled: Bool? = nil, isAccountRotationEnabled: Bool? = nil, isProofPagesEnabled: Bool? = nil,
    isErrorTrackingEnabled: Bool = false, isEventTracingEnabled: Bool = false, cloudControl: String? = nil,
    hasOwnProofBucket: Bool? = nil, isEncryptionRequired: Bool? = nil, addedAgents: [AddedAgent] = []
  ) {
    self.name = name
    self.addedAgents = addedAgents
    self.worktreeBaseDir = worktreeBaseDir
    self.pollIntervalSeconds = pollIntervalSeconds
    self.defaultAgent = defaultAgent
    self.isNotificationsEnabled = isNotificationsEnabled
    self.isAccountRotationEnabled = isAccountRotationEnabled
    self.isProofPagesEnabled = isProofPagesEnabled
    self.isErrorTrackingEnabled = isErrorTrackingEnabled
    self.isEventTracingEnabled = isEventTracingEnabled
    self.cloudControl = cloudControl
    self.hasOwnProofBucket = hasOwnProofBucket
    self.isEncryptionRequired = isEncryptionRequired
  }

  /// Whether the machine takes changes from here; one the cloud may only watch refuses them all,
  /// but for turning on encryption.
  public var isChangeable: Bool {
    ![CloudAccess.viewOnly, .statusOnly].map(\.label).contains(cloudControl)
  }

  /// Said above settings that can only be read.
  public static let readOnlyNote =
    "This computer lets you look from here but change nothing. To change that, choose Full access in Bossanova’s settings on that computer."
}

/// An open pull request a session can start from.
public struct PullRequestOption: Sendable, Equatable, Hashable, Identifiable, Codable {
  public var id: Int { number }
  public var number: Int
  public var title: String
  public var branch: String
  public var author: String
  public var isDraft: Bool
  /// The session already working on it, if any.
  public var sessionID: String?

  public init(number: Int, title: String, branch: String, author: String = "", isDraft: Bool = false, sessionID: String? = nil) {
    self.number = number
    self.title = title
    self.branch = branch
    self.author = author
    self.isDraft = isDraft
    self.sessionID = sessionID
  }
}

/// A tracker issue (Linear, Sentry) a session can start from.
public struct IssueOption: Sendable, Equatable, Hashable, Identifiable, Codable {
  public var id: String
  public var title: String
  public var url: String
  public var branch: String
  public var detail: String
  /// The issue is sealed and this device cannot open it. A session started from it would take the
  /// placeholder for its title, so a picker shows the row and does not let it be chosen.
  public var isUnreadable: Bool

  public init(
    id: String, title: String, url: String = "", branch: String = "", detail: String = "", isUnreadable: Bool = false
  ) {
    self.id = id
    self.title = title
    self.url = url
    self.branch = branch
    self.detail = detail
    self.isUnreadable = isUnreadable
  }

  /// What a picker shows beside the key.
  public var summary: String {
    if isUnreadable { return "\(title). This device cannot open it." }
    return title.isEmpty ? "Title not sent by your computer" : title
  }
}

