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
}
