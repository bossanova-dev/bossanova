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

  @Test("the app brings its own tmux, and replaces it when a new version carries another @onboarding-auth.AC550901")
  func installsBundledTmux() throws {
    let root = try tempDir()
    defer { try? FileManager.default.removeItem(at: root) }
    let helpers = root.appendingPathComponent("Contents/Helpers")
    let bin = root.appendingPathComponent("installed/bin")
    try FileManager.default.createDirectory(at: helpers, withIntermediateDirectories: true)
    let sup = DaemonSupervisor(endpoint: DaemonEndpoint(socketPath: root.appendingPathComponent("none.sock").path))
    // A development build carries none.
    try sup.installTmux(from: helpers, to: bin)
    #expect(!FileManager.default.fileExists(atPath: bin.path))

    for version in ["one", "two"] {
      try Data(version.utf8).write(to: helpers.appendingPathComponent("tmux"))
      try sup.installTmux(from: helpers, to: bin)
      #expect(try String(contentsOf: bin.appendingPathComponent("tmux"), encoding: .utf8) == version)
    }
  }

  @Test("the app's git is put together where macOS looks for one, and replaced by a newer one @onboarding-auth.AC551801")
  func installsBundledGit() throws {
    let root = try tempDir()
    defer { try? FileManager.default.removeItem(at: root) }
    let helpers = root.appendingPathComponent("Contents/Helpers")
    let files = root.appendingPathComponent("Contents/Resources/developer/usr")
    let developer = root.appendingPathComponent("installed/developer")
    let sup = DaemonSupervisor(endpoint: DaemonEndpoint(socketPath: root.appendingPathComponent("none.sock").path))
    for folder in [helpers, files.appendingPathComponent("bin"), files.appendingPathComponent("libexec/git-core")] {
      try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    }
    try sup.installGit(from: helpers, to: developer)
    #expect(!FileManager.default.fileExists(atPath: developer.path), "a development build carries none")

    try Data("xcrun".utf8).write(to: files.appendingPathComponent("bin/xcrun"))
    for version in ["one", "two"] {
      for program in ["git", "git-remote-http", "git-sh-i18n--envsubst"] { try Data(version.utf8).write(to: helpers.appendingPathComponent(program)) }
      try sup.installGit(from: helpers, to: developer)
      for file in ["bin/git", "libexec/git-core/git", "libexec/git-core/git-remote-https", "libexec/git-core/git-sh-i18n--envsubst"] {
        #expect(try String(contentsOf: developer.appendingPathComponent("usr/\(file)"), encoding: .utf8) == version)
      }
      #expect(try String(contentsOf: developer.appendingPathComponent("usr/bin/xcrun"), encoding: .utf8) == "xcrun")
    }
  }

  @Test("a folder trusted in Claude Code covers those inside it @onboarding-auth.AC551805")
  func claudeTrustCoversFoldersInside() throws {
    let home = try tempDir()
    defer { try? FileManager.default.removeItem(at: home) }
    #expect(!ClaudeTrust.covers("/Users/me/Code/web", home: home), "Claude has never run here")
    let own = #"{"projects":{"/Users/me/Code":{"hasTrustDialogAccepted":true},"/Users/me/other":{"hasTrustDialogAccepted":false}}}"#
    try Data(own.utf8).write(to: home.appendingPathComponent(".claude.json"))
    #expect(ClaudeTrust.covers("/Users/me/Code/web", home: home))
    #expect(!ClaudeTrust.covers("/Users/me/other", home: home), "it worked there without being trusted")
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

  /// An app bundle whose bundled `boss` records each call in `calls` beside it.
  func bundleWithBoss(in root: URL) throws -> (Bundle, URL) {
    let helpers = root.appendingPathComponent("App.app/Contents/Helpers")
    try FileManager.default.createDirectory(at: helpers, withIntermediateDirectories: true)
    let calls = root.appendingPathComponent("calls")
    let boss = helpers.appendingPathComponent("boss")
    try Data("#!/bin/sh\necho \"$@\" >> '\(calls.path)'\n".utf8).write(to: boss)
    try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: boss.path)
    return (try #require(Bundle(url: root.appendingPathComponent("App.app"))), calls)
  }

  @Test func theOptOutKeepsTheAppFromStartingTheDaemon() async throws {
    let root = try tempDir()
    defer { try? FileManager.default.removeItem(at: root) }
    let (bundle, calls) = try bundleWithBoss(in: root)
    let endpoint = DaemonEndpoint(socketPath: root.appendingPathComponent("none.sock").path)
    #expect(DaemonSupervisor(endpoint: endpoint, bundle: bundle, environment: [:]).managesDaemon)

    let sup = DaemonSupervisor(endpoint: endpoint, bundle: bundle, environment: ["BOSS_NO_AUTO_DAEMON_INSTALL": "1"])
    await sup.tick()

    #expect(!FileManager.default.fileExists(atPath: calls.path), "the bundled boss never ran")
    guard case .stopped(let why) = sup.state else {
      Issue.record("state is \(sup.state)")
      return
    }
    #expect(why.contains("isn’t running on this Mac"))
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
    #expect(why.contains("isn’t running on this Mac"))
  }
}
