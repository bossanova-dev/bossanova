import BossApp
import BossCore
import BossProto
import Dependencies
import Foundation
import Testing

@testable import BossClient

/// Another agent goes on with a chat: the call is signed, and one that is working is stopped only
/// after a yes.
@Suite struct ContinueBackendTests {
  @Test func itIsSignedForTheAgentChosen() async throws {
    let mac = try SignedMac()
    try await mac.backend.continueChat(sessionID: "sess_1", chatID: "chat_1", with: "codex", force: true)
    let request = try mac.request("ProxySwitchSessionAgentAccount")
    let statement = try mac.statement(of: request)
    #expect(statement.command == ViewerCommand.switchAccount(try mac.sent(Bossanova_V1_ProxySwitchSessionAgentAccountRequest.self, request)))
    #expect(statement.command.switchAccount.continueWithAgent == "codex" && statement.command.switchAccount.force)
  }

  @Test("A working agent is stopped only after a yes @chat.AC563702") func aWorkingAgentIsStoppedOnlyAfterAYes() async throws {
    let fake = FakeBackend.preview()
    fake.update { $0.limitChat("chat", now: Date()) }
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: { @MainActor in
      let m = AppModel()
      let s = try #require(fake.world.sessions.first)
      let chat = Chat(id: "chat", sessionID: s.id, title: "", agentName: "codex", status: .working)
      m.continueChat(s, chat, from: "codex", with: "claude")
      #expect(m.confirm?.title == "Stop Codex and continue with Claude?" && m.continuing.isEmpty)
      await m.confirm?.action()
      for _ in 0..<200 where !m.continuing.isEmpty { try? await Task.sleep(for: .milliseconds(10)) }
      #expect(fake.calls.contains("continue chat claude stopping"))
      #expect(fake.world.transcripts["chat"]?.agentLimit == nil)
    }
  }
}
