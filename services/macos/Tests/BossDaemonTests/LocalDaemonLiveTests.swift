import BossClient
import BossCore
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossDaemon

/// The session list and a session's chats, read from this Mac's bossd as it reports changes.
@Suite struct LocalDaemonLiveTests {
  @Test("The signed-out list and chats read again when bossd names the session @sessions.AC558401")
  func aReportedChangeIsReadAtOnce() async throws {
    let daemon = WatchedDaemon()
    let backend = daemon.backend()
    var lists = try #require(backend.sessionChanges()).makeAsyncIterator()
    var chats = backend.chats(sessionID: "s1").makeAsyncIterator()
    #expect(try await lists.next()?.sessions.map(\.title) == ["Start"])
    #expect(try await chats.next()?.chats.map(\.title) == ["Start"])

    daemon.rename("Renamed", saying: ["s1"])
    #expect(try await lists.next()?.sessions.map(\.title) == ["Renamed"])
    #expect(try await chats.next()?.chats.map(\.title) == ["Renamed"])
  }

  @Test("With a bossd that cannot report changes the list is polled, and chats still come @sessions.AC558402")
  func anOlderDaemonIsPolled() async throws {
    let backend = WatchedDaemon(canWatch: false).backend()
    var lists = try #require(backend.sessionChanges()).makeAsyncIterator()
    await #expect { try await lists.next() } throws: { ($0 as? BackendError)?.kind == .unsupported }
    var chats = backend.chats(sessionID: "s1").makeAsyncIterator()
    #expect(try await chats.next()?.chats.map(\.title) == ["Start"])
  }

  @Test("An older bossd's plain 404 reads as a call it does not have @sessions.AC558402")
  func anUnknownCallIsUnsupported() async throws {
    let daemon = try SocketDaemon()
    defer { daemon.remove() }
    try daemon.hangUpOnEachRequest(
      after: "HTTP/1.1 404 Not Found\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: 0\r\n\r\n")
    var lists = try #require(LocalDaemonBackend(endpoint: daemon.endpoint).sessionChanges()).makeAsyncIterator()
    await #expect { try await lists.next() } throws: { ($0 as? BackendError)?.kind == .unsupported }
  }
}

/// A bossd with one session and one chat of the same title. Nothing is read on a timer within a test.
private final class WatchedDaemon: HTTPClientInterface, Sendable {
  private let canWatch: Bool
  private let title = Mutex("Start")
  private let watches = Mutex<[ResponseCallbacks]>([])

  init(canWatch: Bool = true) { self.canWatch = canWatch }

  func backend() -> LocalDaemonBackend {
    var backend = LocalDaemonBackend(
      endpoint: DaemonEndpoint(socketPath: "/nonexistent/bossd.sock"),
      client: Bossanova_V1_DaemonServiceClient(
        client: ProtocolClient(
          httpClient: self,
          config: ProtocolClientConfig(host: "http://localhost", networkProtocol: .connect, codec: ProtoCodec()))))
    backend.pace = WatchPace(gap: .milliseconds(1), limit: .seconds(600))
    return backend
  }

  func rename(_ new: String, saying ids: [String]) {
    title.withLock { $0 = new }
    for watch in watches.withLock({ $0 }) { Self.say(ids, to: watch) }
  }

  private static func say(_ ids: [String], to watch: ResponseCallbacks) {
    var change = Bossanova_V1_WatchSessionsResponse()
    change.sessionIds = ids
    guard let data = try? change.serializedData() else { return }
    watch.receiveResponseData(Envelope._packMessage(data, using: nil))
  }

  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    let title = title.withLock { $0 }
    let message: any SwiftProtobuf.Message
    switch request.url.lastPathComponent {
    case "ListSessions":
      var session = Bossanova_V1_Session()
      (session.id, session.title) = ("s1", title)
      var r = Bossanova_V1_ListSessionsResponse()
      r.sessions = [session]
      message = r
    case "ListChats":
      var chat = Bossanova_V1_AgentChat()
      (chat.agentSessionID, chat.title) = ("c1", title)
      var r = Bossanova_V1_ListChatsResponse()
      r.chats = [chat]
      message = r
    default: message = Bossanova_V1_GetChatStatusesResponse()
    }
    onResponse(
      HTTPResponse(
        code: .ok, headers: ["content-type": ["application/proto"]], message: try? message.serializedData(),
        trailers: [:], error: nil, tracingInfo: nil))
    return Cancelable {}
  }

  func stream(request: HTTPRequest<Data?>, responseCallbacks: ResponseCallbacks) -> RequestCallbacks<Data> {
    guard canWatch else {
      responseCallbacks.receiveClose(.unimplemented, [:], nil)
      return RequestCallbacks(cancel: {}, sendData: { _ in }, sendClose: {})
    }
    responseCallbacks.receiveResponseHeaders(["content-type": ["application/connect+proto"]])
    Self.say([], to: responseCallbacks)
    watches.withLock { $0.append(responseCallbacks) }
    return RequestCallbacks(cancel: {}, sendData: { _ in }, sendClose: {})
  }
}
