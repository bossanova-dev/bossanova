import BossProto
import BossUpdate
import Foundation

/// Brings this Mac's bossd up to the version the app carries. Open chats run in tmux and carry on
/// through its restart; a run with no terminal of its own would be cut off, so those finish first.
extension DaemonSupervisor {
  /// Updates bossd when it is older than the app's, now and again until it is not.
  public func keepCurrent() {
    guard managesDaemon, updating == nil else { return }
    updating = Task { [weak self] in
      while !Task.isCancelled {
        let wait = await self?.updateDaemon() ?? .seconds(3600)
        try? await Task.sleep(for: wait)
      }
    }
  }

  /// Tries again at once, because the person asked.
  public func updateNow() {
    updating?.cancel()
    updating = nil
    keepCurrent()
  }

  /// One attempt; returns how long to leave it before the next.
  func updateDaemon() async -> Duration {
    guard let helpers, let bundled = await version(of: helpers.appendingPathComponent("bossd"), "--version") else { return .seconds(86_400) }
    guard let installed = await version(of: stagedDaemon, "--version"), installed < bundled else {
      // Nothing installed yet, a development build, or already current.
      if agents != .updating { agents = .current }
      return .seconds(3600)
    }
    guard let runs = await runsWithoutTerminal() else { return .seconds(60) }
    guard runs == 0 else {
      agents = .waiting(runs)
      return .seconds(60)
    }
    agents = .updating
    do {
      try await install(bundled, from: helpers)
      let now = await version(of: stagedDaemon, "--version")
      agents = now.map { $0 >= bundled } == true ? .current : .failed
    } catch {
      agents = .failed
    }
    return .seconds(agents == .failed ? 6 * 3600 : 3600)
  }

  /// Where `boss daemon install` keeps the bossd it runs.
  var stagedDaemon: URL { appData.appendingPathComponent("bin/bossd") }

  /// A boss installed by Homebrew or the install script updates itself and restarts bossd, so the
  /// terminal and the app stay on one version. Without one, the app's own copy goes in. A boss built
  /// from source updates nothing: the bossd that it put in is its owner's, and one from an app is the app's.
  private func install(_ bundled: AppVersion, from helpers: URL) async throws {
    let boss = otherBoss()
    var theirs: AppVersion?
    if let boss { theirs = await version(of: boss, "version") }
    if let boss, let theirs {
      _ = try await output(of: boss, theirs < bundled ? ["upgrade", "--yes"] : ["daemon", "restart"])
    } else if boss == nil || isStagedByApp {
      try installPlugins(from: helpers, to: appData.appendingPathComponent("plugins", isDirectory: true))
      try installTmux(from: helpers, to: appData.appendingPathComponent("bin", isDirectory: true))
      try installGit(from: helpers, to: appData.appendingPathComponent("developer", isDirectory: true))
      _ = try await output(of: helpers.appendingPathComponent("boss"), ["daemon", "restart"])
    }
  }

  /// Whether the bossd in place came out of an app, by the note `boss daemon install` leaves beside it.
  var isStagedByApp: Bool {
    struct Stamp: Decodable { let source_path: String }
    guard let data = try? Data(contentsOf: stagedDaemon.appendingPathExtension("stamp")), let stamp = try? JSONDecoder().decode(Stamp.self, from: data) else { return false }
    return stamp.source_path.hasSuffix(".app/Contents/Helpers/bossd")
  }

  func otherBoss() -> URL? { otherInstalls.first { FileManager.default.isExecutableFile(atPath: $0.path) } }

  func version(of program: URL, _ argument: String) async -> AppVersion? {
    guard FileManager.default.isExecutableFile(atPath: program.path) else { return nil }
    return (try? await output(of: program, [argument])).flatMap(AppVersion.init(programOutput:))
  }

  /// The runs under way that a restart would cut off: a session at work on its plan with no
  /// terminal behind any of its chats. One untouched for hours has stopped without saying so. Nil
  /// when bossd could not say.
  func runsWithoutTerminal(now: Date = Date()) async -> Int? {
    let client = daemon ?? endpoint.client()
    var request = Bossanova_V1_ListSessionsRequest()
    request.states = [.implementingPlan]
    guard let sessions = await client.listSessions(request: request, headers: [:]).message?.sessions else { return nil }
    var count = 0
    for s in sessions where !s.agentSessionID.isEmpty && !s.hasArchivedAt && now.timeIntervalSince(s.updatedAt.date) < 6 * 3600 {
      var chats = Bossanova_V1_ListChatsRequest()
      chats.sessionID = s.id
      guard let found = await client.listChats(request: chats, headers: [:]).message?.chats else { return nil }
      if !found.contains(where: { !$0.tmuxSessionName.isEmpty }) { count += 1 }
    }
    return count
  }

  /// Runs `tool` and returns what it printed. It writes to a file, as Homebrew prints more than a
  /// pipe nobody reads yet can hold.
  func output(of tool: URL, _ args: [String]) async throws -> String {
    let log = FileManager.default.temporaryDirectory.appendingPathComponent("boss-\(UUID().uuidString).log")
    FileManager.default.createFile(atPath: log.path, contents: nil, attributes: [.posixPermissions: 0o600])
    defer { try? FileManager.default.removeItem(at: log) }
    let handle = try FileHandle(forWritingTo: log)
    defer { try? handle.close() }
    var environment = ProcessInfo.processInfo.environment
    // An app opened from Finder has no Homebrew on its path.
    environment["PATH"] = "/opt/homebrew/bin:/usr/local/bin:" + (environment["PATH"] ?? "/usr/bin:/bin:/usr/sbin:/sbin")
    let p = Process()
    p.executableURL = tool
    p.arguments = args
    p.environment = environment
    p.standardOutput = handle
    p.standardError = handle
    p.standardInput = FileHandle.nullDevice
    let status = try await withCheckedThrowingContinuation { (c: CheckedContinuation<Int32, Error>) in
      p.terminationHandler = { c.resume(returning: $0.terminationStatus) }
      do { try p.run() } catch { c.resume(throwing: error) }
    }
    let text = (try? String(contentsOf: log, encoding: .utf8)) ?? ""
    guard status == 0 else { throw SupervisorError(command: ([tool.lastPathComponent] + args).joined(separator: " "), output: text) }
    return text
  }
}
