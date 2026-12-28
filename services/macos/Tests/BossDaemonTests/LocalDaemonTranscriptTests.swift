import BossClient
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
    #expect(req.knownRevision.isEmpty && req.maxWaitMs == 0)
  }

  @Test("The read after a named answer waits for something newer @chat.AC556301")
  func aReadAfterANamedAnswerWaits() {
    var answer = Bossanova_V1_GetChatTranscriptResponse()
    answer.revision = "r1"
    let req = LocalDaemonBackend.transcriptRequest(sessionID: "s1", chatID: "c1", after: TranscriptPage(answer))
    #expect(req.knownRevision == "r1")
    #expect(req.maxWaitMs == TranscriptPage.holdMilliseconds)
  }
}

@Suite struct LocalDaemonResumeTests {
  /// So a change of network leaves its reads alone: they never leave this Mac.
  @Test("Reads of this Mac's bossd do not cross the network @sessions.AC306201")
  func theLocalDaemonDoesNotCrossTheNetwork() {
    #expect(!LocalDaemonBackend(endpoint: DaemonEndpoint(socketPath: "/nonexistent/bossd.sock")).crossesNetwork)
  }
}
