import BossCore
import Testing

@testable import BossClient

@Suite struct ChatTrashTests {
  /// A deleted chat waits in its session's trash until it is restored.
  @Test func aDeletedChatWaitsInTheTrashUntilRestored() async throws {
    var world = FakeBackend.World()
    world.chats["s1"] = [Chat(id: "c1", sessionID: "s1", title: "verify")]
    let fake = FakeBackend(world)

    try await fake.deleteChat(sessionID: "s1", chatID: "c1")
    #expect(fake.world.chats["s1"]?.isEmpty == true)
    #expect(try await fake.trashedChats(sessionID: "s1").map(\.id) == ["c1"])

    try await fake.restoreChat(sessionID: "s1", chatID: "c1")
    #expect(try await fake.trashedChats(sessionID: "s1").isEmpty)
    #expect(fake.world.chats["s1"]?.map(\.id) == ["c1"])
  }
}
