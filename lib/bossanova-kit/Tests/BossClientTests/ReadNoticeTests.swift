import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossApp
@testable import BossClient

@MainActor
@Suite(.timeLimit(.minutes(1))) struct ReadNoticeTests {
  private let clock = ManualClock()

  private var notice: ReadNotice {
    withDependencies { $0.readClock = clock } operation: { ReadNotice() }
  }

  private func failing(_ kind: BackendError.Kind = .offline, lastAnswer: Date? = nil) -> ReadHealth {
    ReadHealth(failure: BackendError(kind, "why"), lastAnswer: lastAnswer)
  }

  @Test("A blip shows nothing, then the words appear, then Try again @sessions.AC306203")
  func aBlipShowsNothingThenTheWordsThenRetry() async throws {
    let notice = notice
    notice.update(failing())
    await clock.sleeping(ReadNotice.appearsAfter)
    clock.advance(by: .milliseconds(1999))
    #expect(notice.stage == .hidden)

    clock.advance(by: .milliseconds(1))
    await clock.sleeping(.seconds(8))
    // `await timer.value` ignores the time limit, so nothing waits on it unless this holds.
    try #require(clock.pending == [.seconds(8)])
    #expect(notice.stage == .reconnecting)

    // Failing again does not start the wait over.
    let timer = notice.timer
    notice.update(failing())
    try #require(notice.timer == timer)
    clock.advance(by: .milliseconds(7999))
    #expect(notice.stage == .reconnecting)
    clock.advance(by: .milliseconds(1))
    await notice.timer?.value
    #expect(notice.stage == .retry)

    notice.update(ReadHealth(lastAnswer: Date()))
    #expect(notice.stage == .hidden)
  }

  @Test func anAnswerBeforeTheDelayShowsNothing() async throws {
    let notice = notice
    notice.update(failing())
    let first = notice.timer
    await clock.sleeping(ReadNotice.appearsAfter)
    notice.update(ReadHealth(lastAnswer: Date()))
    try #require(first?.isCancelled == true)
    await first?.value
    clock.advance(by: .seconds(60))
    #expect(notice.stage == .hidden)
    #expect(clock.pending.isEmpty)
  }

  @Test func theWordsAreTheWebsWithTheAgeOfTheRows() {
    let notice = notice
    notice.update(failing(lastAnswer: Date().addingTimeInterval(-300)))
    #expect(notice.state(daemon: nil) == .reconnecting)
    #expect(notice.text(.reconnecting) == "Reconnecting… Showing data from 5m ago.")
  }

  @Test func rowsNeverAnsweredHaveNoAge() {
    let notice = notice
    notice.update(failing())
    #expect(notice.text(.reconnecting) == "Reconnecting…")
  }

  @Test func theAgeIsTheWebsBuckets() {
    let now = Date()
    let ages = [0.0, 59, 60, 3599, 3600, 7300].map { ConnectionState.staleness(since: now - $0, at: now) }
    #expect(
      ages == [
        " Showing data from just now.", " Showing data from just now.", " Showing data from 1m ago.",
        " Showing data from 59m ago.", " Showing data from 1h ago.", " Showing data from 2h ago.",
      ])
  }

  @Test func aRefusalSaysWhyAndAStoppedBossdSaysSo() {
    let notice = notice
    notice.update(failing(.unauthenticated))
    #expect(notice.state(daemon: nil) == .failed("why"))
    #expect(notice.text(.failed("why")) == "why")
    #expect(notice.state(daemon: .starting) == .starting)
  }

  @Test func theSessionsReadDrivesTheModelsNotice() async throws {
    let fake = FakeBackend(.preview)
    fake.fail(with: BackendError(.offline, "offline"))
    let router = BackendRouter(fake, resume: ResumeSignal())
    let model = withDependencies {
      $0.backend = router
      $0.readClock = clock
    } operation: {
      AppModel(preferences: UserDefaults(suiteName: "notice-\(UUID().uuidString)")!)
    }
    model.startFollowingSessionsRead()

    router.failed(ResourceID("sessions"), BackendError(.offline, "offline"), generation: 0)
    await clock.sleeping(ReadNotice.appearsAfter)
    clock.advance(by: ReadNotice.appearsAfter)
    await clock.sleeping(.seconds(8))

    #expect(model.sessionsNotice.stage == .reconnecting)
    // This Mac's bossd says nothing about reads that are not of it.
    model.daemon = AppModel.DaemonInfo(phase: .starting, isManagedByApp: true)
    #expect(model.sessionsConnection == .reconnecting)
    router.set(FakeBackend(.preview, crossesNetwork: false))
    #expect(model.sessionsConnection == .starting)
  }
}
