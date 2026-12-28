import BossProto
import BossUpdate
import Connect
import Foundation
import Observation

/// Keeps this Mac's bossd running when the app carries its own copy.
///
/// The app bundles boss, bossd and the agent runner plugins in `Contents/Helpers`. When no daemon
/// answers on the socket, the supervisor installs the bundled bossd the way the CLI does
/// (`boss daemon install`, which stages it into the app data directory under the
/// `com.bossanova.bossd` LaunchAgent) and starts it, so a Mac with no Homebrew install runs
/// Bossanova from the app alone. A daemon that is already running, from Homebrew or the CLI, is
/// left alone: taking it over is a separate, explicit step (BOS-2834). `BOSS_NO_AUTO_DAEMON_INSTALL`
/// set to anything stops it starting one, as it stops the CLI's first launch registering one.
@MainActor
@Observable
public final class DaemonSupervisor {
  public enum State: Equatable, Sendable {
    case unknown
    case running
    case starting
    case stopped(String)
  }

  /// Set to any value, stops this app starting bossd, as it stops `boss` registering it.
  public static let optOutEnv = "BOSS_NO_AUTO_DAEMON_INSTALL"

  public private(set) var state: State = .unknown
  /// The bundled helpers, or nil in a development build without them.
  public let helpers: URL?
  @ObservationIgnored let endpoint: DaemonEndpoint
  @ObservationIgnored let isOptedOut: Bool
  @ObservationIgnored var watch: Task<Void, Never>?
  @ObservationIgnored var lastStart: Date?
  /// How far this Mac's bossd has got with an update of the app; `DaemonUpdate.swift` keeps it.
  public internal(set) var agents = AgentsUpdate.current { didSet { agentsChanged(agents) } }
  @ObservationIgnored public var agentsChanged: @MainActor (AgentsUpdate) -> Void = { _ in }
  @ObservationIgnored var updating: Task<Void, Never>?
  /// Asked about runs under way in place of the socket's bossd; tests set it.
  @ObservationIgnored var daemon: Bossanova_V1_DaemonServiceClient?
  @ObservationIgnored var appData = DaemonEndpoint.defaultAppDataDir
  /// Where another install of boss would be: Homebrew's, or the install script's.
  @ObservationIgnored var otherInstalls = [
    "/opt/homebrew/bin/boss", "/usr/local/bin/boss",
    FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".local/bin/boss").path,
  ].map { URL(fileURLWithPath: $0) }

  public init(
    endpoint: DaemonEndpoint = .resolve(), bundle: Bundle = .main,
    environment: [String: String] = ProcessInfo.processInfo.environment
  ) {
    self.endpoint = endpoint
    isOptedOut = !(environment[Self.optOutEnv] ?? "").isEmpty
    let dir = bundle.bundleURL.appendingPathComponent("Contents/Helpers", isDirectory: true)
    helpers = FileManager.default.isExecutableFile(atPath: dir.appendingPathComponent("boss").path) ? dir : nil
  }

  /// Whether this app starts bossd itself: it carries one, and the operator has not opted out.
  public var managesDaemon: Bool { helpers != nil && !isOptedOut }

  /// Checks the daemon every few seconds and starts the bundled one when none answers.
  public func start() {
    guard watch == nil else { return }
    watch = Task { [weak self] in
      while !Task.isCancelled {
        await self?.tick()
        try? await Task.sleep(for: .seconds(5))
      }
    }
  }

  /// Tries again at once, for a person who asks, rather than at the next check.
  public func startAgain() {
    lastStart = nil
    state = .starting
    Task { await tick() }
  }

  func tick() async {
    // A restart takes the socket away for a moment, which is no reason to start a second one.
    guard agents != .updating else { return }
    if await reachable() {
      state = .running
      return
    }
    guard managesDaemon else {
      state = .stopped("The part of Bossanova that runs your sessions isn’t running on this Mac.")
      return
    }
    // A daemon that just started binds its socket late; give it a moment before retrying.
    if let last = lastStart, Date().timeIntervalSince(last) < 20 { return }
    lastStart = Date()
    state = .starting
    do {
      try await installAndStart()
      for _ in 0..<40 {
        if await reachable() {
          state = .running
          return
        }
        try await Task.sleep(for: .milliseconds(500))
      }
      state = .stopped("The part of Bossanova that runs your sessions did not start in time.")
    } catch {
      state = .stopped(error.localizedDescription)
    }
  }

  /// Whether a daemon answers on the socket. Any answer counts, even an error such as a rotated
  /// token: only a socket nobody serves means there is no daemon to leave alone.
  func reachable() async -> Bool {
    // A running bossd always writes its token beside the socket.
    guard endpoint.socketExists, endpoint.readToken() != nil else { return false }
    let res = await endpoint.client().listSessions(request: .init(), headers: [:])
    return res.code != .unavailable && res.code != .canceled
  }

  /// The LaunchAgent `boss daemon install` writes. `boss daemon stop` leaves it in place.
  @ObservationIgnored var launchAgent = FileManager.default.homeDirectoryForCurrentUser
    .appendingPathComponent("Library/LaunchAgents/com.bossanova.bossd.plist")

  /// The `boss` commands that bring the daemon up: install it first only when no LaunchAgent is
  /// registered, since install refuses an existing one, then start it.
  func startCommands() -> [[String]] {
    let install = FileManager.default.fileExists(atPath: launchAgent.path) ? [] : [["daemon", "install"]]
    return install + [["daemon", "start"]]
  }

  /// Installs the bundled plugins where bossd looks for them, then the bundled bossd.
  func installAndStart() async throws {
    guard let helpers else { return }
    try installPlugins(from: helpers)
    try installTmux(from: helpers)
    try installGit(from: helpers)
    for args in startCommands() { try await run(helpers.appendingPathComponent("boss"), args) }
  }

  /// Copies the bundled agent runner plugins and their checksums into the per-user plugin
  /// directory, the place `boss upgrade` installs them, when they differ.
  func installPlugins(
    from helpers: URL,
    to dest: URL = DaemonEndpoint.defaultAppDataDir.appendingPathComponent("plugins", isDirectory: true)
  ) throws {
    let source = helpers.appendingPathComponent("plugins", isDirectory: true)
    let fm = FileManager.default
    guard let names = try? fm.contentsOfDirectory(atPath: source.path) else { return }
    try fm.createDirectory(at: dest, withIntermediateDirectories: true)
    var files = names.map { source.appendingPathComponent($0) }
    // Checksums are bundled as a resource, since only code may sit in Contents/Helpers.
    let sums = helpers.deletingLastPathComponent().appendingPathComponent("Resources/plugins.sum")
    if fm.fileExists(atPath: sums.path) { files.append(sums) }
    for from in files {
      let to = dest.appendingPathComponent(from.lastPathComponent)
      if fm.contentsEqual(atPath: from.path, andPath: to.path) { continue }
      try? fm.removeItem(at: to)
      try fm.copyItem(at: from, to: to)
    }
  }

  /// Copies the bundled tmux, which chats run in, to the last directory on bossd's PATH, so a Mac
  /// with a tmux of its own keeps using that one.
  func installTmux(from helpers: URL, to dest: URL = DaemonEndpoint.defaultAppDataDir.appendingPathComponent("bin", isDirectory: true)) throws {
    let from = helpers.appendingPathComponent("tmux")
    let to = dest.appendingPathComponent("tmux")
    let fm = FileManager.default
    guard fm.fileExists(atPath: from.path), !fm.contentsEqual(atPath: from.path, andPath: to.path) else { return }
    try fm.createDirectory(at: dest, withIntermediateDirectories: true)
    // Removed first: a running tmux keeps the file it started from.
    try? fm.removeItem(at: to)
    try fm.copyItem(at: from, to: to)
  }

  /// The `boss` CLI this Mac runs: the app's own copy, else a Homebrew, Go or user install.
  public var boss: URL? {
    if let helpers { return helpers.appendingPathComponent("boss") }
    let home = FileManager.default.homeDirectoryForCurrentUser.path
    return ["/opt/homebrew/bin/boss", "/usr/local/bin/boss", "\(home)/.local/bin/boss", "\(home)/go/bin/boss"]
      .map { URL(fileURLWithPath: $0) }
      .first { FileManager.default.isExecutableFile(atPath: $0.path) }
  }

  /// Runs a `boss` command and returns its output, throwing that when it fails.
  @discardableResult
  public func runBoss(_ args: [String]) async throws -> String {
    guard let boss else { throw SupervisorError(command: "boss", output: "No boss CLI is installed on this Mac.") }
    return try await run(boss, args)
  }

  @discardableResult
  func run(_ tool: URL, _ args: [String]) async throws -> String {
    try await withCheckedThrowingContinuation { (c: CheckedContinuation<String, Error>) in
      let p = Process()
      p.executableURL = tool
      p.arguments = args
      let pipe = Pipe()
      p.standardOutput = pipe
      p.standardError = pipe
      p.terminationHandler = { proc in
        let out = String(decoding: pipe.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
        if proc.terminationStatus == 0 {
          c.resume(returning: out)
        } else {
          c.resume(throwing: SupervisorError(command: ([tool.lastPathComponent] + args).joined(separator: " "), output: out))
        }
      }
      do { try p.run() } catch { c.resume(throwing: error) }
    }
  }
}

struct SupervisorError: Error, LocalizedError {
  var command: String
  var output: String
  var errorDescription: String? {
    "\(command) failed: \(output.trimmingCharacters(in: .whitespacesAndNewlines).suffix(300))"
  }
}
