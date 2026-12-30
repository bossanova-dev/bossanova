import AppKit
import BossClient
import Foundation
import BossCore
import Dependencies
import Observation
import Synchronization
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct AppModelTests {
  @Test func aFailedScheduleWriteIsWordedByItsKind() async {
    let fake = FakeBackend.preview()
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "schedule-failed-\(UUID().uuidString)")!)
      let job = ScheduledJob(id: "j", name: "Morning round", schedule: "0 9 * * *")
      let refused = BackendError(.refused, "cloud control is read-only on kamikai")
      let cases: [(BackendError, run: String, pause: String, resume: String)] = [
        (refused, refused.message, refused.message, refused.message),
        (
          BackendError(.offline, "daemon not available"), ScheduleWords.runOffline, ScheduleWords.pauseOffline,
          ScheduleWords.resumeOffline
        ),
        (
          BackendError(.failed, "run cron job now: internal: pane is gone"), ScheduleWords.runFailed,
          ScheduleWords.pauseFailed, ScheduleWords.resumeFailed
        ),
        (
          .deviceNotVerified, BackendError.deviceNotVerified.message, BackendError.deviceNotVerified.message,
          BackendError.deviceNotVerified.message
        ),
      ]
      for (error, run, pause, resume) in cases {
        fake.fail(with: error)
        await model.runScheduleNow(job)
        #expect(model.banner?.text == run)
        await model.setScheduleEnabled(job, false)
        #expect(model.banner?.text == pause)
        await model.setScheduleEnabled(job, true)
        #expect(model.banner?.text == resume)
      }
    }
  }

  @Test func aScheduleBeingStartedIsNotStartedAgain() async {
    let fake = FakeBackend.preview()
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "schedule-once-\(UUID().uuidString)")!)
      let job = ScheduledJob(id: "j", name: "Morning round", schedule: "0 9 * * *")
      async let first: Void = model.runScheduleNow(job)
      async let second: Void = model.runScheduleNow(job)
      _ = await (first, second)
      #expect(fake.calls.filter { $0 == "run j" }.count == 1)
      await model.runScheduleNow(job)
      #expect(fake.calls.filter { $0 == "run j" }.count == 2)
    }
  }

  let sessions = FakeBackend.World.preview.sessions

  @Test func repairPauseTogglesAndSurfacesBackendErrors() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first)
      #expect(m.applies(.pauserepair, to: s))
      var archived = s
      archived.archivedAt = .now
      #expect(!m.applies(.pauserepair, to: archived))
      m.perform(.pauserepair, on: s)
      #expect(await SessionActionTests().eventually {
        fake.world.sessions.first?.isRepairPaused == true
          && m.banner?.text == "Automatic repair paused" && m.banner?.isError == false
      })
      m.perform(.pauserepair, on: try #require(fake.world.sessions.first))
      #expect(await SessionActionTests().eventually {
        fake.world.sessions.first?.isRepairPaused == false
          && m.banner?.text == "Automatic repair resumed" && m.banner?.isError == false
      })
      #expect(m.confirm == nil)
    }
    await withDependencies { $0.backend = BackendRouter(UnconfiguredBackend()) } operation: {
      let m = AppModel()
      m.perform(.pauserepair, on: Session(id: "s", title: "s"))
      #expect(await SessionActionTests().eventually { m.banner?.isError == true })
    }
  }

  @Test("stop is for the chat on screen, while its agent runs @chat.AC542401") func stopIsForTheChatOnScreenWhileItsAgentRuns() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first { fake.world.chats[$0.id]?.isEmpty == false })
      var chat = try #require(fake.world.chats[s.id]?.first)
      #expect(!m.applies(.stopchat, to: s), "a session's own menu names no chat")
      chat.status = .idle
      #expect(m.applies(.stopchat, to: s, chat: chat), "an agent between replies can still be at work")
      m.perform(.stopchat, on: s, chat: chat)
      #expect(fake.calls.isEmpty, "it asks first")
      await m.confirm?.action()
      #expect(await SessionActionTests().eventually { fake.calls == ["stop \(chat.id)"] })
      chat.status = .stopped
      #expect(!m.applies(.stopchat, to: s, chat: chat))
    }
  }

  @Test func quickPicksCombineAndToggleOff() {
    let m = AppModel()
    m.toggleQuick(.repository, "github.com/acme/web", sessions: sessions)
    m.toggleQuick(.machine, "d-studio", sessions: sessions)
    #expect(m.quick == QuickSelection(machine: "d-studio", repository: "github.com/acme/web"))
    #expect(m.visible(sessions, repositories: []).allSatisfy { $0.daemonID == "d-studio" && $0.repoOriginURL.hasSuffix("/web") })
    m.toggleQuick(.machine, "d-studio", sessions: sessions)
    #expect(m.quick == QuickSelection(repository: "github.com/acme/web"))
  }

  @Test func aPickThatEmptiesTheListDropsNarrowerPicks() {
    let m = AppModel()
    // The laptop runs only an api session, so picking it with web drops the repository.
    m.toggleQuick(.repository, "github.com/acme/web", sessions: sessions)
    m.toggleQuick(.machine, "d-laptop", sessions: sessions)
    #expect(m.quick == QuickSelection(machine: "d-laptop"))
  }

  @Test func favoritesOpenTheirTarget() {
    let m = AppModel()
    m.sidebarSelection = .favorite("builtin:needs")
    #expect(m.view == .needs && m.quick.isEmpty)
    #expect(m.currentTarget == "builtin:needs")
    let q = QuickSelection(organization: "org-acme")
    m.sidebarSelection = .favorite(q.target!)
    #expect(m.view == .all && m.quick == q)
    #expect(m.sidebarSelection == .favorite(q.target!))
    m.sidebarSelection = .view(.all)
    #expect(m.currentTarget == nil)
  }

  /// The breadcrumb's reference: the list of the open session's repository's sessions alone.
  @Test func theReferenceShowsItsRepositorysSessions() throws {
    let m = AppModel(preferences: UserDefaults(suiteName: "ref-\(UUID())")!)
    m.quick = QuickSelection(machine: "d-laptop")
    let s = try #require(sessions.first { $0.repoOriginURL.hasSuffix("/web") })
    m.selectedSessionID = s.id

    m.showRepository(of: s)

    #expect(m.selectedSessionID == nil)
    #expect(m.quick == QuickSelection(repository: "github.com/acme/web"))
    let shown = m.visible(sessions, repositories: [])
    #expect(!shown.isEmpty && shown.allSatisfy { $0.repoOriginURL.hasSuffix("/web") })
    #expect(shown.contains { $0.id == s.id })
  }

  @Test func titleNamesThePicks() {
    let m = AppModel()
    m.quick = QuickSelection(organization: "org-acme", machine: "d-studio")
    let w = FakeBackend.World.preview
    #expect(m.title(repositories: w.repositories, machines: w.machines, organizations: w.organizations) == "Acme · studio")
  }

  private func keylessBackend() -> FakeBackend {
    FakeBackend(
      FakeBackend.World.preview,
      capabilities: BackendCapabilities.all.subtracting([.machineContent, .sessionActions]))
  }

  private func enrolledSessionActionsBackend(includingSnooze: Bool = true) -> FakeBackend {
    var capabilities = BackendCapabilities.all.subtracting(.machineContent)
    if !includingSnooze { capabilities.remove(.snooze) }
    return FakeBackend(FakeBackend.World.preview, capabilities: capabilities)
  }

  private func isolatedModel() -> AppModel {
    AppModel(preferences: UserDefaults(suiteName: "keyless-\(UUID())")!)
  }

  @Test func keylessBackendHidesAllMachineActionsAndKeepsLinksAndDetails() throws {
    let keyless = keylessBackend()
    let full = FakeBackend.preview()
    let merge = try #require(sessions.first { $0.id == "s-merge" })
    var rich = merge
    rich.hasServeCommand = true
    rich.trackerID = "BOS-1"
    rich.trackerURL = "https://linear.app/bossanova/issue/BOS-1"

    withDependencies { $0.backend = BackendRouter(keyless) } operation: {
      let m = isolatedModel()
      #expect(!m.applies(.rename, to: rich))
      #expect(!m.applies(.archive, to: rich))
      #expect(!m.applies(.chat, to: rich))
      #expect(!m.applies(.terminal, to: rich))
      #expect(!m.applies(.merge, to: rich))
      #expect(!m.applies(.sendback, to: rich))
      #expect(!m.applies(.resume, to: rich))
      #expect(!m.applies(.pauserepair, to: rich))
      #expect(!m.applies(.serve, to: rich))
      #expect(!m.applies(.labels, to: rich))
      #expect(!m.applies(.orchestrator, to: rich))
      #expect(!m.applies(.history, to: rich))
      #expect(!m.applies(.chattrash, to: rich))
      #expect(!m.applies(.snooze, to: rich))
      #expect(!m.applies(.proof, to: rich))

      #expect(m.applies(.github, to: rich))
      #expect(m.applies(.copy, to: rich))
      #expect(m.applies(.linear, to: rich))
      #expect(m.applies(.details, to: rich))
    }

    withDependencies { $0.backend = BackendRouter(full) } operation: {
      let m = isolatedModel()
      #expect(m.applies(.rename, to: rich))
      #expect(m.applies(.archive, to: rich))
      #expect(m.applies(.chat, to: rich))
      #expect(m.applies(.terminal, to: rich))
      #expect(m.applies(.merge, to: rich))
      #expect(m.applies(.github, to: rich))
    }
  }

  @Test func keylessSessionMenuOffersOnlyViewsAndLinks() throws {
    let keyless = keylessBackend()
    let merge = try #require(sessions.first { $0.id == "s-merge" })

    withDependencies { $0.backend = BackendRouter(keyless) } operation: {
      let m = isolatedModel()
      let sections = SessionMenu(session: merge, model: m).sections
      #expect(sections.count == 2)
      #expect(sections[0].map(\.title) == DetailTab.allCases.map(\.title))
      let linkTitles = sections[1].map(\.title)
      #expect(linkTitles.contains(SessionAction.github.label(for: merge)))
      #expect(linkTitles.contains("Copy link"))
      let allTitles = sections.flatMap { $0 }.map(\.title)
      #expect(!allTitles.contains("Merge…"))
      #expect(!allTitles.contains("Send back…"))
      #expect(!allTitles.contains("Verify again"))
      #expect(!allTitles.contains("Resume the run…"))
      #expect(!allTitles.contains("Labels…"))
      #expect(!allTitles.contains("History"))
      #expect(!allTitles.contains("Rename session"))
      #expect(!allTitles.contains("Archive"))
    }
  }

  @Test func enrolledSessionActionsAppliesOnlySessionActionsAndLinks() throws {
    let enrolled = enrolledSessionActionsBackend()
    let enrolledWithoutSnooze = enrolledSessionActionsBackend(includingSnooze: false)
    let merge = try #require(sessions.first { $0.id == "s-merge" })
    let working = try #require(sessions.first { $0.need == nil && $0.prNumber == nil })
    var rich = merge
    rich.hasServeCommand = true
    rich.trackerID = "BOS-1"
    rich.trackerURL = "https://linear.app/bossanova/issue/BOS-1"
    var archived = rich
    archived.archivedAt = .now

    withDependencies { $0.backend = BackendRouter(enrolled) } operation: {
      let m = isolatedModel()
      #expect(m.applies(.rename, to: rich))
      #expect(m.applies(.archive, to: rich))
      #expect(m.applies(.labels, to: rich))
      #expect(m.applies(.orchestrator, to: rich))
      #expect(m.applies(.pauserepair, to: rich))
      #expect(!m.applies(.pauserepair, to: archived))
      #expect(m.applies(.resume, to: rich))
      #expect(m.applies(.snooze, to: rich))
      #expect(m.applies(.merge, to: rich))
      #expect(!m.applies(.merge, to: working))

      #expect(!m.applies(.chat, to: rich))
      #expect(!m.applies(.terminal, to: rich))
      #expect(!m.applies(.history, to: rich))
      #expect(!m.applies(.chattrash, to: rich))
      #expect(!m.applies(.sendback, to: rich))
      #expect(!m.applies(.serve, to: rich))
      #expect(!m.applies(.proof, to: rich))

      #expect(m.applies(.github, to: rich))
      #expect(m.applies(.copy, to: rich))
      #expect(m.applies(.linear, to: rich))
      #expect(m.applies(.details, to: rich))
    }

    withDependencies { $0.backend = BackendRouter(enrolledWithoutSnooze) } operation: {
      let m = isolatedModel()
      #expect(m.applies(.rename, to: rich))
      #expect(!m.applies(.snooze, to: rich))
    }
  }

  @Test func enrolledSessionActionsMenuOffersSessionActionsAndArchiveWithoutChatDerivedItems() throws {
    let enrolled = enrolledSessionActionsBackend()
    let enrolledWithoutSnooze = enrolledSessionActionsBackend(includingSnooze: false)
    let merge = try #require(sessions.first { $0.id == "s-merge" })
    let working = try #require(sessions.first { $0.need == nil && $0.prNumber == nil })
    var rich = merge
    rich.hasServeCommand = true
    rich.trackerID = "BOS-1"
    rich.trackerURL = "https://linear.app/bossanova/issue/BOS-1"

    withDependencies { $0.backend = BackendRouter(enrolled) } operation: {
      let m = isolatedModel()
      let sections = SessionMenu(session: rich, model: m).sections
      #expect(sections.count == 4)
      #expect(sections[0].map(\.title) == DetailTab.allCases.map(\.title))
      let actionTitles = sections[1].map(\.title)
      #expect(actionTitles.contains("Merge…"))
      #expect(actionTitles.contains("Resume the run…"))
      #expect(actionTitles.contains("Not now, until it changes"))
      #expect(actionTitles.contains("Labels…"))
      #expect(actionTitles.contains(SessionAction.orchestrator.label(for: rich)))
      #expect(actionTitles.contains("Rename session"))
      #expect(!actionTitles.contains("Send back…"))
      #expect(!actionTitles.contains("Verify again"))
      #expect(!actionTitles.contains("Start serving"))
      #expect(!actionTitles.contains("Stop serving"))
      #expect(!actionTitles.contains("History"))
      #expect(sections[3].map(\.title) == ["Archive"])

      let workingTitles = SessionMenu(session: working, model: m).sections.flatMap { $0 }.map(\.title)
      #expect(!workingTitles.contains("Merge…"))
      #expect(workingTitles.contains("Rename session"))
      #expect(workingTitles.contains("Labels…"))
      #expect(workingTitles.contains("Archive"))
    }

    withDependencies { $0.backend = BackendRouter(enrolledWithoutSnooze) } operation: {
      let m = isolatedModel()
      let allTitles = SessionMenu(session: rich, model: m).sections.flatMap { $0 }.map(\.title)
      #expect(!allTitles.contains("Not now, until it changes"))
      #expect(allTitles.contains("Rename session"))
      #expect(allTitles.contains("Labels…"))
      #expect(allTitles.contains("Archive"))
    }
  }

  @Test func swappingBackendNotifiesCapabilitiesObservers() {
    let router = BackendRouter(FakeBackend.preview())
    withDependencies { $0.backend = router } operation: {
      let m = isolatedModel()

      let signedInNotified = Mutex(false)
      let initial = withObservationTracking {
        m.capabilities
      } onChange: {
        signedInNotified.withLock { $0 = true }
      }
      #expect(initial.contains(.machineContent))
      #expect(!signedInNotified.withLock { $0 })

      router.set(keylessBackend())
      #expect(signedInNotified.withLock { $0 })
      #expect(!m.capabilities.contains(.machineContent))

      let signedOutNotified = Mutex(false)
      let whileKeyless = withObservationTracking {
        m.capabilities
      } onChange: {
        signedOutNotified.withLock { $0 = true }
      }
      #expect(!whileKeyless.contains(.machineContent))
      #expect(!signedOutNotified.withLock { $0 })

      router.set(FakeBackend.preview())
      #expect(signedOutNotified.withLock { $0 })
      #expect(m.capabilities.contains(.machineContent))
    }
  }

  @Test func repositoriesKeylessNoticeUsesValidWebRoutes() {
    let keyless = keylessBackend()
    withDependencies { $0.backend = BackendRouter(keyless) } operation: {
      let m = isolatedModel()
      let unscoped = RepositoriesPage.webPath(organizationID: nil)
      #expect(unscoped == "settings/repos")
      #expect(DeviceNotVerifiedNotice(model: m, webPath: unscoped).destination == m.webURL("settings/repos"))
      let scoped = RepositoriesPage.webPath(organizationID: "org-acme")
      #expect(scoped == "org-acme/settings/repositories")
      #expect(DeviceNotVerifiedNotice(model: m, webPath: scoped).destination == m.webURL("org-acme/settings/repositories"))
    }
  }

  @Test func schedulerKeylessNoticeUsesValidWebRoutes() {
    let keyless = keylessBackend()
    withDependencies { $0.backend = BackendRouter(keyless) } operation: {
      let m = isolatedModel()
      let unscoped = SchedulerPage.webPath(organizationID: nil)
      #expect(unscoped == "scheduler")
      #expect(DeviceNotVerifiedNotice(model: m, webPath: unscoped).destination == m.webURL("scheduler"))
      let scoped = SchedulerPage.webPath(organizationID: "org-acme")
      #expect(scoped == "org-acme/settings/scheduler")
      #expect(DeviceNotVerifiedNotice(model: m, webPath: scoped).destination == m.webURL("org-acme/settings/scheduler"))
    }
  }

  @Test func deviceNotVerifiedNoticeLinksToSessionOrWebApp() throws {
    let keyless = keylessBackend()
    let merge = try #require(sessions.first { $0.id == "s-merge" })

    withDependencies { $0.backend = BackendRouter(keyless) } operation: {
      let m = isolatedModel()
      let sessionNotice = DeviceNotVerifiedNotice(model: m, session: merge)
      #expect(sessionNotice.destination == KeylessPage.Links(merge, model: m).inBrowser)
      let pathNotice = DeviceNotVerifiedNotice(model: m, webPath: "scheduler")
      #expect(pathNotice.destination == m.webURL("scheduler"))
      let rootNotice = DeviceNotVerifiedNotice(model: m)
      #expect(rootNotice.destination == CloudEnvironment.production.webURL)
    }
  }
}

@MainActor
@Suite struct SessionActionTests {
  func eventually(_ condition: () -> Bool) async -> Bool {
    for _ in 0..<100 {
      if condition() { return true }
      try? await Task.sleep(for: .milliseconds(20))
    }
    return condition()
  }

  @Test func sendBackWaitsThenSends() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      m.sendBackHold = .milliseconds(50)
      let s = try #require(fake.world.sessions.first { $0.id == "s-review" })
      m.sendBack(s, note: "Split the migration")
      #expect(fake.calls.isEmpty)
      #expect(m.banner?.undo != nil)
      #expect(await eventually { fake.calls == ["sendBack s-review Split the migration"] })
      #expect(m.banner != nil && m.banner?.undo == nil, "nothing is left to undo")
    }
  }

  @Test func theOrchestratorActionDesignatesThenRemoves() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first { $0.id == "s-review" })
      #expect(m.applies(.orchestrator, to: s))
      m.perform(.orchestrator, on: s)
      #expect(await eventually { fake.world.sessions.first { $0.id == s.id }?.group == .orchestrator })
      let designated = try #require(fake.world.sessions.first { $0.id == s.id })
      m.perform(.orchestrator, on: designated)
      #expect(await eventually { fake.calls == ["orchestrator s-review on", "orchestrator s-review off"] })
      #expect(fake.world.sessions.first { $0.id == s.id }?.group == .needs)
    }
  }

  // @sessions.AC306307
  @Test func aSnoozePresetSendsItsLimit() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first { $0.id == "s-review" })
      m.snooze(s, for: .nextPush)
      #expect(await eventually { m.banner?.text == "Snoozed until the next push" })
      m.snooze(s, for: .hours)
      #expect(await eventually { fake.calls == ["snooze s-review until push", "snooze s-review timed"] })
    }
  }

  @Test func undoStopsASendBack() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      m.sendBackHold = .milliseconds(100)
      let s = try #require(fake.world.sessions.first { $0.id == "s-review" })
      m.sendBack(s, note: "n")
      m.banner?.undo?()
      try await Task.sleep(for: .milliseconds(300))
      #expect(fake.calls.isEmpty)
    }
  }

  @Test func mergingAReviewRowApprovesAndWaivesItsParkCodes() async throws {
    var world = FakeBackend.World.preview
    let i = try #require(world.sessions.firstIndex { $0.id == "s-review" })
    world.sessions[i].verifyParkKind = .review
    world.sessions[i].verifyParkCodes = ["migration", "large-diff"]
    let fake = FakeBackend(world)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = world.sessions[i]
      m.merge(MergeRequest(s))
      #expect(await eventually { m.banner != nil })
      #expect(fake.calls == ["merge s-review \(s.prHeadSHA) approve migration large-diff"])
      #expect(m.banner?.text == "Merged PR #4795" && m.banner?.isError == false)
    }
  }

  @Test func theReviewPageOpensInTheBrowserThroughItsMintedLink() async throws {
    let fake = FakeBackend.preview()
    let minted = try #require(URL(string: "https://bossanova.dev/view/s-merge#k=key"))
    fake.update { $0.proofPageStandIn = minted }
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      var opened: [URL] = []
      m.openExternal = { opened.append($0) }
      let s = try #require(fake.world.sessions.first { $0.id == "s-merge" })
      await m.openReviewPage(s)
      #expect(opened == [minted])
      let none = try #require(fake.world.sessions.first { $0.attention.proofURL.isEmpty })
      await m.openReviewPage(none)
      #expect(opened == [minted], "a session with no review page opens nothing")
      #expect(m.banner?.isError == true)
    }
  }

  @Test func aReviewPageWithoutItsKeyOpensInTheWebAppsReviewView() async throws {
    let fake = FakeBackend.preview()
    let i = try #require(fake.world.sessions.firstIndex { $0.id == "s-merge" })
    let s = fake.world.sessions[i]
    let repo = KeylessPage.repoPath(s)
    fake.update { $0.sessions[i].prProofURL = "https://app.bossanova.dev/review/\(repo)/\(s.prNumber ?? 0)" }
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      var opened: [URL] = []
      m.openExternal = { opened.append($0) }
      await m.openReviewPage(fake.world.sessions[i])
      #expect(opened.map(\.absoluteString) == ["https://app.bossanova.dev/sessions/s-merge/proof"])
      #expect(m.banner == nil)
    }
  }

  @Test func aMergeRowMergesWithoutApproving() throws {
    let s = try #require(FakeBackend.World.preview.sessions.first { $0.id == "s-merge" })
    let r = MergeRequest(s)
    #expect(!r.shouldApprove && r.waives.isEmpty && r.pr == 4801)
  }

  @Test func anUnconfirmedSendSaysSoAndKeepsTheWordsOut() async throws {
    var world = FakeBackend.World.preview
    world.sendOutcome = .unconfirmed
    let fake = FakeBackend(world)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(world.sessions.first { $0.id == "s-merge" })
      // It may have gone in, so the composer must not offer it again.
      #expect(await m.send("ship it", session: s, chatID: "c-m1"))
      #expect(m.banner?.text == SendOutcome.unconfirmedText && m.banner?.isError == false)
    }
  }

  @Test func aFailedSendGivesTheWordsBack() async throws {
    try await withDependencies { $0.backend = BackendRouter(UnconfiguredBackend()) } operation: {
      let m = AppModel()
      let s = try #require(FakeBackend.World.preview.sessions.first)
      #expect(await !m.send("ship it", session: s, chatID: "c"))
      #expect(m.banner?.isError == true)
    }
  }

  @Test func showThemBringsEverySnoozedSessionBack() async throws {
    var world = FakeBackend.World.preview
    for i in world.sessions.indices.prefix(2) { world.sessions[i].snoozedUntilChange = true }
    let fake = FakeBackend(world)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let snoozed = fake.world.sessions.filter(\.snoozedUntilChange)
      await m.unsnooze(snoozed)
      #expect(Set(fake.calls) == Set(snoozed.map { "unsnooze \($0.id)" }))
      let stillSnoozed = fake.world.sessions.filter(\.snoozedUntilChange)
      #expect(stillSnoozed.isEmpty)
      #expect(m.banner == nil)
    }
  }

  @Test func showThemSaysWhenASessionStaysSnoozed() async throws {
    try await withDependencies { $0.backend = BackendRouter(UnconfiguredBackend()) } operation: {
      let m = AppModel()
      await m.unsnooze(Array(FakeBackend.World.preview.sessions.prefix(2)))
      #expect(m.banner?.text == "Could not bring every snoozed session back" && m.banner?.isError == true)
    }
  }

  @Test func severalChoicesAnswerTogether() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first { $0.id == "s-merge" })
      let q = ChatQuestion(id: "q1", text: "Which?", options: ["a", "b", "c"], isMultiSelect: true, hasFreeText: true)
      await m.submit(.choices([0, 2], text: "and d"), to: q, session: s, chatID: "c-m1")
      #expect(fake.calls == ["answer c-m1 q1 0,2 and d"])
    }
  }

  @Test func signedInPreferencesFollowTheAccount() async throws {
    var world = FakeBackend.World.preview
    world.accountPreferences = AccountPreferences(
      opensOnReviewPage: false, layout: .board, showIdle: false, pinnedActions: ["terminal", "history"], isSaved: true)
    let fake = FakeBackend(world)
    let defaults = try #require(UserDefaults(suiteName: "prefs-\(UUID())"))
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel(preferences: defaults)
      m.startFollowingBackend()
      #expect(await eventually { m.pinnedActions == ["terminal", "history"] })
      #expect(m.layout == .board && !m.opensOnReviewPage)
      // Adopting them does not write them back.
      #expect(fake.calls.isEmpty)
      m.setPin(.proof, true)
      m.layout = .list
      #expect(await eventually { fake.world.accountPreferences?.layout == .list })
      #expect(fake.world.accountPreferences?.pinnedActions == ["proof", "terminal", "history"])
      #expect(defaults.stringArray(forKey: "pinnedActions") == ["proof", "terminal", "history"])
    }
  }

  @Test func signingOutClosesTheOtherBackendsSession() async throws {
    let router = BackendRouter(FakeBackend.preview())
    let defaults = try #require(UserDefaults(suiteName: "leave-\(UUID())"))
    try await withDependencies { $0.backend = router } operation: {
      let m = AppModel(preferences: defaults)
      m.startFollowingBackend()
      try await Task.sleep(for: .milliseconds(50))
      m.selectedSessionID = "s-merge"
      m.selectedChatID = "c-m1"
      m.quick = QuickSelection(organization: "org-acme")
      m.filter.toggle(.machine, "d-studio")
      router.set(FakeBackend(FakeBackend.World()))
      #expect(await eventually { m.selectedSessionID == nil })
      // A cloud organization or machine facet would hide every local session.
      #expect(m.selectedChatID == nil && m.quick.isEmpty && m.filter.isEmpty)
    }
  }

  @Test func anAccountThatNeverSavedPreferencesKeepsThisMacsChoices() async throws {
    var world = FakeBackend.World.preview
    world.accountPreferences = AccountPreferences(layout: .board, pinnedActions: ["proof", "chat"], isSaved: false)
    let fake = FakeBackend(world)
    let defaults = try #require(UserDefaults(suiteName: "prefs-\(UUID())"))
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel(preferences: defaults)
      m.startFollowingBackend()
      try await Task.sleep(for: .milliseconds(100))
      #expect(m.layout == .board && m.pinnedActions == SessionAction.defaultPins)
    }
  }

  @Test func signedOutPinsStayOnThisMac() async throws {
    let fake = FakeBackend.preview()
    let defaults = try #require(UserDefaults(suiteName: "pins-\(UUID())"))
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel(preferences: defaults)
      m.setPin(.archive, true)
      try await Task.sleep(for: .milliseconds(50))
      #expect(m.banner == nil)
      #expect(AppModel(preferences: defaults).pinnedActions == SessionAction.defaultPins + ["archive"])
    }
  }

  @Test func pinnedActionsApplyOnlyWhereTheyCan() throws {
    let m = AppModel()
    let all: [Session] = FakeBackend.World.preview.sessions
    let working = try #require(all.first { (s: Session) in s.need == nil && s.prNumber == nil })
    let merge = try #require(all.first { (s: Session) in s.id == "s-merge" })
    #expect(!m.applies(.merge, to: working) && !m.applies(.sendback, to: working))
    #expect(m.applies(.merge, to: merge) && m.applies(.sendback, to: merge))
    #expect(m.applies(.github, to: merge) == (merge.prLink != nil))
  }

  @Test func renamingKeepsTheStoredSignInInStep() async throws {
    let fake = FakeBackend.preview()
    let store = MemoryTokenStore(
      CloudTokens(accessToken: "a", refreshToken: "r", email: "d@acme.dev", environment: .production, name: "Old Name"))
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: store),
        local: { fake },
        enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in MemoryDeviceKeyStore() },
        enrolmentRefresher: { _, _ in .empty })
      _ = account.initialBackend()
      #expect(account.name == "Old Name")
      try await account.rename("  New Name ")
      #expect(account.name == "New Name")
      #expect(store.load()?.name == "New Name")
      #expect(fake.calls == ["renameUser New Name"])
    }
  }

  @Test func signingOutWhileSavedViewsMoveKeepsThisMacsBackend() async throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let (started, didStart) = AsyncStream<Void>.makeStream()
    let (release, doRelease) = AsyncStream<Void>.makeStream()
    try await withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore()), local: { fake },
        moveViews: { _ in
          didStart.yield()
          for await _ in release { break }
        },
        enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in MemoryDeviceKeyStore() },
        enrolmentRefresher: { _, _ in .empty })
      let flow = Task { await account.adopt(CloudTokens(accessToken: "a", refreshToken: "r", email: "d@acme.dev", environment: .production)) }
      account.flow = flow
      for await _ in started { break }
      #expect(account.isSignedIn)
      account.signOut()
      doRelease.yield()
      await flow.value
      #expect(account.state == .signedOut)
      let current = try #require(router.current as? FakeBackend)
      #expect(current === fake)
    }
  }

  @Test func signingInAgainDropsTheDeadSignInAndStartsOneOnTheSameCloud() async throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let store = MemoryTokenStore(
      CloudTokens(accessToken: "a", refreshToken: "dead", email: "d@acme.dev", environment: .staging))
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [RefusingDeviceFlow.self]
    try await withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: store, session: URLSession(configuration: config)), local: { fake },
        enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in MemoryDeviceKeyStore() },
        enrolmentRefresher: { _, _ in .empty })
      _ = account.initialBackend()
      account.signInAgain()
      await account.flow?.value
      #expect(store.load() == nil)
      let current = try #require(router.current as? FakeBackend)
      #expect(current === fake)
      #expect(RefusingDeviceFlow.clientIDs.withLock { $0 } == [CloudEnvironment.staging.workOSClientID])
      #expect(account.state == .signedOut && account.error != nil)
    }
  }

  /// An expired sign-in used to leave a red error; the app works on this Mac without an account.
  @Test("an expired sign-in gives way to this Mac’s sessions @onboarding-auth.AC541202")
  func anExpiredSignInGivesWayToThisMacsSessions() async throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let store = MemoryTokenStore(
      CloudTokens(accessToken: "a", refreshToken: "dead", email: "d@acme.dev", environment: .staging))
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [RefusingRefresh.self]
    try await withDependencies { $0.backend = router } operation: {
      let auth = CloudAuth(store: store, session: URLSession(configuration: config))
      let account = AccountModel(
        auth: auth, local: { fake }, worksSignedOut: true,
        enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in MemoryDeviceKeyStore() },
        enrolmentRefresher: { _, _ in .empty })
      router.set(account.initialBackend())
      #expect(account.isSignedIn)

      // An older sign-in's refusal, arriving late, leaves this one alone.
      account.signInExpired(refreshToken: "older")
      #expect(account.isSignedIn)

      await #expect(throws: BackendError.self) { try await auth.accessToken() }
      #expect(await eventually { account.expiredSignIn == .staging })
      #expect(account.state == .signedOut && store.load() == nil)
      let current = try #require(router.current as? FakeBackend)
      #expect(current === fake)
    }
  }

  @Test func layoutAndPropertiesAreKeptBetweenLaunches() throws {
    let defaults = try #require(UserDefaults(suiteName: "display-\(UUID())"))
    let m = AppModel(preferences: defaults)
    #expect(m.layout == .board && m.properties == RowProperty.defaults)
    m.layout = .list
    m.properties = [.repository, .confidence]
    let next = AppModel(preferences: defaults)
    #expect(next.layout == .list && next.properties == [.repository, .confidence])
  }

  @Test func notificationsCanStayWithinTheOrganizationInView() throws {
    let m = AppModel(preferences: try #require(UserDefaults(suiteName: "notify-\(UUID())")))
    let acme = Session(id: "a", title: "a", organizationID: "org-acme")
    let other = Session(id: "b", title: "b", organizationID: "org-other")
    m.quick = QuickSelection(organization: "org-acme")
    #expect(m.notifies(about: acme) && m.notifies(about: other))
    m.notifyAllOrganizations = false
    #expect(m.notifies(about: acme) && !m.notifies(about: other))
    // With no organization picked there is nothing to narrow to.
    m.quick = QuickSelection()
    #expect(m.notifies(about: other))
    m.notifyWhenNeeded = false
    #expect(!m.notifies(about: acme))
  }

  @Test func aNewChatStartsOnTheChosenAgentAndModel() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first { $0.id == "s-merge" })
      m.newChat(s, message: "Look at the flaky test", agent: AgentChoice(agent: "codex", model: "gpt-5.5-codex"))
      #expect(await eventually { m.selectedChatID != nil })
      #expect(fake.calls == ["newChat s-merge chat codex gpt-5.5-codex"])
    }
  }

  @Test func resolveStartsOneAgentAndStaysOnTheList() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first { $0.id == "s-merge" })
      m.perform(.resolve, on: s)
      m.perform(.resolve, on: s)
      #expect(!m.canPerform(.resolve, on: s))
      #expect(await eventually { m.banner != nil })
      #expect(fake.calls == ["newChat s-merge resolve conflict"])
      #expect(m.selectedChatID == nil)
      m.banner?.link?.open()
      #expect(await eventually { m.selectedChatID != nil })
      #expect(fake.world.transcripts[m.selectedChatID!]?.messages.first?.text == "/boss-repair")
    }
  }

  @Test func verifyAgainOpensAVerifyChat() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      let s = try #require(fake.world.sessions.first { $0.id == "s-merge" })
      m.verifyAgain(s)
      #expect(await eventually { m.selectedChatID != nil })
      #expect(fake.calls == ["newChat s-merge verify"])
      #expect(fake.world.transcripts[m.selectedChatID!]?.messages.first?.text == "/boss-verify 4801")
    }
  }
}

@MainActor
@Suite struct PreferencesTests {
  @Test func preferencesPersistAndDriveTheOpeningTab() throws {
    let defaults = try #require(UserDefaults(suiteName: "prefs-\(UUID().uuidString)"))
    let m = AppModel(preferences: defaults)
    m.ordering = .smallest
    let again = AppModel(preferences: defaults)
    #expect(again.ordering == .smallest)

    let w = FakeBackend.World.preview
    let merge = try #require(w.sessions.first { $0.id == "s-merge" })
    let working = try #require(w.sessions.first { $0.id == "s-working" })
    #expect(again.openingTab(for: merge) == .proof)
    #expect(again.openingTab(for: working) == .chats)
    again.opensOnReviewPage = false
    #expect(again.openingTab(for: merge) == .chats)
  }
}

@MainActor
@Suite struct ReviewPageActionTests {
  /// The web's proofApplies: the Review page view is offered only where a page, or a PR waiting
  /// on a review or merge, gives it something to show.
  @Test func theReviewPageIsOfferedOnlyWhereItApplies() throws {
    let w = FakeBackend.World.preview
    let m = AppModel(preferences: UserDefaults(suiteName: "review-action-\(UUID().uuidString)")!)
    let merge = try #require(w.sessions.first { $0.id == "s-merge" })
    let working = try #require(w.sessions.first { $0.id == "s-working" })
    #expect(m.applies(.proof, to: merge))
    #expect(!m.applies(.proof, to: working))
  }
}

@MainActor
@Suite struct SessionOpeningTests {
  let world = FakeBackend.World.preview

  /// What the selection observer does once the selected session's row is known.
  func settle(_ m: AppModel) {
    m.sessionSelected(world.sessions.first { $0.id == m.selectedSessionID })
  }

  @Test func aTabChosenFromARowsMenuIsTheTabItOpensOn() {
    let m = AppModel(preferences: UserDefaults(suiteName: "opening-\(UUID().uuidString)")!)
    m.open(sessionID: "s-merge", tab: .terminal)
    settle(m)
    #expect(m.detailTab == .terminal, "s-merge would otherwise open on its review page")
  }

  @Test func aSessionPickedWithNoTabOpensWhereItOpensByDefault() {
    let m = AppModel(preferences: UserDefaults(suiteName: "opening-\(UUID().uuidString)")!)
    m.detailTab = .terminal
    m.selectedSessionID = "s-merge"
    settle(m)
    #expect(m.detailTab == .proof)
  }

  @Test func aNamedChatSurvivesTheQuestionsDefault() throws {
    let m = AppModel(preferences: UserDefaults(suiteName: "opening-\(UUID().uuidString)")!)
    let asking = try #require(world.sessions.first { $0.need == .answer && !$0.attention.targetChatID.isEmpty })
    m.open(sessionID: asking.id, tab: .chats, chatID: "c-verify")
    settle(m)
    #expect(m.selectedChatID == "c-verify" && m.detailTab == .chats)
  }

  @Test func anOrchestratorOpensOnItsCoordinatorChatUntilAnotherSessionOpens() throws {
    let m = AppModel(preferences: UserDefaults(suiteName: "opening-\(UUID().uuidString)")!)
    let asking = try #require(world.sessions.first { $0.need == .answer && !$0.attention.targetChatID.isEmpty })
    let chats = ChatList(chats: [
      Chat(id: "c-ask", sessionID: asking.id, title: "Question", status: .question),
      Chat(id: "c-lead", sessionID: asking.id, title: "Lead", role: .coordinator),
    ])
    m.openCoordinator(of: asking)
    settle(m)
    #expect(m.detailTab == .chats)
    #expect(m.shownChat(in: chats, of: asking.id)?.id == "c-lead")
    m.selectedChatID = "c-ask"
    #expect(m.shownChat(in: chats, of: asking.id)?.id == "c-ask", "a chat picked by hand wins")

    m.selectedSessionID = "s-working"
    settle(m)
    #expect(m.coordinatorSessionID == nil)
    #expect(m.shownChat(in: chats, of: asking.id)?.id == "c-ask", "back to the list's own default")
  }

  @Test func findAndCommandKShareOneMatcher() {
    let m = AppModel(preferences: UserDefaults(suiteName: "opening-\(UUID().uuidString)")!)
    for s in world.sessions where !s.snoozedUntilChange && !s.branchName.isEmpty {
      m.search = s.branchName
      let listed = m.visible(world.sessions, repositories: []).map(\.id)
      #expect(listed.contains(s.id))
      #expect(Set(listed).isSubset(of: Set(SessionSearch.results(s.branchName, in: world.sessions).hits.map(\.id))))
    }
  }

  @Test func aNamedOpeningAppliesOnlyToTheSessionItNamed() {
    let m = AppModel(preferences: UserDefaults(suiteName: "opening-\(UUID().uuidString)")!)
    m.open(sessionID: "s-working", tab: .terminal)
    m.selectedSessionID = "s-merge"
    settle(m)
    #expect(m.detailTab == .proof)
  }
}

extension KeyboardFocusTests {
  /// The keys read whether a field in the key window takes typing, so they wait while another
  /// test holds the keyboard in one.
  @MainActor
  @Suite struct KeyboardTests {
    let sessions = SessionGrouping.groups(FakeBackend.World.preview.sessions).flatMap(\.sessions)

    func model() -> AppModel { AppModel(preferences: UserDefaults(suiteName: "keys-\(UUID())")!) }

    @Test func keylessVerifyAndNewChatKeysSendNothingToTheBackend() async throws {
      let keyless = FakeBackend(
        FakeBackend.World.preview, capabilities: BackendCapabilities.all.subtracting([.machineContent, .sessionActions]))
      let open = try #require(sessions.first { $0.prNumber != nil })

      try await withDependencies { $0.backend = BackendRouter(keyless) } operation: {
        let m = model()
        #expect(!m.handleSessionKey(AppModel.verifyAgainKey, session: open))
        #expect(!m.handleSessionKey("n", session: open))
        #expect(m.newChatSessionID == nil)
        #expect(!m.handleSessionKey("c", session: open))
        #expect(!m.isNewSessionShown)
        #expect(!m.handleListKey("n", columns: [sessions.map(\.id)]))
        #expect(!m.handleListKey("c", columns: [sessions.map(\.id)]))
        #expect(!m.isNewSessionShown)
        #expect(!m.handleSessionKey("m", session: open))
        #expect(!m.handleSessionKey("a", session: open))
        #expect(!m.handleSessionKey("e", session: open))
        #expect(m.handleSessionKey("d", session: open))
        let panel = MenuBarPanel(model: m)
        #expect(!panel.handle(.character("n"), rows: sessions))
        #expect(!panel.handle(.character("c"), rows: sessions))
        #expect(!m.isNewSessionShown)
        try await Task.sleep(for: .milliseconds(50))
        #expect(keyless.calls.isEmpty, "no newChat or other backend call is sent while keyless")
      }
    }

    var list: [[String]] { [sessions.map(\.id)] }

    /// As the web's board: the keys move a highlight and never open a session; Enter or → opens it.
    @Test func listKeysMoveTheHighlightWithoutOpening() {
      let m = model()
      #expect(m.handleListKey("j", columns: list))
      #expect(m.highlightedSessionID == sessions[0].id)
      m.moveSelection(.down, in: list)
      #expect(m.highlightedSessionID == sessions[1].id)
      #expect(m.handleListKey("k", columns: list))
      #expect(m.highlightedSessionID == sessions[0].id)
      #expect(m.selectedSessionID == nil, "moving opens nothing")
      #expect(m.openHighlighted(in: sessions))
      #expect(m.selectedSessionID == sessions[0].id)
    }

    @Test func listKeysOpenNewSessionFiltersAndShortcuts() {
      let m = model()
      #expect(m.handleListKey("f", columns: list))
      #expect(m.isFilterMenuShown)
      #expect(m.handleListKey("c", columns: list))
      #expect(m.isNewSessionShown)
      #expect(!m.handleListKey("m", columns: list), "the list has no session actions, as on the web")
    }

    /// On the board j and k stay in the highlighted card's column, and ← and → change column.
    @Test func boardKeysMoveWithinAndAcrossColumns() {
      let m = model()
      let board = [["a1", "a2"], [], ["c1", "c2", "c3"]]
      m.highlightedSessionID = "a2"
      #expect(m.handleListKey("j", columns: board))
      #expect(m.highlightedSessionID == "a2", "j stops at the column's end")
      m.moveSelection(.right, in: board)
      #expect(m.highlightedSessionID == "c2")
      #expect(m.handleListKey("j", columns: board))
      #expect(m.highlightedSessionID == "c3")
      m.moveSelection(.left, in: board)
      #expect(m.highlightedSessionID == "a2")
      #expect(m.selectedSessionID == nil, "moving opens nothing")
    }

    /// What a key or a ⋯ row left behind on the model and the backend.
    struct Effect: Equatable {
      var tab: DetailTab
      var renaming: String?
      var sendBack: String?
      var confirm: String?
      var opened: [URL]
      var copied: [String]
      var details: Bool
      var labels: String?
      var history: String?
      var chatTrash: String?
      var services: String?
      var moving: String?
      var leaving: Set<String>
      var calls: [String]
    }

    /// Every session action with a key: pressing it does what choosing the action does, on a
    /// session it applies to, so the key ⋯ shows beside a row runs that row.
    @Test func eachSessionKeyRunsTheActionShowingIt() async throws {
      func effect(from tab: DetailTab, _ act: (AppModel) -> Void) async throws -> Effect {
        let fake = FakeBackend.preview()
        let m = withDependencies { $0.backend = BackendRouter(fake) } operation: { model() }
        m.detailTab = tab
        var opened: [URL] = []
        var copied: [String] = []
        m.openExternal = { opened.append($0) }
        m.copy = { copied.append($0) }
        try await m.$machines.load()
        act(m)
        // The backend's actions run after the key returns.
        try await Task.sleep(for: .milliseconds(100))
        return Effect(
          tab: m.detailTab, renaming: m.renamingSessionID, sendBack: m.sendBackSession?.id, confirm: m.confirm?.title,
          opened: opened, copied: copied, details: m.isInspectorShown, labels: m.labelPickerSessionID,
          history: m.historySession?.id, chatTrash: m.chatTrashSession?.id,
          services: m.servicesSessionID, moving: m.movingSession?.id,
          leaving: m.leaving, calls: fake.calls)
      }
      let probe = withDependencies { $0.backend = BackendRouter(FakeBackend.preview()) } operation: { model() }
      try await probe.$machines.load()
      for action in SessionAction.allCases where !action.key.isEmpty {
        let s = try #require(sessions.first { probe.applies(action, to: $0) }, "a session \(action) applies to")
        // Starting on another view, so switching to any view shows.
        let start: DetailTab = action == .terminal ? .chats : .terminal
        var handled = false
        let pressed = try await effect(from: start) { handled = $0.handleSessionKey(action.key, session: s) }
        #expect(handled, "\(action.key) runs \(action)")
        #expect(try await pressed == effect(from: start) { $0.act(action, on: s) }, "\(action.key) runs \(action)")
        #expect(try await pressed != effect(from: start) { _ in }, "\(action) leaves something to see")
      }
    }

    @Test func vVerifiesASessionWithAPullRequestAgain() async throws {
      let fake = FakeBackend.preview()
      let m = withDependencies { $0.backend = BackendRouter(fake) } operation: { model() }
      let open = try #require(sessions.first { $0.prNumber != nil })
      let bare = try #require(sessions.first { $0.prNumber == nil })

      #expect(!m.handleSessionKey(AppModel.verifyAgainKey, session: bare), "nothing to verify without a pull request")
      #expect(m.handleSessionKey(AppModel.verifyAgainKey, session: open))
      for _ in 0..<40 where fake.calls.isEmpty { try await Task.sleep(for: .milliseconds(25)) }
      #expect(!fake.calls.isEmpty, "verifying again reaches the backend")
    }

    @Test func sessionKeysActOnTheOpenSession() throws {
      let m = model()
      #expect(m.handleSessionKey("3", session: sessions[0]))
      #expect(m.detailTab == .terminal)
      #expect(m.handleSessionKey("n", session: sessions[0]))
      #expect(m.newChatSessionID == sessions[0].id, "n is a new chat in the open session")
      let working = try #require(sessions.first { $0.group == .working })
      #expect(!m.handleSessionKey("m", session: working), "a working session has nothing to merge")
      let merge = try #require(sessions.first { $0.id == "s-merge" })
      #expect(m.handleSessionKey("m", session: merge))
      #expect(m.confirm?.title == "Merge PR #4801?")
      #expect(!m.handleSessionKey("x", session: merge))
    }
  }
}

@MainActor
@Suite struct SavedViewModelTests {
  @Test func openingAViewAppliesItsFilterAndNamesTheList() {
    let m = AppModel(preferences: UserDefaults(suiteName: "sv-\(UUID())")!)
    var f = FacetFilter()
    f.toggle(.status, "working")
    let v = SavedView(id: "v1", name: "In flight", filter: f)
    m.quick = QuickSelection(machine: "d-studio")
    m.open(v)
    #expect(m.quick.isEmpty && m.filter == f)
    #expect(m.sidebarSelection == .saved("v1"))
    #expect(m.currentTarget == "view:v1")
    #expect(m.title(repositories: [], machines: [], organizations: []) == "In flight")
    #expect(m.visible(FakeBackend.World.preview.sessions, repositories: []).allSatisfy { $0.group == .working })
    m.sidebarSelection = .view(.all)
    #expect(m.savedViewID == nil && m.filter.isEmpty)
  }
}

@MainActor
@Suite struct FilterBarModelTests {
  let sessions = FakeBackend.World.preview.sessions

  func model() -> AppModel { AppModel(preferences: UserDefaults(suiteName: "fb-\(UUID())")!) }

  @Test func aBuiltInViewShowsItsStatusAsAnUneditedChip() {
    let m = model()
    m.view = .needs
    #expect(m.filter.selection == [.needs: Set(SessionNeed.allCases.map(\.rawValue))])
    #expect(m.isFilterBarShown && m.isFiltered && m.filterResetLabel == nil)
    #expect(m.visible(sessions, repositories: []).allSatisfy { $0.need != nil })
  }

  @Test func removingAViewsChipKeepsTheViewAndOffersClear() {
    let m = model()
    m.view = .needs
    m.filter.clear(.needs)
    #expect(m.view == .needs && m.isFilterEdited && m.filterResetLabel == "Clear")
    #expect(m.visible(sessions, repositories: []).count == SessionGrouping.listed(sessions).count)
    m.resetFilter()
    #expect(m.filter == BuiltinView.needs.filter && m.filterResetLabel == nil)
  }

  @Test func aQuickPickIsAChipOnAllSessions() {
    let m = model()
    m.toggleQuick(.repository, "github.com/acme/web", sessions: sessions)
    #expect(m.filter.selection == [.repository: ["github.com/acme/web"]])
    #expect(m.filterResetLabel == "Clear")
    // Removing the chip unlights the sidebar row.
    m.filter.clear(.repository)
    #expect(m.quick.isEmpty)
  }

  @Test func aSavedViewHidesItsChipsUntilEditedOrTheFilterMenuOpens() {
    let m = model()
    var f = FacetFilter()
    f.toggle(.status, "working")
    m.open(SavedView(id: "v1", name: "In flight", filter: f))
    #expect(!m.isFilterBarShown)
    m.isFilterMenuShown = true
    #expect(m.isFilterBarShown && m.filterResetLabel == nil)
    m.filter.toggle(.agent, "claude")
    #expect(m.filterResetLabel == "Reset")
    m.resetFilter()
    #expect(m.filter == f)
  }

  @Test func clearFiltersGoesBackToAllSessionsWithFindClosed() {
    let m = model()
    m.view = .working
    m.filter.toggle(.agent, "claude")
    m.search = "terminal"
    m.isFindShown = true
    m.clearFilters()
    #expect(m.view == .all && m.filter.isEmpty && m.search.isEmpty && !m.isFindShown && !m.isFiltered)
  }
}

@Suite struct NewSessionTests {
  @Test func aSessionFromAnIssueTakesItsTitle() async throws {
    let fake = FakeBackend.preview()
    let repo = try #require(fake.world.repositories.first)
    let issue = try #require(try await fake.issues(repo, machineID: "d-studio", query: "merge policy").first)
    var created: Session?
    for try await e in fake.startSession(NewSession(kind: .issue, repository: repo, machineID: "d-studio", baseBranch: "main", issue: issue)) {
      if case .created(let s) = e { created = s }
    }
    #expect(created?.title == "[BOS-2812] Show the merge policy in the inspector")
  }

  @MainActor @Test func aLinkedPRWithASessionOpensItThereElseSaysItCannot() {
    let m = AppModel()
    let s = Session(id: "s12", title: "", repoOriginURL: "https://github.com/acme/web", prNumber: 12)
    let parent = PullRequestRef(URL(string: "https://github.com/acme/web/pull/12"))!
    #expect(m.openPullRequest(parent, in: [s]))
    #expect(m.selectedSessionID == "s12")
    let unknown = PullRequestRef(URL(string: "https://github.com/acme/web/pull/99"))!
    #expect(!m.openPullRequest(unknown, in: [s]))
    #expect(m.selectedSessionID == "s12", "nothing opened, so the open session stays")
  }
}

@MainActor
@Suite struct TypingTests {
  /// Typing "1" into a chat's message box is the character, never the review page shortcut.
  @Test func aKeyTypedIntoATextFieldIsNeverAShortcut() {
    #expect(AppModel.isTextEntry(NSTextView()))
    #expect(!AppModel.isTextEntry(NSView()))
    #expect(!AppModel.isTextEntry(nil))
  }
}

/// WorkOS refusing every device sign-in, keeping the client each one named.
final class RefusingDeviceFlow: URLProtocol, @unchecked Sendable {
  static let clientIDs = Mutex<[String]>([])
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() {
    let body = request.httpBody ?? request.httpBodyStream.map(Self.drain) ?? Data()
    let form = URLComponents(string: "?" + String(decoding: body, as: UTF8.self))?.queryItems ?? []
    if let id = form.first(where: { $0.name == "client_id" })?.value { Self.clientIDs.withLock { $0.append(id) } }
    let response = HTTPURLResponse(url: request.url!, statusCode: 400, httpVersion: nil, headerFields: nil)!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocol(self, didLoad: Data("{}".utf8))
    client?.urlProtocolDidFinishLoading(self)
  }
  override func stopLoading() {}

  static func drain(_ stream: InputStream) -> Data {
    stream.open()
    defer { stream.close() }
    var data = Data()
    var buffer = [UInt8](repeating: 0, count: 1024)
    while stream.hasBytesAvailable {
      let n = stream.read(&buffer, maxLength: buffer.count)
      if n <= 0 { break }
      data.append(buffer, count: n)
    }
    return data
  }
}

/// WorkOS refusing a stored sign-in, in the JSON only WorkOS itself answers with.
final class RefusingRefresh: URLProtocol, @unchecked Sendable {
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() {
    let response = HTTPURLResponse(url: request.url!, statusCode: 400, httpVersion: nil, headerFields: nil)!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocol(self, didLoad: Data(#"{"error":"invalid_grant"}"#.utf8))
    client?.urlProtocolDidFinishLoading(self)
  }
  override func stopLoading() {}
}
