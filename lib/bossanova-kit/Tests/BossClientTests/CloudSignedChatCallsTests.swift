import BossProto
import Connect
import Foundation
import Testing

@testable import BossClient

/// bossd admits `get_chat_transcript`, `stop_chat`, `record_chat`, `delete_chat` and
/// `restore_chat` only with a viewer signature (`lib/bossalib/kit/daemoncaps/admission.go`), so
/// each of the Mac's calls must carry `Bossanova-Viewer-Command` over the arm bosso relays.
@Suite struct CloudSignedChatCallsTests {
  @Test func transcriptReadIsSignedForTheSessionsDaemon() async throws {
    let mac = try SignedMac()
    _ = try await mac.backend.transcript(sessionID: "sess_1", chatID: "chat_1")

    #expect(mac.procedures == ["ProxyGetSession", "ProxyGetChatTranscript"])
    let request = try mac.request("ProxyGetChatTranscript")
    let statement = try mac.statement(of: request)
    #expect(statement.daemonID == "dmn_test")
    #expect(statement.viewerDeviceID == mac.keys.deviceID)
    #expect(statement.nonce.count == ViewerCommand.nonceSize)

    let sent = try mac.sent(Bossanova_V1_ProxyGetChatTranscriptRequest.self, request)
    #expect(statement.command == ViewerCommand.getChatTranscript(sent))
    #expect(statement.command.getChatTranscript.sessionID == "sess_1")
    #expect(statement.command.getChatTranscript.agentSessionID == "chat_1")
    #expect(statement.command.getChatTranscript.shouldIncludeActivity)
  }

  /// A whole long chat is megabytes the Mac reads again every few seconds and takes seconds to
  /// open, so it reads the newest 400 messages, as the web's `TRANSCRIPT_LIMIT` does, and signs
  /// that limit, since the daemon checks the arm it receives.
  @Test func transcriptReadAsksForOnlyTheNewestMessages() async throws {
    let mac = try SignedMac()
    _ = try await mac.backend.transcript(sessionID: "sess_1", chatID: "chat_1")

    let request = try mac.request("ProxyGetChatTranscript")
    #expect(try mac.sent(Bossanova_V1_ProxyGetChatTranscriptRequest.self, request).maxMessages == 400)
    #expect(try mac.statement(of: request).command.getChatTranscript.maxMessages == 400)
  }

  @Test func chatControlsAreSignedOverTheArmBossoRelays() async throws {
    let mac = try SignedMac()
    try await mac.backend.stopChat(sessionID: "sess_1", chatID: "chat_stop")
    try await mac.backend.deleteChat(sessionID: "sess_1", chatID: "chat_del")
    try await mac.backend.restoreChat(sessionID: "sess_1", chatID: "chat_res")
    _ = try await mac.backend.record(sessionID: "sess_1", chatID: "chat_rec", title: "Nightly", resume: true)

    let stop = try mac.statement(of: try mac.request("ProxyStopChat"))
    #expect(stop.command.stopChat.sessionID == "sess_1")
    #expect(stop.command.stopChat.agentSessionID == "chat_stop")

    let delete = try mac.statement(of: try mac.request("ProxyDeleteChat"))
    #expect(delete.command.deleteChat.sessionID == "sess_1")
    #expect(delete.command.deleteChat.agentSessionID == "chat_del")

    let restore = try mac.statement(of: try mac.request("ProxyRestoreChat"))
    #expect(restore.command.restoreChat.sessionID == "sess_1")
    #expect(restore.command.restoreChat.agentSessionID == "chat_res")

    let recordRequest = try mac.request("ProxyRecordChat")
    let record = try mac.statement(of: recordRequest)
    let sent = try mac.sent(Bossanova_V1_ProxyRecordChatRequest.self, recordRequest)
    #expect(record.command == ViewerCommand.recordChat(sent))
    #expect(record.command.recordChat.title == "Nightly")
    #expect(record.command.recordChat.resume)
    for statement in [stop, delete, restore, record] {
      #expect(statement.daemonID == "dmn_test")
      #expect(statement.viewerDeviceID == mac.keys.deviceID)
    }
  }
}
