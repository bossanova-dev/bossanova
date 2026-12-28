import BossCore
import BossProto
import Testing

@testable import BossClient

@Suite struct ProtoMappingTests {
  @Test func theOrchestratorDesignationReachesTheSession() {
    var p = Bossanova_V1_Session()
    p.id = "s"
    #expect(!Session(p).isOrchestrator)
    p.isOrchestrator = true
    #expect(Session(p).isOrchestrator)
  }

  @Test("a session with a chat at work is working, whatever its daemon calls it @sessions.AC551101")
  func aSessionWithAChatAtWorkIsWorkingWhateverItsDaemonCallsIt() {
    var p = Bossanova_V1_Session()
    p.id = "s"
    p.displayLabel = "usage-limited"
    p.attention.kind = .inProgress
    (p.attention.progressLabel, p.attention.statusPhrase) = ("idle", "idle")
    (p.chatCount, p.workingChatCount) = (14, 0)
    #expect(Session(p).group == .idle)
    #expect(Session(p).status == SessionStatus(text: "idle", intent: .muted))

    p.workingChatCount = 4
    #expect(Session(p).group == .working)
    #expect(Session(p).status == SessionStatus(text: "working", intent: .success, spinner: true))
  }
}
