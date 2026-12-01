import Foundation
import Synchronization
import Testing

@testable import BossClient

@Suite struct FirstChatTests {
  @Test func aNewSessionsFirstChatCarriesTheComposersMessage() async throws {
    let fake = FakeBackend.preview()
    let session = try #require(fake.world.sessions.first)
    let id = try await fake.startFirstChat(
      sessionID: session.id, firstMessage: "Fix the flaky test", agent: AgentChoice(agent: "codex"))
    #expect(fake.world.chats[session.id]?.contains { $0.id == id } == true)
    #expect(fake.world.transcripts[id]?.messages.first?.text == "Fix the flaky test")
    #expect(fake.calls.contains("newChat \(session.id) chat codex"))
  }

  @Test func onlyNotFoundWaitsForTheRoute() async throws {
    // An offline backend fails at once rather than spending the route wait.
    let started = ContinuousClock.now
    await #expect(throws: BackendError(.offline, "Not connected to bossd or Bossanova Cloud yet")) {
      try await UnconfiguredBackend().startFirstChat(
        sessionID: "s1", firstMessage: "hi", agent: AgentChoice(), routeWait: .seconds(30))
    }
    #expect(ContinuousClock.now - started < .seconds(30))
  }
}

@Suite struct DerivedChatTests {
  /// Answers each record call with the next outcome, keeping the `resume` flags it was asked for.
  final class Recorder: Sendable {
    let state: Mutex<(outcomes: [BackendError?], resumes: [Bool])>
    init(_ outcomes: [BackendError?]) { state = Mutex((outcomes, [])) }
    var resumes: [Bool] { state.withLock { $0.resumes } }
    func record(_ resume: Bool) throws {
      let outcome = state.withLock { s in
        s.resumes.append(resume)
        return s.outcomes.isEmpty ? nil : s.outcomes.removeFirst()
      }
      if let outcome { throw outcome }
    }
  }

  static let notFound = BackendError(.notFound, "chat no longer exists")
  static let conflict = BackendError(.failed, "already exists")

  @Test func aStoppedChatIsResumed() async throws {
    let r = Recorder([nil])
    try await recordDerivedChat { try r.record($0) }
    #expect(r.resumes == [true])
  }

  @Test func onlyAChatThatNeverExistedStartsFresh() async throws {
    let r = Recorder([Self.notFound, nil])
    try await recordDerivedChat { try r.record($0) }
    #expect(r.resumes == [true, false])
  }

  @Test func aFreshStartThatLostARaceResumesTheOtherClientsChat() async throws {
    let r = Recorder([Self.notFound, Self.conflict, nil])
    try await recordDerivedChat { try r.record($0) }
    #expect(r.resumes == [true, false, true])
  }

  @Test func aFailedFreshStartReportsItsOwnError() async throws {
    let r = Recorder([Self.notFound, Self.conflict, Self.notFound])
    await #expect(throws: Self.conflict) { try await recordDerivedChat { try r.record($0) } }
  }

  @Test func otherResumeFailuresAreNotRetriedFresh() async throws {
    let r = Recorder([BackendError(.offline, "offline")])
    await #expect(throws: BackendError(.offline, "offline")) { try await recordDerivedChat { try r.record($0) } }
    #expect(r.resumes == [true])
  }
}
