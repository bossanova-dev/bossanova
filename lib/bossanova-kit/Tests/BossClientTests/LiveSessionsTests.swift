import BossCore
import BossProto
import Connect
import Dependencies
import Foundation
import Sharing
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossClient

private func eventually(_ condition: () -> Bool) async -> Bool {
  let end = ContinuousClock.now.advanced(by: .seconds(30))
  while ContinuousClock.now < end {
    if condition() { return true }
    try? await Task.sleep(for: .milliseconds(5))
  }
  return condition()
}

private func change(_ rows: [(id: String, title: String, revision: String)], order: [String]? = nil) -> Bossanova_V1_ProxyStreamSessionsResponse {
  var r = Bossanova_V1_ProxyStreamSessionsResponse()
  r.sessions = rows.map { row in
    var s = Bossanova_V1_Session()
    (s.id, s.title, s.daemonID) = (row.id, row.title, "d1")
    return s
  }
  r.revisions = rows.map(\.revision)
  if let order { (r.hasSessionIds_p, r.sessionIds) = (true, order) }
  return r
}

private func cloud(_ http: RecordingHTTPClient) -> CloudBackend {
  let claims = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "")
  let tokens = CloudTokens(accessToken: "h.\(claims).s", refreshToken: "r", email: "user@example.com", environment: .production)
  return CloudBackend(
    environment: .production, auth: CloudAuth(store: MemoryTokenStore(tokens)), contentGate: .admitsAll, httpClient: http)
}

@Suite(.timeLimit(.minutes(1))) struct LiveSessionsTests {
  private func titles(_ backend: CloudBackend) async throws -> [[String]] {
    var said: [[String]] = []
    for try await list in try #require(backend.sessionChanges()) { said.append(list.sessions.map(\.title)) }
    return said
  }

  @Test("A stream opened again names the rows held, and is sent only what changed @sessions.AC556301")
  func aReconnectAsksOnlyForWhatChanged() async throws {
    let opened = Mutex(0)
    let http = RecordingHTTPClient(streamMessages: { _ in
      let isFirst = opened.withLock { n in
        n += 1
        return n == 1
      }
      let said =
        isFirst
        ? [change([("a", "A", "1"), ("b", "B", "1")], order: ["a", "b"]), change([("b", "B2", "2")])]
        : [change([("c", "C", "1")], order: ["c", "b"])]
      return said.map { try! $0.serializedData() }
    })
    let backend = cloud(http)
    #expect(try await titles(backend) == [["A", "B"], ["A", "B2"]])
    #expect(try await titles(backend) == [["C", "B2"]])

    let asked = try http.streamInputs.map { try Bossanova_V1_ProxyStreamSessionsRequest(serializedBytes: $0.message) }
    let known = asked.map { $0.known.map { "\($0.sessionID)@\($0.revision)" }.sorted() }
    #expect(known == [[], ["a@1", "b@2"]])
  }

  @Test("A row whose words could not be opened is asked for again @sessions.AC556301")
  func aLockedRowIsSentAgain() async throws {
    var locked = change([("a", "", "1"), ("b", "B", "1")], order: ["a", "b"])
    locked.sessions[0].sealedBody = Bossanova_V1_SealedBody()
    var keepalive = Bossanova_V1_ProxyStreamSessionsResponse()
    keepalive.isKeepalive = true
    let said = [locked, keepalive, change([("b", "never read", "2")])].map { try! $0.serializedData() }
    let http = RecordingHTTPClient(streamMessages: { _ in said }, holdsStreams: true)
    let backend = cloud(http)
    #expect(try await titles(backend).count == 1)
    #expect(backend.heldSessions.known.map(\.id) == ["b"])
  }

  @Test("A name whose key may still come is loading, and its list is read again without waiting for the server @web-dashboard.AC560101")
  func aNameWithNoKeyYetIsLoading() async throws {
    var locked = change([("a", "Encrypted session", "1"), ("b", "B", "1")], order: ["a", "b"])
    locked.sessions[0].sealedBody = Bossanova_V1_SealedBody()
    let said = try locked.serializedData()
    let http = RecordingHTTPClient(streamMessages: { _ in [said] }, holdsStreams: true)
    var lists: [[Bool]] = []
    // It ends by itself, though the server says nothing more.
    for try await list in try #require(cloud(http).sessionChanges()) { lists.append(list.sessions.map(\.isNameLoading)) }
    #expect(lists == [[true, false]])
  }

  @Test("While the list is live, neither it nor an open session is read on a timer @sessions.AC556301")
  func aLiveListIsNotPolled() async throws {
    let said = try change([("a", "A", "1")], order: ["a"]).serializedData()
    let http = RecordingHTTPClient(streamMessages: { _ in [said] }, holdsStreams: true)
    let clock = ManualClock()
    try await withDependencies {
      $0.backend = BackendRouter(cloud(http))
      $0.readClock = clock
    } operation: {
      @SharedReader(.sessions) var list
      try #require(await eventually { $list.wrappedValue.sessions.map(\.title) == ["A"] })
      let before = http.paths.count
      @SharedReader(.session("a")) var session
      try #require(await eventually { $session.wrappedValue?.title == "A" })
      for _ in 0..<5 {
        await clock.sleeping(.seconds(3))
        clock.advance(by: .seconds(5))
      }
      #expect(http.paths.count == before)
      #expect(http.paths.allSatisfy { $0.hasSuffix("/ProxyStreamSessions") })
    }
  }
}

@Suite(.timeLimit(.minutes(1))) struct LiveReadTests {
  private final class Log: Sendable {
    let polls = Mutex(0)
    let live = Mutex<[Bool]>([])
    let opens = Mutex(0)
    let silences = Mutex(0)
    let values = Mutex<[Int]>([])
  }

  /// Runs a read whose polls answer 100, 101 and so on, and whose stream is what `open` makes.
  private func reading(
    open: @escaping @Sendable () -> AsyncThrowingStream<Int, Error>, _ test: (ManualClock, Log) async throws -> Void
  ) async throws {
    let (clock, log) = (ManualClock(), Log())
    let read = LiveRead<Int>(
      open: {
        log.opens.withLock { $0 += 1 }
        return open()
      }, interval: .seconds(5), clock: clock,
      fetch: {
        log.polls.withLock { n in
          defer { n += 1 }
          return 100 + n
        }
      }, answered: { _, _ in }, setLive: { isLive in log.live.withLock { $0.append(isLive) } },
      onSilence: { log.silences.withLock { $0 += 1 } })
    let running = Task { for try await v in read.values() { log.values.withLock { $0.append(v) } } }
    defer { running.cancel() }
    try await test(clock, log)
  }

  @Test("A computer or server with no live list is polled at once, and not asked for one again @sessions.AC556302")
  func anUnsupportedStreamIsPolled() async throws {
    try await reading(open: { AsyncThrowingStream { $0.finish(throwing: BackendError.unsupported("This")) } }) { clock, log in
      for n in 1...3 {
        try #require(await eventually { log.values.withLock { $0.count } == n })
        await clock.sleeping(.seconds(5))
        clock.advance(by: .seconds(5))
      }
      #expect(log.opens.withLock { $0 } == 1)
      #expect(log.live.withLock { $0 }.isEmpty)
    }
  }

  @Test("A stream something on the way holds back is polled beside, and tried again @sessions.AC556302")
  func aHeldBackStreamIsPolledBeside() async throws {
    try await reading(open: { AsyncThrowingStream { _ in } }) { clock, log in
      await clock.sleeping(LiveRead<Int>.headStart)
      await clock.sleeping(LiveRead<Int>.firstAnswer)
      #expect(log.polls.withLock { $0 } == 0)
      clock.advance(by: LiveRead<Int>.headStart)
      try #require(await eventually { log.values.withLock { $0 } == [100] })
      clock.advance(by: LiveRead<Int>.firstAnswer)
      await clock.sleeping(.milliseconds(250))
      clock.advance(by: .milliseconds(250))
      try #require(await eventually { log.opens.withLock { $0 } == 2 })
    }
  }

  @Test("A live stream that goes silent is dropped for polls until it answers again @sessions.AC556302")
  func aSilentStreamIsReplaced() async throws {
    let opened = Mutex(0)
    let open: @Sendable () -> AsyncThrowingStream<Int, Error> = {
      let n = opened.withLock { n in
        n += 1
        return n
      }
      return AsyncThrowingStream { $0.yield(n) }
    }
    try await reading(open: open) { clock, log in
      try #require(await eventually { log.live.withLock { $0 } == [true] })
      await clock.sleeping(LiveRead<Int>.silence)
      clock.advance(by: LiveRead<Int>.silence)
      try #require(await eventually { log.live.withLock { $0 } == [true, false] })
      #expect(log.silences.withLock { $0 } == 1)
      await clock.sleeping(.milliseconds(250))
      clock.advance(by: .milliseconds(250))
      try #require(await eventually { log.live.withLock { $0 } == [true, false, true] })
      #expect(await eventually { log.values.withLock { $0 }.last == 2 })
    }
  }
}
