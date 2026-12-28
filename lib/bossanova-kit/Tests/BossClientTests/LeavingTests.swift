import BossApp
import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

/// A swiped session or chat goes only once Undo is over, or as the app is left.
@Suite struct LeavingTests {
  @MainActor func model(_ fake: FakeBackend, hold: Duration, _ body: (AppModel) async throws -> Void) async throws {
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      m.undoHold = hold
      try await body(m)
    }
  }

  func until(_ done: @MainActor () -> Bool) async -> Bool {
    for _ in 0..<200 {
      if await done() { return true }
      try? await Task.sleep(for: .milliseconds(10))
    }
    return false
  }

  @Test @MainActor func undoLeavesTheSessionAloneAndLeavingTheAppArchivesAtOnce() async throws {
    let fake = FakeBackend.preview()
    let s = try #require(fake.world.sessions.first)
    try await model(fake, hold: .seconds(60)) { m in
      m.archiveWithUndo(s)
      #expect(m.leaving == [s.id] && m.banner?.text == "Archived" && m.banner?.feel == .light)
      m.banner?.undo?()
      #expect(m.leaving.isEmpty)
      await m.finishLeaving()
      #expect(!fake.calls.contains("archive \(s.id)"))

      m.archiveWithUndo(s)
      await m.finishLeaving()
      #expect(fake.calls.filter { $0 == "archive \(s.id)" }.count == 1)
      #expect(m.leaving.isEmpty && m.banner == nil)
    }
  }

  @Test @MainActor func aSessionWithFilesToLoseComesBackAndAsks() async throws {
    let fake = FakeBackend.preview()
    let s = try #require(fake.world.sessions.first)
    fake.update { $0.archiveRefusals[s.id] = "would delete notes.txt" }
    try await model(fake, hold: .milliseconds(10)) { m in
      m.archiveWithUndo(s)
      #expect(await until { m.confirm != nil })
      #expect(m.confirm?.actionTitle == "Archive anyway" && m.confirm?.message == "would delete notes.txt")
      #expect(await until { m.leaving.isEmpty })
      #expect(fake.world.sessions.contains { $0.id == s.id })
    }
  }

  @Test("An archive that waits for an agent says so, and never that it is done @sessions.AC557101", arguments: [true, false])
  @MainActor func aWaitingArchiveSaysSo(isAsked: Bool) async throws {
    let fake = FakeBackend.preview()
    let s = try #require(fake.world.sessions.first)
    fake.update { $0.archivesLater = [s.id] }
    try await model(fake, hold: .zero) { m in
      if isAsked {
        m.askArchive(s)
        await m.confirm?.action()
      } else {
        m.archiveWithUndo(s)
      }
      #expect(await until { m.banner?.text == "“\(s.title)” archives once its agents finish" })
      #expect(await until { m.leaving.isEmpty })
    }
  }

  @Test @MainActor func aChatIsDeletedAfterUndoButAWorkingOneAsksFirst() async throws {
    let fake = FakeBackend.preview()
    let s = try #require(fake.world.sessions.first { fake.world.chats[$0.id]?.contains { $0.status != .working } == true })
    var chat = try #require(fake.world.chats[s.id]?.first { $0.status != .working })
    try await model(fake, hold: .milliseconds(10)) { m in
      m.deleteChatWithUndo(s, chat)
      #expect(await until { fake.calls.contains("deleteChat \(chat.id)") && m.leaving.isEmpty })
      chat.status = .working
      m.deleteChatWithUndo(s, chat)
      #expect(m.leaving.isEmpty && m.confirm?.title == "Delete this chat?")
    }
  }

  @Test @MainActor func aMergeShowsAsMergedThenLetsTheButtonGo() async throws {
    let fake = FakeBackend.preview()
    let s = try #require(fake.world.sessions.first { $0.id == "s-merge" })
    try await model(fake, hold: .zero) { m in
      m.mergedShown = .milliseconds(100)
      m.merge(MergeRequest(s))
      #expect(m.merges[s.id] == .merging)
      #expect(await until { m.merges[s.id] == .merged })
      #expect(await until { m.merges[s.id] == nil })
    }
  }
}
