import BossClient
import BossCore
import Dependencies
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct FirstRunTests {
  let missing = SetupFinding(
    id: SkillsStep.findingID, title: "Installed skills match daemon version", status: .missing,
    fixCommand: "boss skills install")

  @Test func theSkillsStepComesBeforeTheAgentsOnlyWhileSkillsNeedAttention() {
    #expect(
      FirstRunView.steps(asksAccount: true, skills: missing) == [.account, .skills, .agents, .repositories, .firstSession])
    var current = missing
    current.status = .ok
    #expect(FirstRunView.steps(asksAccount: true, skills: current) == [.account, .agents, .repositories, .firstSession])
    #expect(FirstRunView.steps(asksAccount: true, skills: missing, asksRecovery: true, isCloudOnly: true) == [.account, .firstSession])
    #expect(FirstRunView.steps(asksAccount: true, skills: nil) == [.account, .agents, .repositories, .firstSession])
  }

  @Test func aRunThatOpensSignedInStartsAfterTheAccountStep() {
    #expect(FirstRunView.steps(asksAccount: false, skills: missing) == [.skills, .agents, .repositories, .firstSession])
    #expect(FirstRunView.steps(asksAccount: false, skills: nil) == [.agents, .repositories, .firstSession])
  }

  /// A first launch reads the list before bossd is up, which used to look like a failure.
  @Test("a list read while bossd starts is getting ready, not failing @onboarding-auth.AC541203")
  func aListReadWhileBossdStartsIsGettingReady() {
    let router = BackendRouter(FakeBackend(crossesNetwork: false))
    withDependencies { $0.backend = router } operation: {
      let model = AppModel()
      let state = LoadErrorState(error: BackendError(.offline, "bossd is not responding"), model: model)
      #expect(!state.isStarting, "an app that starts no bossd has nothing to wait for")
      model.runBoss = { _ in }
      #expect(state.isStarting)
      model.daemon = AppModel.DaemonInfo(phase: .starting, isManagedByApp: true)
      #expect(state.isStarting)
      model.daemon = AppModel.DaemonInfo(phase: .running, isManagedByApp: true)
      #expect(!state.isStarting)
      model.daemon = AppModel.DaemonInfo(phase: .starting, isManagedByApp: true)
      router.set(FakeBackend(crossesNetwork: true))
      #expect(!state.isStarting, "the cloud does not wait for this Mac’s bossd")
    }
  }

  @Test func onlyBossFixCommandsRunFromTheApp() {
    #expect(SkillsStep.arguments("boss skills install") == ["skills", "install"])
    #expect(SkillsStep.arguments("boss daemon restart") == ["daemon", "restart"])
    #expect(SkillsStep.arguments("codex login") == nil)
    #expect(SkillsStep.arguments("boss") == nil)
    #expect(SkillsStep.arguments(nil) == nil)
  }

  @Test func theButtonNamesWhatTheFixDoes() {
    #expect(SkillsStep.actionTitle(["skills", "install"]) == "Install Skills")
    #expect(SkillsStep.actionTitle(["skills", "sync"]) == "Update Skills")
    #expect(SkillsStep.actionTitle(["daemon", "restart"]) == "Restart Bossanova on this Mac")
  }
}

@MainActor
@Suite struct RepoSetupTests {
  let web = Repository(id: "github.com/acme/web", displayName: "web", originURL: "https://github.com/acme/web")
  let api = Repository(id: "github.com/acme/api", displayName: "api", originURL: "git@github.com:acme/api.git")
  let docs = Repository(id: "github.com/acme/docs", displayName: "docs", originURL: "")

  @Test func onlyTickedRepositoriesThisMacLacksCloneIntoCode() async {
    let mac = FakeBackend()
    let setup = RepoSetup(home: "/Users/me")
    setup.onThisMac = [web.id]
    setup.toggle(docs)
    #expect(await setup.run([web, api, docs], on: mac))
    #expect(mac.calls == ["clone github.com/acme/api /Users/me/Code/api"])
    #expect(setup.progress == [api.id: .done])
    #expect(setup.pending([web, api, docs]).isEmpty)
  }

  @Test func aFailedCloneStaysOnTheStepWithItsReason() async {
    let setup = RepoSetup(home: "/Users/me")
    #expect(await setup.run([api], on: UnconfiguredBackend()) == false)
    guard case .failed(let why) = setup.progress[api.id] else {
      Issue.record("expected a failure, got \(String(describing: setup.progress[api.id]))")
      return
    }
    #expect(!why.isEmpty)
    #expect(setup.pending([api]) == [api])
  }

  @Test func gitClonesTheRecordedOriginOrAnHTTPSURL() {
    #expect(web.cloneURL == "https://github.com/acme/web")
    #expect(api.cloneURL == "git@github.com:acme/api.git")
    #expect(docs.cloneURL == "https://github.com/acme/docs")
  }
}
