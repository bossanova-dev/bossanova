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

  var system: PushRegistration.System {
    .init(
      status: { self.status }, ask: { self.status = self.answer }, register: { self.isRegistered = true },
      unregister: { self.isRegistered = false },
      warn: { _, body, session in self.warnings.append("\(session): \(body)") })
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
