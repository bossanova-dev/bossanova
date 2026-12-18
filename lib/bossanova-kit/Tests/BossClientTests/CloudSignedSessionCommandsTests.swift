import BossCore
import BossProto
import Connect
import Foundation
import Testing

@testable import BossClient

/// bossd admits `resurrect_session`, `remove_session`, `start_session_serve`, `stop_session_serve`,
/// `get_session_timeline`, `send_back_to_repair` and `update_chat_title` only with a viewer
/// signature (`lib/bossalib/kit/daemoncaps/admission.go`). Each of the Mac's session-routed calls
/// must leave with `Bossanova-Viewer-Command` naming the session's machine over the arm bosso
/// relays.
@Suite struct CloudSignedSessionCommandsTests {
  /// The enrolled gate still holds these back (`CloudBackend.fullMachineContentProcedures`), so
  /// the gate is lifted to watch them leave.
  @Test func trashActionsAreSignedForTheSessionsMachine() async throws {
    let mac = try SignedMac(admitsEverything: true)
    _ = try await mac.backend.restoreSession(id: "sess_1")
    try await mac.backend.deleteSession(id: "sess_1")

    let restoreRequest = try mac.request("ProxyResurrectSession")
    let restore = try mac.statement(of: restoreRequest)
    #expect(restore.command == ViewerCommand.resurrectSession(try mac.sent(Bossanova_V1_ProxyResurrectSessionRequest.self, restoreRequest)))
    #expect(restore.command.resurrectSession.sessionID == "sess_1")

    let removeRequest = try mac.request("ProxyRemoveSession")
    let remove = try mac.statement(of: removeRequest)
    #expect(remove.command == ViewerCommand.removeSession(try mac.sent(Bossanova_V1_ProxyRemoveSessionRequest.self, removeRequest)))
    #expect(remove.command.removeSession.sessionID == "sess_1")

    for statement in [restore, remove] {
      #expect(statement.daemonID == "dmn_test")
      #expect(statement.viewerDeviceID == mac.keys.deviceID)
    }
  }

  @Test func servingTimelineAndSendBackAreSignedForTheSessionsMachine() async throws {
    var sentBack = Bossanova_V1_ProxySendBackToRepairResponse()
    sentBack.isSentBack = true
    let mac = try SignedMac(responses: ["ProxySendBackToRepair": try sentBack.serializedData()], admitsEverything: true)
    try await mac.backend.setServing(sessionID: "sess_1", on: true)
    try await mac.backend.setServing(sessionID: "sess_1", on: false)
    _ = try await mac.backend.timeline(sessionID: "sess_1")
    let session = Session(id: "sess_1", title: "Fix", prHeadSHA: "abc123")
    try await mac.backend.sendBack(session, note: "Needs the migration too")

    let start = try mac.statement(of: try mac.request("ProxyStartSessionServe"))
    #expect(start.command.startSessionServe.sessionID == "sess_1")
    let stop = try mac.statement(of: try mac.request("ProxyStopSessionServe"))
    #expect(stop.command.stopSessionServe.sessionID == "sess_1")
    let timeline = try mac.statement(of: try mac.request("ProxyGetSessionTimeline"))
    #expect(timeline.command.getSessionTimeline.sessionID == "sess_1")

    let sendBackRequest = try mac.request("ProxySendBackToRepair")
    let sendBack = try mac.statement(of: sendBackRequest)
    #expect(sendBack.command == ViewerCommand.sendBackToRepair(try mac.sent(Bossanova_V1_ProxySendBackToRepairRequest.self, sendBackRequest)))
    #expect(sendBack.command.sendBackToRepair.sessionID == "sess_1")
    #expect(sendBack.command.sendBackToRepair.expectedHeadSha == "abc123")
    #expect(sendBack.command.sendBackToRepair.note == "Needs the migration too")

    for statement in [start, stop, timeline, sendBack] {
      #expect(statement.daemonID == "dmn_test")
      #expect(statement.viewerDeviceID == mac.keys.deviceID)
    }
  }

  @Test func chatRenameIsSignedForTheSessionsMachine() async throws {
    let mac = try SignedMac()
    try await mac.backend.renameChat(sessionID: "sess_1", chatID: "chat_1", title: "Flaky test")

    #expect(mac.procedures == ["ProxyGetSession", "ProxyUpdateChatTitle"])
    let request = try mac.request("ProxyUpdateChatTitle")
    let statement = try mac.statement(of: request)
    #expect(statement.daemonID == "dmn_test")
    #expect(statement.command == ViewerCommand.updateChatTitle(try mac.sent(Bossanova_V1_ProxyUpdateChatTitleRequest.self, request)))
    #expect(statement.command.updateChatTitle.agentSessionID == "chat_1")
    #expect(statement.command.updateChatTitle.title == "Flaky test")
  }
}
