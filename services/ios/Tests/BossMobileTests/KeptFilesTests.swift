import BossCore
import Foundation
import Testing

@testable import BossApp
@testable import BossClient
@testable import BossMobile

@MainActor
@Suite struct KeptFilesTests {
  @Test("a chat the person comes back to still has the files they picked @chat.AC564901") func theFilesAreThereAgain() {
    let model = AppModel()
    let session = Session(id: "s1", title: "Work", daemonID: "local")
    func screen(_ chat: String) -> ChatScreen { ChatScreen(session: session, chat: Chat(id: chat, sessionID: "s1", title: "build"), model: model) }

    screen("c1").files.restore([.upload(id: "up-1", name: "shot.png")])
    #expect(screen("c1").files.items.map(\.name) == ["shot.png"])
    #expect(screen("c2").files.items.isEmpty)
  }
}
