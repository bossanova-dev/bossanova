import Foundation
import Testing

@testable import BossCore

/// Mirrors services/web/src/features/sessions/pages/SessionTrash.test.tsx.
@Suite struct SessionTrashTests {
  let now = Date(timeIntervalSince1970: 1_800_000_000)

  func archived(_ id: String, hoursAgo: Double, on daemon: String = "own-mac") -> Session {
    Session(id: id, title: id, repoDisplayName: "widgets", daemonID: daemon, archivedAt: now.addingTimeInterval(-hoursAgo * 3600))
  }

  @Test func listsOnlyArchivedSessionsOnTheCallersOwnMachinesNewestFirst() {
    let live = Session(id: "live", title: "Live work", daemonID: "own-mac")
    let teammates = archived("theirs", hoursAgo: 1, on: "teammate-mac")
    let sessions = [live, archived("old", hoursAgo: 2), teammates, archived("newer", hoursAgo: 0.5)]
    #expect(SessionTrash.listed(sessions, ownMachines: ["own-mac"]).map(\.id) == ["newer", "old"])
  }

  @Test func aRowSaysItsRepositoryPullRequestAndWhenItWasArchived() {
    #expect(SessionTrash.description(archived("old", hoursAgo: 2), now: now) == "widgets · archived 2h ago")
    var s = archived("pr", hoursAgo: 0)
    s.prNumber = 12
    #expect(SessionTrash.description(s, now: now) == "widgets · PR #12 · archived just now")
    s.repoDisplayName = ""
    s.archivedAt = nil
    #expect(SessionTrash.description(s, now: now) == "PR #12 · archived —")
  }

  @Test func aRowSaysWhenARuleArchivedIt() {
    var s = archived("idle", hoursAgo: 2)
    s.autoArchiveReason = .idle
    #expect(SessionTrash.description(s, now: now) == "widgets · archived 2h ago · Archived automatically: it was idle for 7 days")
    s.autoArchiveReason = .prClosed
    #expect(SessionTrash.description(s, now: now).hasSuffix("Archived automatically: its pull request closed"))
  }

  @Test func aSessionWithNoTitleIsNamedByItsID() {
    #expect(SessionTrash.name(Session(id: "s1", title: "")) == "s1")
    #expect(SessionTrash.name(Session(id: "s1", title: "Old work")) == "Old work")
  }

  @Test func countsArchivedSessionsInWords() {
    #expect(SessionTrash.count(1) == "1 archived session")
    #expect(SessionTrash.count(3) == "3 archived sessions")
  }

  @Test func holdsEmptyTrashWhileAnOrganizationCouldNotBeReadOrAnActionRuns() {
    let acme = OrganizationReadFailure(id: "org-acme", name: "Acme", reason: "timed out")
    #expect(SessionTrash.canEmpty(isBusy: false, unread: []))
    #expect(!SessionTrash.canEmpty(isBusy: false, unread: [acme]))
    #expect(!SessionTrash.canEmpty(isBusy: true, unread: []))
  }

  @Test func theNoticeNamesOneOrganizationOrCountsSeveral() {
    let acme = OrganizationReadFailure(id: "org-acme", name: "Acme", reason: "timed out")
    let unnamed = OrganizationReadFailure(id: "org-x")
    #expect(SessionTrash.notice([], subject: "Archived sessions") == nil)
    #expect(
      SessionTrash.notice([acme], subject: "Archived sessions")
        == "Archived sessions from Acme could not be loaded, so this list is incomplete.")
    #expect(SessionTrash.noticeDetail([acme]) == ["timed out"])
    #expect(
      SessionTrash.notice([acme, unnamed], subject: "Archived sessions")
        == "Archived sessions from 2 organizations could not be loaded, so this list is incomplete.")
    #expect(SessionTrash.noticeDetail([acme, unnamed]) == ["Acme: timed out", "org-x"])
  }

  @Test func keepsOneFailurePerOrganization() {
    let sessions = OrganizationReadFailure(id: "org-acme", name: "Acme", reason: "sessions timed out")
    let machines = OrganizationReadFailure(id: "org-acme", name: "Acme", reason: "machines timed out")
    let other = OrganizationReadFailure(id: "org-b", name: "B")
    #expect(SessionTrash.onePerOrganization([sessions, machines, other]) == [sessions, other])
  }
}
