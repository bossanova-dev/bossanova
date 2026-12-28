import Foundation

/// The words for a schedule that wakes a chat. The web shows the same ones
/// (services/web/src/features/cron/lib/scheduleWords.ts);
/// Tests/BossCoreTests/Fixtures/schedule-words.json holds both to one table.
public enum ScheduleWords {
  public static let noSchedules = "No schedules yet. A schedule starts an agent at a set time, such as a report every weekday morning."
  public static let runModeTitle = "What each run does"
  public static let startSession = "Start a new session"
  public static let wakeChat = "Wake an existing chat"
  public static let whereSession = "Where the session starts"
  public static let whereChat = "Where the chat is"
  public static let chatTitle = "Chat"
  public static let chatHelp = "A coordinator chat, or one a person opened, in a session on this computer that is not archived."
  public static let chooseRepository = "Choose a repository first"
  public static let loadingChats = "Loading chats…"
  public static let noChats = "No chats to wake"
  public static let chooseChat = "Choose a chat"
  public static let unlistedChat = "Unlisted chat"
  public static let chatPromptHelp = "Posted into the chat as a new message on each run, under the run’s date."
  public static let deleteChatSchedule = "It stops posting into the chat. Messages already posted stay."
  public static let deleteSessionSchedule = "It stops starting sessions. Sessions it already started stay."
  public static let postedIntoChat = "Posted into the chat"
  public static let runFailed = "Couldn’t run the schedule. Try again."
  public static let runOffline = "Couldn’t run the schedule. Check that the computer is online and try again."
  public static let pauseFailed = "Couldn’t pause the schedule. Try again."
  public static let pauseOffline = "Couldn’t pause the schedule. Check that the computer is online and try again."
  public static let resumeFailed = "Couldn’t resume the schedule. Try again."
  public static let resumeOffline = "Couldn’t resume the schedule. Check that the computer is online and try again."
  public static let chatArchived = "The schedule’s chat is in an archived session. Choose another chat."
  public static let chatMissing = "The schedule’s chat no longer exists. Choose another chat."
  public static let chatUnwakeable = "That chat can’t be woken on a schedule. Choose another chat."
  public static let scheduleMissing = "This schedule no longer exists."
  public static let notPermitted = "You don’t have permission to do this. Ask an organization admin."
  public static let targetRefused = "The computer couldn’t check this from the cloud. Try it on the computer."
  public static let limitTitle = "Most runs at once"
  public static let limitHelp = "Counts only runs that are still working, not ones ready for review."
  public static let noLimit = "No limit"
  public static let loadTitle = "Respect system load"
  public static let loadHelp = "Wait to start a run while the computer is short of processor or memory."
  public static let waiting = "Waiting, computer is busy"
  public static let limitsDropped = "This computer’s Bossanova is too old to limit a schedule’s runs. Update it, then set the limits again."

  /// Why a run was not started, by the daemon's code.
  public static let skipLabels = [
    "gated": "blocked by gate command",
    "gate_failed": "the gate command could not run; check the computer’s log",
    "overlap_prev_active": "previous run still active",
    "max_concurrent_runs": "the most runs at once are already working",
    "disabled": "job is paused",
    "chat_busy": "the chat is busy",
    "chat_draft_pending": "the chat has unsent text in its input box",
    "target_gone": "the chat is gone, so the job is now paused",
  ]

  /// Why the daemon paused a job itself, by its code.
  public static let disabledReasons = [
    "target_session_archived": "the target chat’s session was archived",
    "target_session_deleted": "the target chat’s session was deleted",
    "target_chat_missing": "the target chat no longer exists",
  ]

  public static func notStarted(_ code: String) -> String { "Not started: \(skipLabels[code] ?? code)" }

  /// What "Run now" did: a skip's reason, a post into the chat, or a started session.
  public static func ran(_ job: ScheduledJob, skipped: String?) -> String {
    if let skipped { return notStarted(skipped) }
    return job.storedTargetChatID.isEmpty ? "Started \(job.name)" : postedIntoChat
  }

  /// Refusals written for a log, not for a person, and what is shown instead.
  private static let rawRefusals = [
    (#"the session of chat \S+ is archived"#, chatArchived),
    (#"the session of chat \S+ no longer exists|no chat \S+ on this machine"#, chatMissing),
    (#"chat \S+ (cannot be woken|belongs to another repository)"#, chatUnwakeable),
    (#"cron job .*not found"#, scheduleMissing),
    (#"permission \S+ required"#, notPermitted),
    (#"cloud command target could not be authorized"#, targetRefused),
  ]

  /// A refusal's own words, or a plain sentence where they were written for a log.
  public static func refusal(_ message: String) -> String {
    rawRefusals.first { message.range(of: $0.0, options: .regularExpression) != nil }?.1 ?? message
  }

  public static func pausedBecause(_ code: String) -> String { "Paused because \(disabledReasons[code] ?? code)." }

  /// The words where they start a row or line; in mid-line they stay lower case.
  public static func startingWords(_ words: String) -> String { words.prefix(1).uppercased() + words.dropFirst() }

  /// A row's schedule in words, then the chat it wakes; "a chat" when its title is not read.
  public static func line(_ job: ScheduledJob, chat: String?) -> String {
    let when = startingWords(ScheduleDescription.describe(job.schedule, timezone: job.timezone))
    return job.targetChatID.isEmpty ? when : "\(when), wakes \(chat ?? "a chat")"
  }
}

/// A chat a schedule can wake, named by the id the job stores.
public struct WakeableChat: Sendable, Equatable, Identifiable {
  public var id: String
  public var label: String
  public var role: ChatRole

  public init(id: String, label: String, role: ChatRole) {
    self.id = id
    self.label = label
    self.role = role
  }

  /// A session's chats a schedule can wake: the ones automation never replaces.
  public static func list(_ chats: [Chat], in session: Session) -> [WakeableChat] {
    chats
      .filter { $0.role == .coordinator || $0.role == .person }
      .map { chat in
        let title = chat.title.isEmpty ? "New chat" : chat.title
        let label = session.title.isEmpty || session.title == title ? title : "\(title) · \(session.title)"
        return WakeableChat(id: chat.id, label: label, role: chat.role)
      }
  }

  /// By label, as the picker lists them.
  public static func sorted(_ chats: [WakeableChat]) -> [WakeableChat] {
    chats.sorted { $0.label.localizedStandardCompare($1.label) == .orderedAscending }
  }

  /// Whether a job posts into one of these chats of the session.
  public static func isWoken(_ chats: [WakeableChat], of session: Session, by job: ScheduledJob) -> Bool {
    job.machineID == session.daemonID && chats.contains { $0.id == job.targetChatID }
  }

  /// The chat a new schedule for a session starts with: its coordinator, else one a person opened.
  public static func preferred(_ chats: [WakeableChat]) -> WakeableChat? {
    chats.first { $0.role == .coordinator } ?? chats.first
  }
}
