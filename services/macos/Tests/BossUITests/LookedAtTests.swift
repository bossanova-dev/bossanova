import AppKit
import BossCore
import Foundation
import SwiftUI
import Testing

@testable import BossClient
@testable import BossUI

@MainActor
@Suite struct LookedAtTests {
  @Test func aSessionIsNewUntilItIsLookedAtAndNothingIsOnTheFirstDay() throws {
    let defaults = try #require(UserDefaults(suiteName: "looks-\(UUID().uuidString)"))
    let looks = LookedAt(defaults)
    let old = Session(id: "old", title: "Old", updatedAt: Date(timeIntervalSinceNow: -60))
    var changed = Session(id: "a", title: "A", updatedAt: Date(timeIntervalSinceNow: 60))
    #expect(!looks.hasNews(old), "from before this Mac kept count")
    #expect(looks.hasNews(changed))

    looks.look("a", Date(timeIntervalSinceNow: 61))
    #expect(!looks.hasNews(changed))
    #expect(!LookedAt(defaults).hasNews(changed), "kept over a relaunch")

    changed.agentActiveAt = Date(timeIntervalSinceNow: 120)
    #expect(looks.hasNews(changed))
    changed.hasActiveChat = true
    #expect(!looks.hasNews(changed), "still working")
  }

  @Test func theLineStandsOverTheFirstThingTheAgentSaidSince() {
    func said(_ id: Int, _ role: ChatMessage.Role, _ time: String) -> ChatMessage {
      ChatMessage(id: id, role: role, text: "\(id)", timestamp: "2026-01-02T\(time):00Z")
    }
    let blocks = TranscriptFolding.blocks(
      [said(0, .user, "09:00"), said(1, .assistant, "09:01"), said(2, .user, "10:00"), said(3, .assistant, "10:01")], role: .person)
    let since = TranscriptFolding.time("2026-01-02T09:30:00Z")
    #expect(TranscriptFolding.firstNew(blocks, since: since) == "prose-2026-01-02T10:01:00Z")
    #expect(TranscriptFolding.firstNew(blocks, since: nil) == nil)
  }

  @Test("An agent that only works, with nothing to read yet, marks nothing @chat.AC566402")
  func aFoldOfWorkIsNoNews() {
    func said(_ id: Int, _ role: ChatMessage.Role, _ time: String) -> ChatMessage {
      ChatMessage(id: id, role: role, text: "\(id)", timestamp: "2026-01-02T\(time):00Z")
    }
    let messages = [said(0, .user, "09:00"), said(1, .assistant, "09:01"), said(2, .user, "10:00"), said(3, .tool, "10:01")]
    let since = TranscriptFolding.time("2026-01-02T09:30:00Z")
    let working = TranscriptFolding.blocks(messages, role: .person, running: true)
    #expect(TranscriptFolding.newestNews(working) == TranscriptFolding.time("2026-01-02T09:01:00Z"))
    #expect(TranscriptFolding.firstNew(working, since: since) == nil)
    let answered = TranscriptFolding.blocks(messages + [said(4, .assistant, "10:02")], role: .person)
    #expect(TranscriptFolding.firstNew(answered, since: since) == "work-2026-01-02T10:01:00Z", "the work that led to it")
  }

  @Test("A chat opened again marks what its first fresh read brings, not what was kept from last time @chat.AC567701")
  func aChatOpenedAgainWaitsForAFreshRead() async throws {
    @MainActor final class Shown: ObservableObject {
      @Published var transcript: Transcript
      @Published var since: Date?
      var hasAppeared = false
      init(_ transcript: Transcript) { self.transcript = transcript }
    }
    struct Host: View {
      @ObservedObject var shown: Shown
      let chat: Chat
      let router: BackendRouter
      let openedAt = Date()
      var body: some View {
        Text("chat").modifier(
          FindsNew(transcript: shown.transcript, chat: chat, sessionID: "s", router: router, openedAt: openedAt, isWatching: { true }, since: $shown.since)
        )
        .onAppear { shown.hasAppeared = true }
      }
    }
    func said(_ id: Int, _ time: String) -> ChatMessage {
      ChatMessage(id: id, role: .assistant, text: "\(id)", timestamp: "2026-01-02T\(time):00Z")
    }
    let router = BackendRouter(FakeBackend())
    func answer(_ transcript: Transcript) {
      router.answered(.transcript("s", "pill"), transcript, askedAt: .now, generation: router.generation)
    }
    func eventually(_ isTrue: () -> Bool) async throws {
      for _ in 0..<500 where !isTrue() { try await Task.sleep(for: .milliseconds(20)) }
    }
    let kept = Transcript(messages: [said(0, "09:00")], exists: true)
    let looked = try #require(TranscriptFolding.time("2026-01-02T09:00:00Z"))
    answer(kept)
    LookedAt.shared.look("chat:pill", looked)

    let shown = Shown(kept)
    let window = NSWindow(contentRect: .init(x: 0, y: 0, width: 100, height: 100), styleMask: [], backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    window.contentView = NSHostingView(rootView: Host(shown: shown, chat: Chat(id: "pill", sessionID: "s", title: "Pill"), router: router))
    window.orderFront(nil)
    defer { window.close() }
    try await eventually { shown.hasAppeared }
    #expect(shown.since == nil)
    let fresh = Transcript(messages: [said(0, "09:00"), said(1, "09:30")], exists: true)
    answer(fresh)
    shown.transcript = fresh
    try await eventually { shown.since != nil }
    #expect(shown.since == looked)
    #expect(LookedAt.shared.at("chat:pill") == TranscriptFolding.time("2026-01-02T09:30:00Z"))
  }

  @Test("What comes while the person watches is not new @chat.AC567701")
  func onlyTheFirstReadAfterArrivingHasNews() {
    let came = Date()
    var arrival = Arrival(at: came, looked: came - 60)
    #expect(arrival.settle(news: came - 60, readAt: came - 1) == nil)
    #expect(!arrival.isSettled, "read before they came")
    #expect(arrival.settle(news: came - 60, readAt: came + 1) == nil)
    #expect(arrival.settle(news: came + 5, readAt: came + 6) == nil, "came while they watched")
  }
}
