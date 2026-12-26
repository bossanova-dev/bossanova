import BossClient
import BossCore
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct MachineEncryptionTests {
  @Test("Daemons list declares Encryption column and formats On/Off labels @web-dashboard.AC294505")
  func machinesPageDeclaresEncryptionColumnAndFormatsLabels() {
    #expect(MachinesPage.columns.map(\.title).contains("Encryption"))
    #expect(MachinesPage.encryptionLabel(true) == "On")
    #expect(MachinesPage.encryptionLabel(false) == "Off")
    #expect(MachinesPage.encryptionLabel(nil) == "")
  }

  @Test func rowStateIsNilWhenEncryptionIsNotReported() {
    #expect(MachineEncryptionState.resolve(capabilities: .all, isEncryptionRequired: nil, machineName: "studio") == nil)
    #expect(
      MachineEncryptionState.resolve(capabilities: [.localSurface], isEncryptionRequired: nil, machineName: "This Mac")
        == nil
    )
  }

  @Test("Local backend offers toggle with off warning and immediate on @web-dashboard.AC294506")
  func localBackendOffersToggleWithOffWarningAndImmediateOn() throws {
    let localCaps: BackendCapabilities = [.machineContent, .localSurface]

    let onState = try #require(
      MachineEncryptionState.resolve(capabilities: localCaps, isEncryptionRequired: true, machineName: "This Mac")
    )
    #expect(onState.control == .toggle(isOn: true))
    #expect(onState.description == nil)
    let offAction = onState.toggleAction(requestedOn: false)
    guard case .confirm(let confirm) = offAction else {
      Issue.record("Expected confirmation when turning off local encryption, got \(offAction)")
      return
    }
    #expect(confirm.targetValue == false)
    #expect(confirm.isDestructive)
    #expect(confirm.message == "Cloud browsers and apps without keys can then read and type into this Mac's terminals.")

    let offState = try #require(
      MachineEncryptionState.resolve(capabilities: localCaps, isEncryptionRequired: false, machineName: "This Mac")
    )
    #expect(offState.control == .toggle(isOn: false))
    #expect(offState.description == nil)
    #expect(offState.toggleAction(requestedOn: true) == .apply(true))
  }

  @Test("Cloud backend offers confirmed Turn on when off and read-only On when on @web-dashboard.AC294507")
  func cloudBackendOffersConfirmedTurnOnWhenOffAndReadOnlyOnWhenOn() throws {
    let cloudCaps: BackendCapabilities = .all
    #expect(!cloudCaps.contains(.localSurface))

    let offState = try #require(
      MachineEncryptionState.resolve(capabilities: cloudCaps, isEncryptionRequired: false, machineName: "studio")
    )
    #expect(offState.control == .turnOnButton(label: "Turn on…"))
    #expect(offState.description == nil)
    let confirm = try #require(offState.confirmation)
    #expect(confirm.title == "Require encryption on studio?")
    #expect(
      confirm.message
        == "Browsers and apps that haven't been verified lose access to this machine's sessions, terminals and transcripts. You can't turn this off from the web; only someone at the machine can."
    )
    #expect(confirm.confirmLabel == "Require encryption")
    #expect(!confirm.isDestructive)
    #expect(confirm.targetValue == true)

    let onState = try #require(
      MachineEncryptionState.resolve(capabilities: cloudCaps, isEncryptionRequired: true, machineName: "studio")
    )
    #expect(onState.control == .readOnly(text: "On"))
    #expect(onState.description == "Turn it off on that computer (TUI, CLI or local MCP)")
    #expect(onState.confirmation == nil)
  }

  @Test("Applying encryption response updates only the switch and preserves unsaved form edits @web-dashboard.AC294507")
  func applyResponseUpdatesOnlyEncryptionAndPreservesUnsavedFormEdits() {
    var saved: MachineSettings? = MachineSettings(
      worktreeBaseDir: "/old",
      pollIntervalSeconds: 30,
      defaultAgent: "claude",
      isEncryptionRequired: false
    )
    var settings = MachineSettings(
      worktreeBaseDir: "/unsaved",
      pollIntervalSeconds: 90,
      defaultAgent: "codex",
      isEncryptionRequired: false
    )
    let returned = MachineSettings(
      worktreeBaseDir: "/server",
      pollIntervalSeconds: 60,
      defaultAgent: "claude",
      isEncryptionRequired: true
    )

    let err = MachineEncryptionState.applyResponse(
      requestedOn: true,
      returned: returned,
      machineName: "studio",
      settings: &settings,
      saved: &saved
    )
    #expect(err == nil)
    #expect(settings.isEncryptionRequired == true)
    #expect(saved?.isEncryptionRequired == true)
    #expect(settings.worktreeBaseDir == "/unsaved")
    #expect(settings.pollIntervalSeconds == 90)
    #expect(settings.defaultAgent == "codex")
    #expect(saved?.worktreeBaseDir == "/old")
    #expect(saved?.pollIntervalSeconds == 30)
    #expect(saved?.defaultAgent == "claude")
    #expect(settings != saved)

    var cleanSaved: MachineSettings? = MachineSettings(worktreeBaseDir: "/same", isEncryptionRequired: false)
    var cleanSettings = cleanSaved!
    let cleanErr = MachineEncryptionState.applyResponse(
      requestedOn: true,
      returned: returned,
      machineName: "studio",
      settings: &cleanSettings,
      saved: &cleanSaved
    )
    #expect(cleanErr == nil)
    #expect(cleanSettings == cleanSaved)
  }

  @Test func applyResponseReportsOlderDaemonErrorWhenTurnOnReturnsFalse() {
    var saved: MachineSettings? = MachineSettings(worktreeBaseDir: "/wt", isEncryptionRequired: false)
    var settings = saved!
    let returned = MachineSettings(worktreeBaseDir: "/wt", isEncryptionRequired: false)

    let onErr = MachineEncryptionState.applyResponse(
      requestedOn: true,
      returned: returned,
      machineName: "studio",
      settings: &settings,
      saved: &saved
    )
    #expect(
      onErr == "studio runs a Boss version that can't turn on encryption from the web. Update Boss on that machine."
    )
    #expect(settings.isEncryptionRequired == false)
    #expect(saved?.isEncryptionRequired == false)

    let offErr = MachineEncryptionState.applyResponse(
      requestedOn: false,
      returned: returned,
      machineName: "studio",
      settings: &settings,
      saved: &saved
    )
    #expect(offErr == nil)
  }

  @Test func errorMessageMapsDeviceNotVerifiedToNoticeText() {
    #expect(
      MachineEncryptionState.errorMessage(for: BackendError.deviceNotVerified)
        == BackendError.deviceNotVerified.message
    )
    #expect(
      MachineEncryptionState.errorMessage(for: BackendError(.failed, "something failed"))
        == "something failed"
    )
  }
}
