import Foundation

/// The programs on this Mac that an agent needs, found where bossd's own PATH looks
/// (services/boss/internal/daemonlife/launchd.go), so what the app calls ready is ready for bossd.
struct MacTools: Sendable {
  var home = FileManager.default.homeDirectoryForCurrentUser.path

  /// Where the person's own shell finds Node, which is where npm puts Claude Code and Codex.
  var nodeFolder: String?

  var folders: [String] {
    (nodeFolder.map { [$0] } ?? []) + ["\(home)/.nodenv/shims", "\(home)/.local/bin", "/usr/local/bin", "/usr/bin", "/bin", "/opt/homebrew/bin", appFolder]
  }
  /// Where the app puts programs of its own, last on bossd's PATH.
  var appFolder: String { "\(home)/Library/Application Support/bossanova/bin" }

  func find(_ name: String) -> String? {
    folders.map { "\($0)/\(name)" }.first { FileManager.default.isExecutableFile(atPath: $0) }
  }

  /// Asks the person's shell for Node as bossd does (services/bossd/cmd/login_shell_path.go): nvm and
  /// the like add it only there.
  func askShellForNode(shell: String? = ProcessInfo.processInfo.environment["SHELL"], timeout: Duration = .seconds(5)) async -> String? {
    guard let shell, let name = shell.split(separator: "/").last,
      ["zsh", "bash", "fish", "sh"].contains(name)
    else { return nil }
    let ask = Task {
      let line = "command -v node"
      let flags = name == "zsh" || name == "fish" ? ["-l", "-i", "-c"] : ["-l", "-c"]
      return try await run(shell, flags + [name == "bash" ? "[ -r ~/.bashrc ] && . ~/.bashrc; \(line)" : line], in: home)
    }
    let limit = Task {
      try await Task.sleep(for: timeout)
      ask.cancel()
    }
    defer { limit.cancel() }
    // A greeting may come before it.
    let node = (try? await ask.value)?.split(whereSeparator: \.isNewline).last { $0.hasPrefix("/") && $0.hasSuffix("/node") }
    return node.map { String($0.dropLast("/node".count)) }
  }

  /// Where the app put its own git (BundledGit.swift), when this Mac has no other. macOS's `git` runs
  /// the one it is told of here; services/bossd/cmd/bundled_git.go does the same for agents.
  var developerFolder: String? {
    let files = FileManager.default
    let apples = ["/Library/Developer/CommandLineTools/usr/bin/git", "/var/db/xcode_select_link", "/Applications/Xcode.app"]
    let own = "\(home)/Library/Application Support/bossanova/developer"
    return !apples.contains(where: files.fileExists) && files.isExecutableFile(atPath: "\(own)/usr/bin/xcrun") ? own : nil
  }

  struct Failure: LocalizedError {
    let words: String
    var errorDescription: String? { words }
  }

  /// Runs a program to its end and returns what it printed, throwing its last line when it fails.
  @discardableResult
  func run(_ program: String, _ arguments: [String], in folder: String? = nil, extra: [String: String] = [:]) async throws -> String {
    let process = Process()
    process.executableURL = URL(fileURLWithPath: program)
    process.arguments = arguments
    if let folder { process.currentDirectoryURL = URL(fileURLWithPath: folder) }
    var environment = ProcessInfo.processInfo.environment
    environment["HOME"] = home
    environment["PATH"] = folders.joined(separator: ":")
    if let developerFolder { environment["DEVELOPER_DIR"] = developerFolder }
    process.environment = environment.merging(extra) { $1 }
    process.standardInput = FileHandle.nullDevice
    let pipe = Pipe()
    (process.standardOutput, process.standardError) = (pipe, pipe)
    return try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { (c: CheckedContinuation<String, Error>) in
        // Reading as it runs: a full pipe would stop it.
        DispatchQueue.global().async {
          do { try process.run() } catch { return c.resume(throwing: error) }
          let output = String(decoding: pipe.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
          process.waitUntilExit()
          guard process.terminationStatus != 0 else { return c.resume(returning: output) }
          c.resume(throwing: Failure(words: Self.lastLine(output)))
        }
      }
    } onCancel: {
      if process.isRunning { process.terminate() }
    }
  }

  static func lastLine(_ output: String) -> String {
    let plain = output.replacing(/\u{1B}\[[0-9;?]*[A-Za-z]/, with: "")
    return plain.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.last { !$0.isEmpty } ?? "It stopped without saying why."
  }

  /// Makes `folder` a project Bossanova can work in: its history starts with one empty commit, so
  /// what is already there is left as it is.
  func startHistory(in folder: String) async throws {
    let git = "/usr/bin/git"
    try await run(git, ["init", "--initial-branch=main"], in: folder)
    let me = ["-c", "user.name=\(NSFullUserName())", "-c", "user.email=\(NSUserName())@localhost"]
    let named = (try? await run(git, ["config", "user.email"], in: folder)) != nil
    try await run(git, (named ? [] : me) + ["commit", "--allow-empty", "--no-gpg-sign", "--no-verify", "-m", "Start"], in: folder)
  }
}
