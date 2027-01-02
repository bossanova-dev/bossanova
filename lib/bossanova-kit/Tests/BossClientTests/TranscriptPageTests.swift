import BossCore
import BossProto
import Dependencies
import Foundation
import Sharing
import Testing

@testable import BossClient

@Suite struct TranscriptPageTests {
  private func answer(
    _ texts: [String], revision: String, dropped: Int32 = 0, kept: Int32 = 0
  ) -> Bossanova_V1_ProxyGetChatTranscriptResponse {
    var r = Bossanova_V1_ProxyGetChatTranscriptResponse()
    r.exists = true
    r.messages = texts.map { text in
      var m = Bossanova_V1_ChatMessage()
      m.role = "assistant"
      m.text = text
      return m
    }
    (r.revision, r.droppedMessageCount, r.keptMessageCount) = (revision, dropped, kept)
    return r
  }

  @Test("An answer that sends only what is new is added to the one before @chat.AC556301")
  func newMessagesAreAddedToTheOnesHeld() {
    let first = TranscriptPage(answer(["a", "b", "c"], revision: "r1"))
    let second = TranscriptPage(answer(["C", "d"], revision: "r2", dropped: 1, kept: 1), after: first)
    #expect(second.transcript.messages.map(\.text) == ["b", "C", "d"])
    #expect(second.transcript.messages.map(\.id) == [0, 1, 2])

    let same = TranscriptPage(answer([], revision: "r2"), after: second)
    #expect(same.transcript == second.transcript)

    let whole = TranscriptPage(answer(["z"], revision: "r3"), after: second)
    #expect(whole.transcript.messages.map(\.text) == ["z"])
  }

  /// Without its name the next read asks for the whole transcript, and never adds to one unread.
  @Test func anAnswerThisDeviceCannotOpenIsNotNamed() {
    var sealed = answer([], revision: "r1")
    sealed.sealedBody = Bossanova_V1_SealedBody()
    #expect(TranscriptPage(sealed).revision.isEmpty)
  }

  @Test("The read after a named answer names it and may be held, and the first does neither @chat.AC556301")
  func onlyAReadAfterANamedAnswerWaits() async throws {
    let mac = try SignedMac()
    let named = TranscriptPage(answer(["a"], revision: "r1"))
    for (last, revision, wait) in [(nil, "", 0), (named, "r1", 20_000)] as [(TranscriptPage?, String, Int32)] {
      _ = try await mac.backend.transcript(sessionID: "sess_1", chatID: "chat_1", after: last)
      let request = try #require(mac.requests("ProxyGetChatTranscript").last)
      let sent = try mac.sent(Bossanova_V1_ProxyGetChatTranscriptRequest.self, request)
      #expect(sent.knownRevision == revision)
      #expect(sent.maxWaitMs == wait)
      #expect(try mac.statement(of: request).command == ViewerCommand.getChatTranscript(sent))
    }
  }

  @Test("A chat that agents write in is read again folded, and a stretch by its name @chat.AC572501")
  func aSharedChatIsReadFolded() async throws {
    var shared = answer(["a"], revision: "r1")
    shared.hasAgentTurns_p = true
    let mac = try SignedMac(responses: ["ProxyGetChatTranscript": try shared.serializedData()])
    let first = try await mac.backend.transcript(sessionID: "sess_1", chatID: "chat_1", after: nil)
    _ = try await mac.backend.transcript(sessionID: "sess_1", chatID: "chat_1", after: first)
    _ = try await mac.backend.agentTurns(sessionID: "sess_1", chatID: "chat_1", id: "stretch")
    let requests = mac.requests("ProxyGetChatTranscript")
    let sent = try requests.map { try mac.sent(Bossanova_V1_ProxyGetChatTranscriptRequest.self, $0) }
    #expect(sent.map(\.shouldFoldAgentTurns) == [false, true, true, false])
    #expect(sent.map(\.knownRevision) == ["", "", "r1", ""], "the folded read does not build on the plain one")
    #expect(sent.map(\.agentTurnsID) == ["", "", "", "stretch"])
    for (request, sent) in zip(requests, sent) {
      #expect(try mac.statement(of: request).command == ViewerCommand.getChatTranscript(sent))
    }
  }
}

private struct Page: Sendable {
  var value: Int
  var revision: String
}

@Suite struct FollowedReadTests {
  @Test("Each read names the answer before it, and one asked for afresh drops the read being held @chat.AC556301")
  func aFollowedResourceNamesWhatItHolds() async throws {
    typealias Read = (last: String?, answer: CheckedContinuation<Page, Error>)
    let (asked, ask) = AsyncStream<Read>.makeStream()
    let (told, tell) = AsyncStream<Int?>.makeStream()
    let id = ResourceID("followed")
    let router = BackendRouter(FakeBackend())
    let key = withDependencies {
      $0.backend = router
      $0.readClock = ContinuousClock()
    } operation: {
      RemoteKey<Int>.followed(
        id, orEvery: .milliseconds(20), hold: .seconds(20), value: { (p: Page) in p.value }, revision: { $0.revision }
      ) { _, last in try await withCheckedThrowingContinuation { ask.yield((last?.revision, $0)) } }
    }
    let subscription = key.subscribe(
      context: .initialValue(0),
      subscriber: SharedSubscriber(
        callback: { if case .success(let value) = $0 { tell.yield(value) } }, onLoading: { _ in }))
    defer { subscription.cancel() }
    var reads = asked.makeAsyncIterator()
    var values = told.makeAsyncIterator()

    let first = try #require(await reads.next())
    #expect(first.last == nil)
    first.answer.resume(returning: Page(value: 1, revision: "r1"))
    #expect(await values.next() == 1)

    let held = try #require(await reads.next())
    #expect(held.last == "r1")
    let sentAt = ContinuousClock.now
    router.readAgain(id)
    let fresh = try #require(await reads.next())
    #expect(fresh.last == nil)
    held.answer.resume(returning: Page(value: 9, revision: "r9"))
    fresh.answer.resume(returning: Page(value: 1, revision: "r1"))
    #expect(await values.next() == 1)
    #expect(try #require(router.latest(id, as: Int.self)).askedAt > sentAt)

    let next = try #require(await reads.next())
    next.answer.resume(returning: Page(value: 2, revision: ""))
    #expect(await values.next() == 2)

    // An answer with no name: this computer is asked for everything each time.
    let polled = try #require(await reads.next())
    #expect(polled.last == nil)
    polled.answer.resume(throwing: CancellationError())
  }
}
