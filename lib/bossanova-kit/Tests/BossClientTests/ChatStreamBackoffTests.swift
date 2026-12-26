import BossCore
import BossProto
import Connect
import Dependencies
import Foundation
import Sharing
import SwiftProtobuf
import Testing

@testable import BossClient

/// `ProxyStreamChats` as bosso answers it for a machine that is offline: an empty snapshot naming no
/// machine, `DaemonOffline`, then a clean close.
private func offlineStream() -> [Data] {
  var snapshot = Bossanova_V1_ProxyChatListEvent()
  snapshot.snapshot.sessionID = "s"
  var offline = Bossanova_V1_ProxyChatListEvent()
  offline.daemonOffline.reason = "daemon offline"
  return [snapshot, offline].map { try! $0.serializedData() }
}

/// A snapshot from a connected machine with one chat, then a change to it.
private func liveStream(withChange: Bool) -> [Data] {
  var chat = Bossanova_V1_AgentChatMetadata()
  chat.id = "1"
  chat.agentSessionID = "c1"
  var snapshot = Bossanova_V1_ProxyChatListEvent()
  snapshot.snapshot.sessionID = "s"
  snapshot.snapshot.daemonID = "d1"
  snapshot.snapshot.chats = [chat]
  var change = Bossanova_V1_ProxyChatListEvent()
  change.statusDelta.agentSessionID = "c1"
  change.statusDelta.status = .working
  return (withChange ? [snapshot, change] : [snapshot]).map { try! $0.serializedData() }
}

private func cloud(_ http: RecordingHTTPClient) -> CloudBackend {
  let claims = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "")
  let tokens = CloudTokens(
    accessToken: "h.\(claims).s", refreshToken: "r", email: "user@example.com", environment: .production)
  // Chats are content, which an un-enrolled Mac may not read; the loop under test is past that gate.
  return CloudBackend(
    environment: .production, auth: CloudAuth(store: MemoryTokenStore(tokens)), contentGate: .admitsAll,
    httpClient: http)
}

private func opens(_ http: RecordingHTTPClient) -> Int {
  http.paths.filter { $0.hasSuffix("/ProxyStreamChats") }.count
}

@Suite(.timeLimit(.minutes(1))) struct ChatStreamBackoffTests {
  private func eventually(_ condition: () -> Bool) async -> Bool {
    let clock = ContinuousClock()
    let end = clock.now.advanced(by: .seconds(30))
    while clock.now < end {
      if condition() { return true }
      try? await Task.sleep(for: .milliseconds(5))
    }
    return condition()
  }

  /// The waits before each of the next `count` reconnects, running the clock through them.
  private func waits(_ count: Int, _ clock: ManualClock, _ http: RecordingHTTPClient) async throws -> [Duration] {
    var waits: [Duration] = []
    for _ in 0..<count {
      try #require(await eventually { !clock.pending.isEmpty })
      let wait = clock.pending[0]
      waits.append(wait)
      let before = opens(http)
      clock.advance(by: wait)
      try #require(await eventually { opens(http) == before + 1 })
    }
    return waits
  }

  private func reading(
    _ http: RecordingHTTPClient, resume: ResumeSignal = ResumeSignal(),
    _ test: (ManualClock, SharedReader<ChatList>) async throws -> Void
  ) async throws {
    let clock = ManualClock()
    let router = BackendRouter(cloud(http), resume: resume)
    try await withDependencies {
      $0.backend = router
      $0.readClock = clock
    } operation: {
      @SharedReader(.chats("s")) var list
      try await test(clock, $list)
      _ = list
    }
  }

  @Test("An offline machine's chat stream is reopened more and more slowly @sessions.AC306208")
  func anOfflineStreamBacksOff() async throws {
    let http = RecordingHTTPClient(streamMessages: { _ in offlineStream() })
    try await reading(http) { clock, list in
      try #require(await eventually { list.wrappedValue.isDaemonOffline })
      let waited = try await waits(7, clock, http)
      #expect(
        waited == [250, 500, 1000, 2000, 4000, 8000, 8000].map { Duration.milliseconds($0) })
    }
  }

  @Test("An offline machine's stream says it is offline, never first that it has no chats @sessions.AC306208")
  func anOfflineStreamNeverSaysThereAreNone() async throws {
    let http = RecordingHTTPClient(streamMessages: { _ in offlineStream() })
    var said: [ChatList] = []
    for try await list in cloud(http).chats(sessionID: "s") { said.append(list) }
    #expect(said == [ChatList(isDaemonOffline: true)])
  }

  @Test("A stream that sent a change and closed cleanly is reopened quickly @sessions.AC306208")
  func aStreamThatSentAChangeReopensQuickly() async throws {
    let http = RecordingHTTPClient(streamMessages: { _ in liveStream(withChange: true) })
    try await reading(http) { clock, list in
      try #require(await eventually { list.wrappedValue.chats.first?.status == .working })
      let waited = try await waits(3, clock, http)
      #expect(waited == [250, 250, 250].map { Duration.milliseconds($0) })
    }
  }

  @Test("A snapshot alone does not count as a delivering stream, as on the web @sessions.AC306208")
  func aSnapshotAloneDoesNotResetTheBackoff() async throws {
    let http = RecordingHTTPClient(streamMessages: { _ in liveStream(withChange: false) })
    try await reading(http) { clock, list in
      try #require(await eventually { list.wrappedValue.chats.count == 1 })
      let waited = try await waits(3, clock, http)
      #expect(waited == [250, 500, 1000].map { Duration.milliseconds($0) })
    }
  }

  @Test("The resume signal reopens an offline machine's stream at once, from the start of the backoff @sessions.AC306208")
  func aSignalReopensAtOnce() async throws {
    let http = RecordingHTTPClient(streamMessages: { _ in offlineStream() })
    let settle = ManualClock()
    let resume = ResumeSignal(clock: settle)
    try await reading(http, resume: resume) { clock, list in
      try #require(await eventually { list.wrappedValue.isDaemonOffline })
      _ = try await waits(5, clock, http)
      try #require(await eventually { clock.pending == [.seconds(8)] })
      let before = opens(http)

      resume.send(.device)
      await settle.sleeping(ResumeSignal.settle)
      settle.advance(by: ResumeSignal.settle)

      // Reopened with the whole 8s still to run, and the next wait is the first one again.
      try #require(await eventually { opens(http) == before + 1 })
      #expect(await eventually { clock.pending == [.milliseconds(250)] })
    }
  }
}
