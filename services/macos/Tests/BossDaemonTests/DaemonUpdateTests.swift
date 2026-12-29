import BossProto
import BossUpdate
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossDaemon

@MainActor
@Suite struct DaemonUpdateTests {
  /// An app carrying `bundled`, over an installed bossd `staged`. Each `boss` writes down its calls
  /// and, asked to restart or upgrade, puts the app's bossd in place.
  final class Mac {
    let root = FileManager.default.temporaryDirectory.appendingPathComponent("daemon-update-\(UUID().uuidString)")
    let supervisor: DaemonSupervisor
    var calls: String { (try? String(contentsOf: root.appendingPathComponent("calls"), encoding: .utf8)) ?? "" }

    @MainActor
    init(bundled: String, staged: String, homebrew: String? = nil, sessions: Bossanova_V1_ListSessionsResponse = .init(), chats: Bossanova_V1_ListChatsResponse = .init()) throws {
      let helpers = root.appendingPathComponent("App.app/Contents/Helpers")
      let data = root.appendingPathComponent("data")
      let bossd = data.appendingPathComponent("bin/bossd")
      let brew = root.appendingPathComponent("brew/boss")
      try Self.script("echo 'bossd \(bundled) (abc)'", at: helpers.appendingPathComponent("bossd"))
      try Self.script("echo 'bossd \(staged) (abc)'", at: bossd)
      let act = """
        [ "$1" = version ] && { echo "boss NAME (abc)"; exit 0; }
        echo "WHO $*" >> '\(root.path)/calls'
        cp '\(helpers.path)/bossd' '\(bossd.path)'
        """
      try Self.script(act.replacing("WHO", with: "app"), at: helpers.appendingPathComponent("boss"))
      if let homebrew { try Self.script(act.replacing("WHO", with: "brew").replacing("NAME", with: homebrew), at: brew) }
      supervisor = DaemonSupervisor(
        endpoint: DaemonEndpoint(socketPath: root.appendingPathComponent("none.sock").path),
        bundle: try #require(Bundle(url: root.appendingPathComponent("App.app"))), environment: [:])
      supervisor.appData = data
      supervisor.otherInstalls = [brew]
      supervisor.daemon = Bossanova_V1_DaemonServiceClient(
        client: ProtocolClient(
          httpClient: ScriptedDaemon(["ListSessions": try sessions.serializedData(), "ListChats": try chats.serializedData()]),
          config: ProtocolClientConfig(host: "http://localhost", networkProtocol: .connect, codec: ProtoCodec())))
    }

    static func script(_ body: String, at url: URL) throws {
      try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
      try Data("#!/bin/sh\n\(body)\n".utf8).write(to: url)
      try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
    }

    deinit { try? FileManager.default.removeItem(at: root) }
  }

  static func run(hasTerminal: Bool) -> (Bossanova_V1_ListSessionsResponse, Bossanova_V1_ListChatsResponse) {
    var s = Bossanova_V1_Session()
    (s.id, s.agentSessionID, s.updatedAt) = ("s1", "a1", Google_Protobuf_Timestamp(date: Date()))
    var chat = Bossanova_V1_AgentChat()
    chat.tmuxSessionName = hasTerminal ? "boss-1" : ""
    return (.with { $0.sessions = [s] }, .with { $0.chats = [chat] })
  }

  @Test func anOlderBossdIsRestartedOnTheAppsOwn() async throws {
    let (sessions, chats) = Self.run(hasTerminal: true)
    let mac = try Mac(bundled: "v1.237.0", staged: "v1.236.0", sessions: sessions, chats: chats)
    _ = await mac.supervisor.updateDaemon()
    #expect(mac.calls == "app daemon restart\n")
    #expect(mac.supervisor.agents == .current)
  }

  @Test(arguments: [("v1.236.0", "v1.236.0"), ("v1.236.0", "v1.237.0"), ("v1.237.0", "dev"), ("dev", "v1.236.0")])
  func aCurrentNewerOrDevelopmentBossdIsLeftAlone(bundled: String, staged: String) async throws {
    let mac = try Mac(bundled: bundled, staged: staged)
    _ = await mac.supervisor.updateDaemon()
    #expect(mac.calls.isEmpty)
    #expect(mac.supervisor.agents == .current)
  }

  @Test("A run with no terminal finishes before bossd updates @upgrade.AC541706")
  func aRunWithNoTerminalFinishesFirst() async throws {
    let (sessions, chats) = Self.run(hasTerminal: false)
    let mac = try Mac(bundled: "v1.237.0", staged: "v1.236.0", sessions: sessions, chats: chats)
    _ = await mac.supervisor.updateDaemon()
    #expect(mac.calls.isEmpty)
    #expect(mac.supervisor.agents == .waiting(1))
  }

  @Test func homebrewsBossUpdatesItself() async throws {
    let old = try Mac(bundled: "v1.237.0", staged: "v1.236.0", homebrew: "v1.236.0")
    _ = await old.supervisor.updateDaemon()
    #expect(old.calls == "brew upgrade --yes\n")

    let new = try Mac(bundled: "v1.237.0", staged: "v1.236.0", homebrew: "v1.237.0")
    _ = await new.supervisor.updateDaemon()
    #expect(new.calls == "brew daemon restart\n")
  }

  @Test("A boss built from source leaves the app its own bossd to update", arguments: [("/Users/me/Downloads/Bossanova.app/Contents/Helpers/bossd", "app daemon restart\n"), ("/Users/me/bossanova/bin/bossd", "")])
  func aSourceBuildLeavesTheAppItsOwnBossd(source: String, calls: String) async throws {
    let mac = try Mac(bundled: "v1.237.0", staged: "v1.236.0", homebrew: "v1.0.0-staging.19-21334-g95dd9fd349-dirty")
    try Data(#"{"source_path":"\#(source)"}"#.utf8).write(to: mac.supervisor.stagedDaemon.appendingPathExtension("stamp"))
    _ = await mac.supervisor.updateDaemon()
    #expect(mac.calls == calls)
  }
}
