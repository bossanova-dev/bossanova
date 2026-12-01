import Foundation
import Testing

@testable import BossDaemon

@MainActor
@Suite struct DaemonSupervisorTests {
  func tempDir() throws -> URL {
    let d = FileManager.default.temporaryDirectory.appendingPathComponent("sup-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
    return d
  }

  @Test func installsBundledPluginsAndChecksumsOnlyWhenTheyDiffer() throws {
    let root = try tempDir()
    defer { try? FileManager.default.removeItem(at: root) }
    let helpers = root.appendingPathComponent("Contents/Helpers")
    try FileManager.default.createDirectory(at: helpers.appendingPathComponent("plugins"), withIntermediateDirectories: true)
    try FileManager.default.createDirectory(at: root.appendingPathComponent("Contents/Resources"), withIntermediateDirectories: true)
    try Data("v2".utf8).write(to: helpers.appendingPathComponent("plugins/bossd-plugin-claude"))
    try Data("sums".utf8).write(to: root.appendingPathComponent("Contents/Resources/plugins.sum"))
    let dest = root.appendingPathComponent("installed")
    try FileManager.default.createDirectory(at: dest, withIntermediateDirectories: true)
    try Data("v1".utf8).write(to: dest.appendingPathComponent("bossd-plugin-claude"))

    let sup = DaemonSupervisor(endpoint: DaemonEndpoint(socketPath: root.appendingPathComponent("none.sock").path))
    try sup.installPlugins(from: helpers, to: dest)

    #expect(try String(contentsOf: dest.appendingPathComponent("bossd-plugin-claude"), encoding: .utf8) == "v2")
    #expect(try String(contentsOf: dest.appendingPathComponent("plugins.sum"), encoding: .utf8) == "sums")
  }

  @Test func installsOnlyWhenNoLaunchAgentIsRegistered() throws {
    let root = try tempDir()
    defer { try? FileManager.default.removeItem(at: root) }
    let sup = DaemonSupervisor(endpoint: DaemonEndpoint(socketPath: root.appendingPathComponent("none.sock").path))
    sup.launchAgent = root.appendingPathComponent("com.bossanova.bossd.plist")
    #expect(sup.startCommands() == [["daemon", "install"], ["daemon", "start"]])

    // A stopped daemon keeps its LaunchAgent; install would refuse it, so only start runs.
    try Data("plist".utf8).write(to: sup.launchAgent)
    #expect(sup.startCommands() == [["daemon", "start"]])
  }

  @Test func withoutBundledHelpersItReportsHowToStartTheDaemon() async throws {
    let root = try tempDir()
    defer { try? FileManager.default.removeItem(at: root) }
    let sup = DaemonSupervisor(endpoint: DaemonEndpoint(socketPath: root.appendingPathComponent("none.sock").path))
    #expect(!sup.managesDaemon)
    await sup.tick()
    guard case .stopped(let why) = sup.state else {
      Issue.record("state is \(sup.state)")
      return
    }
    #expect(why.contains("boss daemon start"))
  }
}
