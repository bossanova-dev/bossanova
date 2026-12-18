import BossProto
import Testing

@testable import BossDaemon

@Suite struct LocalDaemonTranscriptTests {
  /// The local read is bounded as the cloud one is: a long chat's whole transcript is megabytes
  /// the Chats view folds on every poll.
  @Test func transcriptRequestAsksForOnlyTheNewestMessages() {
    let req = LocalDaemonBackend.transcriptRequest(sessionID: "s1", chatID: "c1")
    #expect(req.sessionID == "s1")
    #expect(req.agentSessionID == "c1")
    #expect(req.shouldIncludeActivity)
    #expect(req.maxMessages == 400)
  }
}
