import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct TypedDraftTests {
  @Test("A new schedule opens with the words left in it @sessions.AC547202")
  func aNewScheduleOpensWithTheWordsLeftInIt() async throws {
    try await withDependencies { $0.backend = BackendRouter(FakeBackend.preview()) } operation: {
      let model = AppModel(preferences: try #require(UserDefaults(suiteName: "typed-\(UUID().uuidString)")))
      model.draft(.newScheduleName).wrappedValue = "Weekly report"
      model.draft(.newSchedule).wrappedValue = "Say what changed"

      let new = JobEditor(model: model, job: nil) {}
      #expect(new.job.name == "Weekly report")
      #expect(new.job.prompt == "Say what changed")

      let edited = JobEditor(model: model, job: ScheduledJob(id: "j", name: "Morning", schedule: "0 9 * * *")) {}
      #expect(edited.job.name == "Morning")
      #expect(edited.job.prompt.isEmpty)
    }
  }

  @Test func sentWordsAreForgottenButNotOthersTypedSince() async throws {
    try await withDependencies { $0.backend = BackendRouter(FakeBackend.preview()) } operation: {
      let model = AppModel(preferences: try #require(UserDefaults(suiteName: "typed-\(UUID().uuidString)")))
      model[draft: .newSession] = "Fix the login"
      model.forget(.newSession, sent: "Fix the login")
      #expect(model[draft: .newSession].isEmpty)

      model[draft: .newSession] = "Something else"
      model.forget(.newSession, sent: "Fix the login")
      #expect(model[draft: .newSession] == "Something else")
    }
  }
}
