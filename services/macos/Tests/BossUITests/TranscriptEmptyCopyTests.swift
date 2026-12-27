import BossClient
import BossCore
import Dependencies
import Foundation
import Sharing
import Testing

@testable import BossApp
@testable import BossUI

/// An empty conversation must not say the agent said nothing when the read has not answered yet,
/// or answered with why it holds no transcript: a daemon miss, or one this Mac cannot open.
@MainActor
@Suite struct TranscriptEmptyCopyTests {
  func transcriptView(_ transcripts: [String: Transcript], chatID: String, _ body: @MainActor (TranscriptView) async throws -> Void)
    async throws
  {
    var world = FakeBackend.design.world
    world.transcripts = transcripts
    let session = try #require(world.sessions.first)
    var chat = try #require(world.chats[session.id]?.first)
    chat.id = chatID
    try await withDependencies {
      $0.backend = BackendRouter(FakeBackend(world))
      $0.date = .constant(FakeBackend.designNow)
    } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "empty-copy-\(UUID().uuidString)")!)
      try await body(TranscriptView(session: session, chat: chat, model: model))
    }
  }

  func answered(_ view: TranscriptView) async throws {
    for _ in 0..<400 where view.transcript.isAwaitingAnswer { try await Task.sleep(for: .milliseconds(10)) }
    try #require(!view.transcript.isAwaitingAnswer, "the read answers")
  }

  /// The transcript key holds `.awaitingAnswer` until a read answers (KeysTests).
  @Test func aChatWhoseReadHasNotAnsweredIsLoading() {
    #expect(TranscriptView.isLoading(.awaitingAnswer, loadError: nil))
    #expect(!TranscriptView.isLoading(.awaitingAnswer, loadError: CancellationError()))
    #expect(!TranscriptView.isLoading(Transcript(messages: [], exists: false), loadError: nil))
    let saved = Transcript(messages: [ChatMessage(id: 0, role: .assistant, text: "saved")], isAwaitingAnswer: true)
    #expect(!TranscriptView.isLoading(saved, loadError: nil))
  }

  @Test func aReadThatAnsweredWithAReasonShowsTheReason() async throws {
    let id = "miss-\(UUID().uuidString)"
    let reason = "This transcript is end-to-end encrypted. This Mac can read it once it is a verified device."
    try await transcriptView([id: Transcript(messages: [], exists: false, reason: reason)], chatID: id) { view in
      try await answered(view)
      #expect(view.emptyTranscriptCopy == reason)
    }
  }

  @Test func aChatWithNothingSaidAndNoReasonInvitesTheFirstMessage() async throws {
    let id = "empty-\(UUID().uuidString)"
    try await transcriptView([id: Transcript(messages: [], exists: false)], chatID: id) { view in
      try await answered(view)
      #expect(view.emptyTranscriptCopy == TranscriptView.emptyChatCopy)
    }
  }

  @Test func aTranscriptCutToItsNewestMessagesSaysEarlierTurnsAreNotShown() async throws {
    let full = (0..<Transcript.readLimit).map { ChatMessage(id: $0, role: .assistant, text: "turn \($0)") }
    let cutID = "cut-\(UUID().uuidString)"
    let shortID = "short-\(UUID().uuidString)"
    let transcripts = [cutID: Transcript(messages: full), shortID: Transcript(messages: Array(full.prefix(3)))]
    try await transcriptView(transcripts, chatID: cutID) { view in
      try await answered(view)
      #expect(view.isCutToNewest)
    }
    try await transcriptView(transcripts, chatID: shortID) { view in
      try await answered(view)
      #expect(!view.isCutToNewest)
    }
  }
}
