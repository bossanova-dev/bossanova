import BossProto
import Connect
import Foundation
import Testing

@testable import BossDaemon

/// Talks to the bossd on this machine. Skipped when no daemon socket exists, such as in CI.
@Suite(.enabled(if: DaemonEndpoint.resolve().socketExists && DaemonEndpoint.resolve().readToken() != nil))
struct LiveDaemonTests {
  @Test func listsSessionsOverTheSocket() async throws {
    let client = DaemonEndpoint.resolve().client()
    let res = await client.listSessions(request: Bossanova_V1_ListSessionsRequest(), headers: [:])
    #expect(res.error == nil, "\(String(describing: res.error))")
    #expect(res.message != nil)
  }

  @Test func rejectsABadToken() async throws {
    // A copy of the endpoint whose token file is elsewhere fails with unauthenticated.
    let tmp = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    try FileManager.default.createDirectory(at: tmp, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: tmp) }
    let link = tmp.appendingPathComponent("bossd.sock")
    try FileManager.default.createSymbolicLink(atPath: link.path, withDestinationPath: DaemonEndpoint.resolve().socketPath)
    try String(repeating: "0", count: 64).write(to: tmp.appendingPathComponent("bossd.token"), atomically: true, encoding: .utf8)
    let res = await DaemonEndpoint(socketPath: link.path).client().listSessions(request: .init(), headers: [:])
    #expect(res.code == .unauthenticated)
    // A daemon that refuses the token is still running, so the supervisor must leave it alone.
    #expect(await DaemonSupervisor(endpoint: DaemonEndpoint(socketPath: link.path)).reachable())
  }
}

extension LiveDaemonTests {
  /// A server stream round-trips: bossd parses the enveloped request and the client reads the
  /// end-of-stream frame. A settled session has no setup in flight, so bossd ends the stream with
  /// NotFound, which proves the error inside the end-stream envelope is decoded too.
  @Test func streamsSessionSetupEndOfStream() async throws {
    let client = DaemonEndpoint.resolve().client()
    let list = await client.listSessions(request: .init(), headers: [:])
    let id = try #require(list.message?.sessions.first?.id)
    let stream = client.watchSessionSetup(headers: [:])
    var req = Bossanova_V1_WatchSessionSetupRequest()
    req.sessionID = id
    try stream.send(req)
    var sawHeaders = false
    var end: (Code, ConnectError?)?
    for await result in stream.results() {
      switch result {
      case .headers: sawHeaders = true
      case .message: break
      case .complete(let code, let error, _): end = (code, error as? ConnectError)
      }
    }
    #expect(sawHeaders)
    #expect(end?.0 == .notFound)
    #expect(end?.1?.message == "no in-flight session setup")
  }
}

import BossClient
import Dependencies
import Sharing

extension LiveDaemonTests {
  /// The same `.chats` key the views read, served by the local daemon through swift-dependencies.
  @MainActor
  @Test func chatsKeyStreamsFromTheLocalDaemon() async throws {
    let backend = LocalDaemonBackend()
    let sessions = try await backend.sessions().sessions
    let session = try #require(sessions.first { ($0.chatCount ?? 0) > 0 } ?? sessions.first)
    try await withDependencies { $0.backend = BackendRouter(backend) } operation: {
      @SharedReader(.chats(session.id)) var list
      let clock = ContinuousClock()
      let end = clock.now.advanced(by: .seconds(6))
      while clock.now < end && list.chats.isEmpty && $list.loadError == nil {
        try await Task.sleep(for: .milliseconds(50))
      }
      #expect($list.loadError == nil)
      if (session.chatCount ?? 0) > 0 { #expect(!list.chats.isEmpty) }
    }
  }

  @Test func repositoriesMapFromTheDaemon() async throws {
    let repos = try await LocalDaemonBackend().repositories()
    #expect(repos.allSatisfy { !$0.machineRepoIDs.isEmpty })
  }
}

extension LiveDaemonTests {
  @Test func setupFindingsComeFromTheDaemon() async throws {
    let findings = try await LocalDaemonBackend().setupFindings()
    #expect(!findings.isEmpty)
    #expect(findings.allSatisfy { !$0.title.isEmpty })
  }

  @Test func aFolderThatIsNotARepositoryIsRefused() async throws {
    let check = try await LocalDaemonBackend().checkRepository(path: FileManager.default.temporaryDirectory.path)
    #expect(!check.isValid)
  }
}

extension LiveDaemonTests {
  /// Every live session with a PR answers with a link or no page, never an error.
  @Test func reviewPageLinksResolveWithoutErrors() async throws {
    let backend = LocalDaemonBackend()
    for s in try await backend.sessions().sessions.filter({ $0.prNumber != nil }).prefix(5) {
      let url = try await backend.proofViewURL(s)
      if let url { #expect(url.scheme == "https" || url.scheme == "http" || url.isFileURL) }
    }
  }
}

extension LiveDaemonTests {
  @Test func scheduledJobsComeFromTheDaemon() async throws {
    let jobs = try await LocalDaemonBackend().scheduledJobs()
    #expect(jobs.allSatisfy { !$0.id.isEmpty && !$0.schedule.isEmpty })
  }
}

extension LiveDaemonTests {
  /// Reads only: a live daemon's repositories are never written by tests.
  @Test func repositorySettingsReadFromTheDaemon() async throws {
    let backend = LocalDaemonBackend()
    guard let repo = try await backend.repositories().first else { return }
    let s = try await backend.repoSettings(repo, machineID: LocalDaemonBackend.machineID)
    #expect(!s.displayName.isEmpty)
    #expect(s.updatedAt != nil)
  }
}

extension LiveDaemonTests {
  /// Reads only.
  @Test func machineSettingsReadFromTheDaemon() async throws {
    let s = try await LocalDaemonBackend().machineSettings(machineID: LocalDaemonBackend.machineID)
    #expect(!s.worktreeBaseDir.isEmpty)
    #expect(s.name == nil, "the socket does not expose the daemon's name")
  }
}

extension LiveDaemonTests {
  /// Reads only, without refreshing usage.
  @Test func agentAccountsReadFromTheDaemon() async throws {
    let accounts = try await LocalDaemonBackend().agentAccounts(machineID: LocalDaemonBackend.machineID)
    #expect(accounts.allSatisfy { !$0.provider.isEmpty })
    #expect(accounts.allSatisfy { ($0.usage?.util5h ?? 0) >= 0 })
  }
}
