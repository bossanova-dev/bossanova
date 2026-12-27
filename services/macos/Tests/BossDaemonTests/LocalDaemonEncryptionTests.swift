import BossClient
import BossCore
import BossProto
import Testing

@testable import BossDaemon

@Suite struct LocalDaemonEncryptionTests {
  @Test func onlyLocalBackendAdvertisesLocalSurface() {
    #expect(LocalDaemonBackend().capabilities.contains(.localSurface))
    #expect(!BackendCapabilities.all.contains(.localSurface))
    #expect(!FakeBackend().capabilities.contains(.localSurface))
  }

  @Test func machineSettingsMapsEncryptionRequiredFromGlobalSettings() {
    var onProto = Bossanova_V1_GlobalSettings()
    onProto.worktreeBaseDir = "/tmp/worktrees"
    onProto.pollIntervalSeconds = 45
    onProto.defaultAgent = "claude"
    onProto.errorTrackingEnabled = true
    onProto.eventTracingEnabled = false
    onProto.isEncryptionRequired = true

    let onSettings = LocalDaemonBackend.machineSettings(from: onProto)
    #expect(onSettings.worktreeBaseDir == "/tmp/worktrees")
    #expect(onSettings.pollIntervalSeconds == 45)
    #expect(onSettings.defaultAgent == "claude")
    #expect(onSettings.isErrorTrackingEnabled == true)
    #expect(onSettings.isEventTracingEnabled == false)
    #expect(onSettings.isEncryptionRequired == true)

    var offProto = onProto
    offProto.isEncryptionRequired = false
    let offSettings = LocalDaemonBackend.machineSettings(from: offProto)
    #expect(offSettings.isEncryptionRequired == false)
  }

  @Test func machineSettingsNamesTheAgentsAPersonAdded() {
    var agent = Bossanova_V1_AgentSettings()
    agent.name = "goose"
    agent.config = ["agent": #"{"display_name":"Goose","command":"goose","args":["acp"]}"#]
    var builtIn = Bossanova_V1_AgentSettings()
    builtIn.name = "claude"
    var g = Bossanova_V1_GlobalSettings()
    g.agents = [builtIn, agent]
    #expect(LocalDaemonBackend.machineSettings(from: g).addedAgents == [AddedAgent(name: "goose", title: "Goose")])
  }

  @Test func encryptionUpdateRequestSetsOnlyIsEncryptionRequired() {
    for on in [true, false] {
      let req = LocalDaemonBackend.encryptionUpdateRequest(on)
      #expect(req.hasIsEncryptionRequired)
      #expect(req.isEncryptionRequired == on)
      #expect(!req.hasWorktreeBaseDir)
      #expect(!req.hasPollIntervalSeconds)
      #expect(!req.hasDefaultAgent)
      #expect(!req.hasErrorTrackingEnabled)
      #expect(!req.hasEventTracingEnabled)
      #expect(!req.hasPosthogProjectToken)
      #expect(!req.hasPosthogHost)
      #expect(req.agents.isEmpty)
    }
  }

  @Test func settingsUpdateRequestDoesNotSetIsEncryptionRequired() {
    for on in [true, false] {
      let settings = MachineSettings(
        worktreeBaseDir: "/tmp/wt",
        pollIntervalSeconds: 30,
        defaultAgent: "codex",
        isErrorTrackingEnabled: true,
        isEventTracingEnabled: true,
        isEncryptionRequired: on
      )
      let req = LocalDaemonBackend.settingsUpdateRequest(settings)
      #expect(req.worktreeBaseDir == "/tmp/wt")
      #expect(req.pollIntervalSeconds == 30)
      #expect(req.defaultAgent == "codex")
      #expect(req.errorTrackingEnabled == true)
      #expect(req.eventTracingEnabled == true)
      #expect(!req.hasIsEncryptionRequired)
    }
  }
}
