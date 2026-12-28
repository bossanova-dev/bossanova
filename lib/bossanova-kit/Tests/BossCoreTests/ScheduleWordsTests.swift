import Foundation
import Testing

@testable import BossCore

/// The web's scheduleWords.parity.test.ts reads the same table.
@Suite struct ScheduleWordsTests {
  struct Table: Decodable {
    var words: [String: String]
    var skipLabels: [String: String]
    var disabledReasons: [String: String]
    var refusals: [String: String]
  }

  @Test func wordsMatchTheSharedTable() throws {
    let url = try #require(Bundle.module.url(forResource: "Fixtures/schedule-words", withExtension: "json"))
    let table = try JSONDecoder().decode(Table.self, from: Data(contentsOf: url))
    let words = [
      "noSchedules": ScheduleWords.noSchedules,
      "runModeTitle": ScheduleWords.runModeTitle, "startSession": ScheduleWords.startSession,
      "wakeChat": ScheduleWords.wakeChat, "whereSession": ScheduleWords.whereSession,
      "whereChat": ScheduleWords.whereChat, "chatTitle": ScheduleWords.chatTitle, "chatHelp": ScheduleWords.chatHelp,
      "chooseRepository": ScheduleWords.chooseRepository, "loadingChats": ScheduleWords.loadingChats,
      "noChats": ScheduleWords.noChats, "chooseChat": ScheduleWords.chooseChat, "unlistedChat": ScheduleWords.unlistedChat,
      "chatPromptHelp": ScheduleWords.chatPromptHelp, "deleteChatSchedule": ScheduleWords.deleteChatSchedule,
      "deleteSessionSchedule": ScheduleWords.deleteSessionSchedule, "postedIntoChat": ScheduleWords.postedIntoChat,
      "runFailed": ScheduleWords.runFailed,
      "runOffline": ScheduleWords.runOffline,
      "pauseFailed": ScheduleWords.pauseFailed,
      "pauseOffline": ScheduleWords.pauseOffline,
      "resumeFailed": ScheduleWords.resumeFailed,
      "resumeOffline": ScheduleWords.resumeOffline,
      "chatArchived": ScheduleWords.chatArchived,
      "chatMissing": ScheduleWords.chatMissing,
      "chatUnwakeable": ScheduleWords.chatUnwakeable,
      "scheduleMissing": ScheduleWords.scheduleMissing,
      "notPermitted": ScheduleWords.notPermitted,
      "targetRefused": ScheduleWords.targetRefused,
      "limitTitle": ScheduleWords.limitTitle, "limitHelp": ScheduleWords.limitHelp, "noLimit": ScheduleWords.noLimit,
      "loadTitle": ScheduleWords.loadTitle, "loadHelp": ScheduleWords.loadHelp, "waiting": ScheduleWords.waiting,
      "limitsDropped": ScheduleWords.limitsDropped,
    ]
    #expect(words == table.words)
    #expect(ScheduleWords.skipLabels == table.skipLabels)
    #expect(ScheduleWords.disabledReasons == table.disabledReasons)
    for (raw, shown) in table.refusals { #expect(ScheduleWords.refusal(raw) == shown) }
  }

  @Test func aLineNamesTheChatItWakes() {
    var job = ScheduledJob(id: "j", name: "n", schedule: "0 9 * * *")
    let when = "Daily at 09:00"
    #expect(ScheduleWords.line(job, chat: "Lead") == when)
    job.targetChatID = "c"
    #expect(ScheduleWords.line(job, chat: "Lead") == "\(when), wakes Lead")
    #expect(ScheduleWords.line(job, chat: nil) == "\(when), wakes a chat")
  }

  @Test func onlyAChangedTargetIsSaved() {
    var job = ScheduledJob(id: "j", name: "n", schedule: "@daily", targetChatID: "a")
    job.storedTargetChatID = "a"
    #expect(job.changedTargetChatID == nil)
    job.targetChatID = ""
    #expect(job.changedTargetChatID == "")
  }

  @Test func onlyAChangedLimitIsSavedAndAStoredOneStaysOffered() {
    var job = ScheduledJob(id: "j", name: "n", schedule: "@daily")
    #expect(job.changedMostRuns == nil)
    job.mostRuns = 3
    #expect(job.changedMostRuns == 3)
    job.targetChatID = "c"
    #expect(job.changedMostRuns == nil)
    #expect(ScheduledJob.mostRunsChoices(current: 7).map(\.label) == ["1", "2", "3", "4", "5", "7", "10", "No limit"])
  }

  @Test func aScheduleWakesOnlyChatsAutomationKeeps() {
    let session = Session(id: "s", title: "Lead the release", repoID: "r", daemonID: "d")
    let chats = [
      Chat(id: "build", sessionID: "s", title: "Build", role: .build),
      Chat(id: "mine", sessionID: "s", title: "", role: .person),
      Chat(id: "lead", sessionID: "s", title: "Lead the release", role: .coordinator),
    ]
    let found = WakeableChat.sorted(WakeableChat.list(chats, in: session))
    #expect(found.map(\.id) == ["lead", "mine"])
    #expect(found.map(\.label) == ["Lead the release", "New chat · Lead the release"])
    #expect(WakeableChat.preferred(Array(found.reversed()))?.id == "lead")
  }

  @Test func runNowSaysWhatHappened() {
    var job = ScheduledJob(id: "j", name: "nightly", schedule: "@daily")
    #expect(ScheduleWords.ran(job, skipped: nil) == "Started nightly")
    #expect(ScheduleWords.ran(job, skipped: "chat_busy") == "Not started: the chat is busy")
    job.storedTargetChatID = "c"
    #expect(ScheduleWords.ran(job, skipped: nil) == "Posted into the chat")
  }

  @Test func onlyAJobOnTheSessionsMachineWakesIt() {
    let session = Session(id: "s", title: "Lead", repoID: "r", daemonID: "d")
    let chats = [WakeableChat(id: "c", label: "Lead", role: .coordinator)]
    let here = ScheduledJob(id: "j", machineID: "d", name: "n", schedule: "@daily", targetChatID: "c")
    var elsewhere = here
    elsewhere.machineID = "other"
    var startsSessions = here
    startsSessions.targetChatID = ""
    #expect(WakeableChat.isWoken(chats, of: session, by: here))
    #expect(!WakeableChat.isWoken(chats, of: session, by: elsewhere))
    #expect(!WakeableChat.isWoken(chats, of: session, by: startsSessions))
  }
}
