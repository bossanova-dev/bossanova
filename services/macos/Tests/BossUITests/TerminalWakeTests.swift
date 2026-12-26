import BossClient
import BossCore
import Testing

@testable import BossApp
@testable import BossUI

/// A chat on this Mac whose terminal ended (stopped, or reaped while idle) is woken before its
/// terminal attaches; only a backend that cannot wake a chat here says it runs elsewhere.
@Suite struct TerminalWakeTests {
  @Test func aStoppedLocalChatIsWokenIntoATerminalToAttachTo() async throws {
    let backend = FakeBackend(FakeBackend.World.preview)
    let wake = await TerminalPane.wake(backend, sessionID: "s-working", chatID: "c-w1")
    #expect(wake == .attach("boss-c-w1"))
    #expect(backend.calls.contains("wake c-w1"))
    let chat = try #require(backend.world.chats["s-working"]?.first { $0.id == "c-w1" })
    #expect(chat.tmuxSessionName == "boss-c-w1", "the chat list then names the woken terminal")
  }

  @Test func aBackendThatCannotWakeAChatHereSaysItRunsElsewhere() async {
    #expect(await TerminalPane.wake(UnconfiguredBackend(), sessionID: "s", chatID: "c") == .elsewhere)
  }
}
