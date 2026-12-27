import BossCore
import Dependencies
import Foundation
import Sharing
import Testing

@testable import BossClient

@MainActor @Suite struct TranscriptStoreTests {
  private let store = TranscriptStore(directory: FileManager.default.temporaryDirectory.appending(path: "chats-\(UUID())"))

  private func chat(_ count: Int) -> Transcript {
    Transcript(messages: (0..<count).map { ChatMessage(id: $0, role: .assistant, text: "Message \($0)") })
  }

  /// A chat opens on what it showed last, without its question, which may have been answered since.
  @Test func aChatOpensOnItsLastMessages() throws {
    defer { store.clear() }
    var read = chat(200)
    read.messages.append(ChatMessage(id: 200, role: .assistant, text: "Which?", question: ChatQuestion(id: "q", text: "Which?", options: ["A"])))
    store.save(read, chatID: "c-1")
    withDependencies {
      $0.backend = BackendRouter(FakeBackend(.preview))
      $0.transcriptStore = store
    } operation: {
      @SharedReader(.transcript("s-1", "c-1")) var transcript
      #expect(transcript.isAwaitingAnswer)
      #expect(transcript.messages.last?.text == "Message 199")
      #expect(transcript.messages.count == TranscriptStore.messages - 1)
    }
  }

  @Test func onlyTheLatestChatsAreKept() {
    defer { store.clear() }
    for i in 0..<TranscriptStore.chats + 2 { store.save(chat(1), chatID: "c-\(i)") }
    let kept = (0..<TranscriptStore.chats + 2).filter { store.read("c-\($0)") != nil }
    #expect(kept.count == TranscriptStore.chats)
    #expect(kept.last == TranscriptStore.chats + 1)
  }

  @Test func signingOutLeavesNoChats() {
    store.save(chat(3), chatID: "c-1")
    store.clear()
    #expect(store.read("c-1") == nil)
  }
}
