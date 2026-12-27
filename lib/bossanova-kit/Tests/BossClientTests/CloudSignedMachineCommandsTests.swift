import BossCore
import BossProto
import Connect
import Foundation
import Testing

@testable import BossClient

/// bossd admits `list_tracker_issues`, `run_cron_job_now`, `delete_cron_job`, `update_repo`,
/// `update_daemon_settings`, `remove_account` and `test_account` only with a viewer signature,
/// and `list_cron_jobs` and `empty_trash` fan out to every machine of the caller
/// (`lib/bossalib/kit/daemoncaps/admission.go`). The Mac names the machine in these requests, so
/// each must leave signed for that machine, with no session read, over the arm bosso relays.
@Suite struct CloudSignedMachineCommandsTests {
  private static let repository = Repository(
    id: "r1", displayName: "web", originURL: "git@example.com:web.git", organizationID: "org-1",
    machineRepoIDs: ["dmn_studio": "repo-on-studio"])

  @Test func trackerIssuesAreSignedForTheNamedMachineWithoutASessionRead() async throws {
    let mac = try SignedMac()
    _ = try await mac.backend.issues(Self.repository, machineID: "dmn_studio", query: "login")

    #expect(mac.procedures == ["ProxyListTrackerIssues"])
    let request = try mac.request("ProxyListTrackerIssues")
    let statement = try mac.statement(of: request)
    #expect(statement.daemonID == "dmn_studio")
    #expect(statement.viewerDeviceID == mac.keys.deviceID)
    #expect(statement.command == ViewerCommand.listTrackerIssues(try mac.sent(Bossanova_V1_ProxyListTrackerIssuesRequest.self, request)))
    #expect(statement.command.listTrackerIssues.repoID == "repo-on-studio")
    #expect(statement.command.listTrackerIssues.query == "login")
    #expect(!statement.command.listTrackerIssues.hasSource)
  }

  @Test func cronActionsAreSignedForTheJobsMachine() async throws {
    let mac = try SignedMac()
    let job = ScheduledJob(id: "job_1", machineID: "dmn_studio", name: "Nightly", prompt: "sweep", schedule: "0 2 * * *")
    _ = try await mac.backend.runJobNow(job)
    try await mac.backend.deleteJob(job)

    let run = try mac.statement(of: try mac.request("ProxyRunCronJobNow"))
    #expect(run.command.runCronJobNow.id == "job_1")
    let delete = try mac.statement(of: try mac.request("ProxyDeleteCronJob"))
    #expect(delete.command.deleteCronJob.id == "job_1")
    for statement in [run, delete] {
      #expect(statement.daemonID == "dmn_studio")
      #expect(statement.viewerDeviceID == mac.keys.deviceID)
    }
    #expect(!mac.procedures.contains("ProxyGetSession"))
  }

  @Test func repoSettingsAreSignedWithEveryOptionalFieldsPresenceKept() async throws {
    let mac = try SignedMac()
    var settings = RepoSettings(displayName: "Web", mergeStrategy: .squash, canAutoMerge: true, hasSealedScripts: true)
    settings.updatedAt = Date(timeIntervalSince1970: 1_700_000_000)
    try await mac.backend.updateRepoSettings(Self.repository, machineID: "dmn_studio", settings)

    let request = try mac.request("ProxyUpdateRepo")
    let statement = try mac.statement(of: request)
    let sent = try mac.sent(Bossanova_V1_ProxyUpdateRepoRequest.self, request)
    #expect(statement.daemonID == "dmn_studio")
    #expect(statement.command == ViewerCommand.updateRepo(sent))
    let arm = statement.command.updateRepo
    #expect(arm.repoID == "repo-on-studio")
    #expect(arm.displayName == "Web")
    #expect(arm.mergeStrategy == .squash)
    #expect(arm.canAutoMerge)
    #expect(arm.hasExpectedUpdatedAt && arm.expectedUpdatedAt == sent.expectedUpdatedAt)
    #expect(!sent.hasSetupScript && !arm.hasSetupScript, "sealed scripts stay unsent and unsigned")
    #expect(!arm.hasLinearKey && !arm.hasSentryKey)
  }

  @Test func machineSettingsAreSignedOverTheUpdateBossoRelays() async throws {
    let mac = try SignedMac()
    try await mac.backend.updateMachineSettings(
      machineID: "dmn_studio", MachineSettings(name: "studio", pollIntervalSeconds: 30, defaultAgent: "claude"))
    _ = try await mac.backend.setEncryptionRequired(machineID: "dmn_studio", true)

    let updates = mac.requests("ProxyUpdateDaemonSettings")
    #expect(updates.count == 2)
    for request in updates {
      let statement = try mac.statement(of: request)
      let sent = try mac.sent(Bossanova_V1_ProxyUpdateDaemonSettingsRequest.self, request)
      #expect(statement.daemonID == "dmn_studio")
      #expect(statement.command == ViewerCommand.updateDaemonSettings(sent))
      #expect(statement.command.updateDaemonSettings.update == sent.update)
    }
    let first = try mac.statement(of: updates[0]).command.updateDaemonSettings.update
    #expect(first.daemonName == "studio" && first.pollIntervalSeconds == 30 && first.defaultAgent == "claude")
    #expect(!first.hasIsEncryptionRequired)
    #expect(try mac.statement(of: updates[1]).command.updateDaemonSettings.update.isEncryptionRequired)
  }

  @Test func accountRemovalAndTestAreSignedForTheNamedMachine() async throws {
    let mac = try SignedMac()
    try await mac.backend.removeAgentAccount(machineID: "dmn_studio", id: "acct_1")
    _ = try await mac.backend.testAgentAccount(machineID: "dmn_studio", id: "acct_1")

    let remove = try mac.statement(of: try mac.request("ProxyRemoveAgentAccount"))
    #expect(remove.command.removeAccount.id == "acct_1")
    let test = try mac.statement(of: try mac.request("ProxyTestAgentAccount"))
    #expect(test.command.testAccount.id == "acct_1")
    for statement in [remove, test] {
      #expect(statement.daemonID == "dmn_studio")
      #expect(statement.viewerDeviceID == mac.keys.deviceID)
    }
  }

  @Test func aSoftwareUpdateAndARestartAreSignedForTheNamedMachine() async throws {
    let mac = try SignedMac()
    _ = try await mac.backend.updateSoftware(machineID: "dmn_studio")
    _ = try await mac.backend.restartMachine(id: "dmn_studio")

    let update = try mac.statement(of: try mac.request("ProxyUpdateDaemonSoftware"))
    #expect(update.command == ViewerCommand.updateDaemonSoftware(.init()))
    let restart = try mac.statement(of: try mac.request("ProxyRestartDaemon"))
    #expect(restart.command == ViewerCommand.restartDaemon(.init()))
    #expect(update.daemonID == "dmn_studio" && restart.daemonID == "dmn_studio")
  }

  /// bosso fans these out and each machine takes the signature naming it (`AttachViewerSignature`
  /// in `services/bosso/internal/daemonproxy/command_results.go`), so one header carries a
  /// signature per machine of the caller.
  @Test func fleetReadsAndEmptyTrashCarryOneSignaturePerMachine() async throws {
    let mac = try SignedMac(
      daemons: [SignedMac.daemon("dmn_studio"), SignedMac.daemon("dmn_laptop")])
    _ = try await mac.backend.scheduledJobs()
    _ = try await mac.backend.emptyTrash()

    #expect(mac.procedures == ["ListDaemons", "ProxyListCronJobs", "ListDaemons", "ProxyEmptyTrash"])
    let jobs = try mac.statements(of: try mac.request("ProxyListCronJobs"))
    #expect(jobs.map(\.daemonID) == ["dmn_studio", "dmn_laptop"])
    for statement in jobs {
      #expect(statement.command.listCronJobs == Bossanova_V1_ListCronJobsCommand())
      #expect(statement.viewerDeviceID == mac.keys.deviceID)
    }

    let trashRequest = try mac.request("ProxyEmptyTrash")
    let trash = try mac.statements(of: trashRequest)
    #expect(trash.map(\.daemonID) == ["dmn_studio", "dmn_laptop"])
    let sent = try mac.sent(Bossanova_V1_ProxyEmptyTrashRequest.self, trashRequest)
    #expect(!sent.hasDaemonID, "the trash is emptied on every machine, not one")
    for statement in trash {
      #expect(statement.command == ViewerCommand.emptyTrash(sent))
      #expect(!statement.command.emptyTrash.hasOlderThan)
    }
  }

  @Test func aFleetWithNoMachinesLeavesUnsigned() async throws {
    let mac = try SignedMac(daemons: [])
    _ = try await mac.backend.scheduledJobs()

    let request = try mac.request("ProxyListCronJobs")
    #expect(request.headers[ViewerCommand.headerName] == nil)
  }
}
