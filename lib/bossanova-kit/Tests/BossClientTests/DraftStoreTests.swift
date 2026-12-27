import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossApp

@MainActor @Suite struct DraftStoreTests {
  private let store = DraftStore(url: FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID()).json"))

  private func model() -> AppModel {
    withDependencies { $0.backend = BackendRouter(FakeBackend.preview()) } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "drafts-\(UUID())")!)
      model.draftStore = store
      return model
    }
  }

  @Test func draftsOutliveTheApp() async throws {
    defer { store.clear() }
    let first = model()
    first[draft: .reply(chatID: "c1")] = "Half a thought"
    first[draft: .newSession] = "Fix the flaky test"
    await first.draftSave?.value

    let second = model()
    #expect(second.replyDrafts["c1"] == "Half a thought")
    #expect(second[draft: .newSession] == "Fix the flaky test")

    second[draft: .newSession] = ""
    await second.draftSave?.value
    #expect(try store.read() == ["c1": "Half a thought"])
  }

  @Test func signingOutLeavesNoDrafts() async throws {
    let model = model()
    model[draft: .sendBack("s1")] = "Keep the old name"
    await model.draftSave?.value
    model.forgetDrafts()
    #expect(try store.read() == [:])
    #expect(!FileManager.default.fileExists(atPath: store.url.path))
  }

  @Test func aDraftLeftAloneIsDroppedInTime() throws {
    defer { store.clear() }
    let start = Date(timeIntervalSinceReferenceDate: 820_000_000)
    store.save(["old": "a", "new": "b"], now: start)
    store.save(["old": "a", "new": "b, and more"], now: start.addingTimeInterval(20 * 86400))
    #expect(try store.read(now: start.addingTimeInterval(31 * 86400)) == ["new": "b, and more"])
  }
}
