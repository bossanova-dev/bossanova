import Foundation

/// The programs on this Mac that an agent needs, found where bossd's own PATH looks
/// (services/boss/internal/daemonlife/launchd.go), so what the app calls ready is ready for bossd.
struct MacTools: Sendable {
  var home = FileManager.default.homeDirectoryForCurrentUser.path

  var folders: [String] {
    ["\(home)/.nodenv/shims", "\(home)/.local/bin", "/usr/local/bin", "/usr/bin", "/bin", "/opt/homebrew/bin", appFolder]
  }
  /// Where the app puts programs of its own, last on bossd's PATH.
  var appFolder: String { "\(home)/Library/Application Support/bossanova/bin" }

  func find(_ name: String) -> String? {
    folders.map { "\($0)/\(name)" }.first { FileManager.default.isExecutableFile(atPath: $0) }
  }

  /// A new Mac has only a stand-in for git, which opens Apple's installer when run, so this never
  /// runs it.
  var hasGit: Bool {
    let tools = ["/Library/Developer/CommandLineTools/usr/bin/git", "/opt/homebrew/bin/git", "/usr/local/bin/git"]
    if tools.contains(where: FileManager.default.isExecutableFile) { return true }
    let xcode = (try? FileManager.default.destinationOfSymbolicLink(atPath: "/var/db/xcode_select_link")) ?? "/Applications/Xcode.app/Contents/Developer"
    return FileManager.default.isExecutableFile(atPath: "\(xcode)/usr/bin/git")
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
