import BossApp
import BossClient
import BossCore
import Dependencies
import Foundation
import Testing
import UserNotifications

@testable import BossMobile

@MainActor
private final class Phone {
  var status = UNAuthorizationStatus.notDetermined
  var answer = UNAuthorizationStatus.authorized
  var isRegistered = false
  var warnings: [String] = []
  var lacksBadge = false
  var badges: [Int] = []

  var system: PushRegistration.System {
    .init(
      status: { self.status },
      ask: { (self.status, self.lacksBadge) = (self.answer, false) }, lacksBadge: { self.lacksBadge }, register: { self.isRegistered = true },
      unregister: { self.isRegistered = false },
      warn: { _, body, session, _ in self.warnings.append("\(session): \(body)") },
      badge: { self.badges.append($0) })
  }
}

@Test @MainActor func aSignedInPhoneRegistersAndWithdraws() async {
  let backend = FakeBackend.preview()
  await withDependencies {
    $0.backend = BackendRouter(backend)
  } operation: {
    let model = AppModel()
    model.notifyWhenNeeded = true
    let phone = Phone()
    let push = PushRegistration(model: model, system: phone.system, isSignedIn: { true })

    await push.refresh()
    #expect(phone.isRegistered)
    await push.received(Data([0xAB, 0x01]))
    #expect(backend.calls.contains { $0.hasPrefix("push on ab01") })

    model.notifyWhenNeeded = false
    await push.refresh()
    #expect(!phone.isRegistered)
    #expect(backend.calls.contains("push off ab01"))
    model.notifyWhenNeeded = true
  }
}

@Test("The icon counts what needs the person, and nothing with notifications off @settings.AC567901") @MainActor
func theIconCountsWhatNeedsThePerson() async {
  await withDependencies {
    $0.backend = BackendRouter(FakeBackend.preview())
  } operation: {
    let model = AppModel()
    model.notifyWhenNeeded = true
    let phone = Phone()
    // Allowed before the app asked for a number.
    (phone.status, phone.lacksBadge) = (.authorized, true)
    let push = PushRegistration(model: model, system: phone.system, isSignedIn: { true })
    await push.refresh()
    #expect(!phone.lacksBadge)

    await push.changed(LiveCard(needs: 18, working: 1, rows: []))
    await push.changed(nil)
    #expect(phone.badges == [18])

    model.notifyWhenNeeded = false
    await push.refresh()
    await push.changed(LiveCard(needs: 17, working: 1, rows: []))
    #expect(phone.badges == [18, 0])
    model.notifyWhenNeeded = true
  }
}

@Test @MainActor func aRefusedPhoneIsNotRegistered() async {
  await withDependencies {
    $0.backend = BackendRouter(FakeBackend.preview())
  } operation: {
    let phone = Phone()
    phone.answer = .denied
    let push = PushRegistration(model: AppModel(), system: phone.system, isSignedIn: { true })
    await push.refresh()
    #expect(!phone.isRegistered)
    #expect(push.isRefused)
  }
}

@Test @MainActor func aTappedNotificationOpensItsSession() {
  withDependencies {
    $0.backend = BackendRouter(FakeBackend.preview())
  } operation: {
    let model = AppModel()
    PushRegistration(model: model, system: Phone().system, isSignedIn: { true }).open(["session_id": "s-question"])
    #expect(model.selectedSessionID == "s-question")
  }
}

@Test("a tap on the alert about a device that was let in opens the devices @device-roster.AC561201") @MainActor
func aTappedDeviceAlertOpensTheDevices() {
  withDependencies {
    $0.backend = BackendRouter(FakeBackend.preview())
  } operation: {
    let model = AppModel()
    PushRegistration(model: model, system: Phone().system, isSignedIn: { true }).open(["screen": "devices"])
    #expect(model.requestedSettingsPage == .devices)
  }
}

@Test("a tapped question opens the chat that asked it @human-tasks.AC557501") @MainActor
func aTappedQuestionOpensTheChatThatAskedIt() async throws {
  let backend = FakeBackend.preview()
  try await withDependencies {
    $0.backend = BackendRouter(backend)
  } operation: {
    let model = AppModel()
    let push = PushRegistration(model: model, system: Phone().system, isSignedIn: { true })
    let asked = try #require(backend.world.sessions.first { $0.need == .answer && !$0.attention.targetChatID.isEmpty })
    // The list on the phone is from before the question, so the session's row says nothing of it.
    var before = asked
    before.attention = Attention(kind: .review, sentence: "")
    push.open(["session_id": asked.id, "need": "answer", "chat_id": "another"])
    model.sessionSelected(before)
    #expect(model.detailTab == .chats)
    #expect(model.selectedChatID == "another")

    // An alert that does not say which chat: the list, read again, does.
    push.open(["session_id": asked.id, "need": "answer"])
    model.sessionSelected(before)
    #expect(model.detailTab == .chats)
    for _ in 0..<200 where model.selectedChatID != asked.attention.targetChatID { try await Task.sleep(for: .milliseconds(10)) }
    #expect(model.selectedChatID == asked.attention.targetChatID)
  }
}

@Test func theExtensionReadsTheTitlesTheAppLeft() throws {
  let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
  try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
  defer { try? FileManager.default.removeItem(at: directory) }
  let session = try #require(FakeBackend.preview().world.sessions.first)
  let titles = SessionTitles(directory: directory)
  titles.save([session])
  #expect(titles.title(of: session.id) == session.displayTitle)
  titles.clear()
  #expect(titles.title(of: session.id) == nil)
}

@Test @MainActor func anAnswerThatDoesNotGoSaysSo() async {
  await withDependencies {
    $0.backend = BackendRouter(UnconfiguredBackend())
  } operation: {
    let phone = Phone()
    let push = PushRegistration(model: AppModel(), system: phone.system, isSignedIn: { true })
    await push.answer(.option(0), sessionID: "gone", chatID: "gone", questionID: "gone")
    #expect(phone.warnings.first?.hasPrefix("gone: Your answer didn’t go through.") == true)
  }
}

@Test("an answer on the notification closes its task once @human-tasks.AC554001") @MainActor func aTaskIsAnsweredInWordsAndOnlyOnce() async throws {
  var world = FakeBackend.World.preview
  let task = HumanTask(id: "t1", chatID: "c-q1", title: "Which plan?", options: ["Pro", "Free"])
  let at = try #require(world.sessions.firstIndex { $0.id == "s-question" })
  world.sessions[at].humanTasks = [task]
  let backend = FakeBackend(world)
  await withDependencies {
    $0.backend = BackendRouter(backend)
  } operation: {
    let phone = Phone()
    let push = PushRegistration(model: AppModel(), system: phone.system, isSignedIn: { true })
    await push.answer(.option(1), to: task, sessionID: "s-question")
    #expect(backend.calls.contains("answer task t1 Free"), "\(backend.calls)")
    #expect(phone.warnings.isEmpty)
    await push.answer(.option(0), to: task, sessionID: "s-question")
    #expect(phone.warnings.first?.contains("already answered") == true, "\(phone.warnings)")
  }
}

@Test("an answer under a borrowed name knows its question @chat.AC546004") func anAnswerUnderABorrowedNameKnowsItsQuestion() throws {
  let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
  try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
  defer { try? FileManager.default.removeItem(at: directory) }
  let slots = NoticeSlots(directory: directory)
  let names = (0..<NoticeSlots.names.count).map { slots.borrow(for: "q\($0)", now: Date(timeIntervalSince1970: Double($0))) }
  #expect(Set(names) == Set(NoticeSlots.names))
  #expect(slots.borrow(for: "q3") == names[3])
  #expect(slots.borrow(for: "another") == names[0], "the one lent longest ago")

  let notice = QuestionNotice(ChatQuestion(id: "another", text: "Which?", options: ["A", "B"]), agent: "Claude")
  let id = QuestionNotice.id(notice.actions[1], for: "another")
  #expect(QuestionNotice.read(actionID: id, about: "another") == ("option:1", true))
  #expect(QuestionNotice.read(actionID: id, about: "q0").isCurrent == false)
}
