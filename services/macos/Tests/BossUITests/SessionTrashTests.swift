import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct SessionTrashTests {
  func world() -> FakeBackend.World {
    var w = FakeBackend.World()
    w.machines = [Machine(id: "own-mac", hostname: "own-mac", isOnline: true)]
    w.archivedSessions = [Session(id: "old", title: "Old work", daemonID: "own-mac", archivedAt: Date(timeIntervalSinceNow: -7200))]
    return w
  }

  @Test func theTrashTakesTheListsPlaceUntilAnotherSidebarRowIsPicked() {
    let m = AppModel()
    m.sidebarSelection = .trash
    #expect(m.isTrashShown && m.sidebarSelection == .trash)
    m.sidebarSelection = .view(.needs)
    #expect(!m.isTrashShown && m.view == .needs)
    m.show(.trash)
    m.toggleQuick(.repository, "github.com/acme/web", sessions: FakeBackend.World.preview.sessions)
    #expect(!m.isTrashShown)
  }

  @Test func restoringOpensTheSessionOnTheList() async throws {
    let fake = FakeBackend(world())
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      m.show(.trash)
      let trash = TrashModel(app: m)
      await trash.load()
      let old = try #require(trash.sessions?.first)
      await trash.restore(old)
      #expect(trash.sessions?.isEmpty == true)
      #expect(!m.isTrashShown && m.selectedSessionID == "old")
      #expect(m.banner?.text == "Restored “Old work”")
    }
  }

  @Test func deletingAndEmptyingWaitForTheirConfirm() async throws {
    let fake = FakeBackend(world())
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let trash = TrashModel(app: m)
      await trash.load()
      trash.askEmpty()
      #expect(fake.calls.isEmpty)
      #expect(m.confirm?.message.contains("deletes 1 archived session and its chats") == true)
      await m.confirm?.action()
      #expect(fake.calls == ["empty trash"])
      #expect(trash.sessions?.isEmpty == true)
      #expect(m.banner?.text == "Deleted 1 archived session")
    }
  }

  @Test func anArchiveThatWouldDeleteFilesAsksOnceSessionsAC309006() async throws {
    var w = world()
    let live = Session(id: "live", title: "Live work", daemonID: "own-mac")
    w.sessions = [live]
    w.archiveRefusals = ["live": "Archiving would permanently delete files that are not in git, including notes.txt."]
    let fake = FakeBackend(w)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      m.selectedSessionID = "live"
      m.askArchive(live)
      await m.confirm?.action()

      let second = try #require(m.confirm)
      #expect(second.message == w.archiveRefusals["live"])
      #expect(second.actionTitle == "Archive anyway")
      #expect(second.cancelTitle == "Keep session" && second.isCancelDefault)
      #expect(m.selectedSessionID == "live")
      #expect(fake.world.sessions.map(\.id) == ["live"])

      await second.action()
      #expect(fake.calls == ["archive live", "archive live discarding files"])
      #expect(fake.world.sessions.isEmpty)
      #expect(m.banner?.text == "Archived")
    }
  }
}
