import BossApp
import BossClient
import BossCore
import BossProto
import Connect
import Dependencies
import Foundation
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossDaemon

/// Holding a reply through this Mac's bossd, from the transcript read to the send.
@MainActor
@Suite struct LocalDaemonHoldTests {
  /// `canHold` nil is a bossd older than the field, whose answer leaves it out.
  @Test(
    "A reply asks this Mac's bossd to hold it only when the transcript says it can @chat.AC536005",
    arguments: [true, false, nil] as [Bool?])
  func aSendAsksToHoldOnlyWhenTheTranscriptSaysSo(canHold: Bool?) async throws {
    var read = Bossanova_V1_GetChatTranscriptResponse()
    read.exists = true
    if let canHold { read.canHoldReplies = canHold }
    var sent = Bossanova_V1_SendChatMessageResponse()
    sent.delivered = true
    let daemon = ScriptedDaemon([
      "GetChatTranscript": try read.serializedData(), "SendChatMessage": try sent.serializedData(),
    ])
    let backend = LocalDaemonBackend(
      endpoint: DaemonEndpoint(socketPath: "/nonexistent/bossd.sock"),
      client: Bossanova_V1_DaemonServiceClient(
        client: ProtocolClient(
          httpClient: daemon,
          config: ProtocolClientConfig(host: "http://localhost", networkProtocol: .connect, codec: ProtoCodec()))))

    try await withDependencies {
      $0.backend = BackendRouter(backend)
    } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "local-hold-\(UUID().uuidString)")!)
      let transcript = try await backend.transcript(sessionID: "s1", chatID: "c1")
      model.replyDrafts["c1"] = "go on"
      let sending = try #require(
        model.sendReply(
          session: Session(id: "s1", title: "Work"), chatID: "c1", transcript: transcript))
      await sending.value
    }

    let requests = try daemon.sent("SendChatMessage").map { try Bossanova_V1_SendChatMessageRequest(serializedBytes: $0) }
    #expect(requests.map(\.message) == ["go on"])
    #expect(requests.map(\.shouldHoldIfBlocked) == [canHold == true])
  }

  /// A stopped bossd leaves its token file, and its socket file when it did not stop cleanly.
  @Test("A reply sent while bossd is stopped goes back to the message box @chat.AC536001", arguments: [true, false])
  func aSendToAStoppedDaemonGivesTheWordsBack(isSocketLeft: Bool) async throws {
    try await withSocket { daemon in
      if !isSocketLeft { unlink(daemon.endpoint.socketPath) }
      let model = try await sendGoOn(to: daemon.endpoint)

      #expect(model.replyDrafts["c1"] == "go on")
      #expect(model.shownReplies("c1").isEmpty)
      #expect(model.banner?.text == "Bossanova isn’t answering on this Mac.")
    }
  }

  @Test("A reply bossd may have read before it stopped is not handed back @chat.AC536009")
  func aSendCutOffAfterItWasWrittenMayHaveArrived() async throws {
    try await withSocket { daemon in
      try daemon.hangUpOnEachRequest()
      let model = try await sendGoOn(to: daemon.endpoint)

      #expect(model.replyDrafts["c1"] == nil)
      #expect(model.shownReplies("c1").map { $0.note(isAnswerableHere: false)?.status } == ["Not confirmed"])
    }
  }

  private func sendGoOn(to endpoint: DaemonEndpoint) async throws -> AppModel {
    try await withDependencies {
      $0.backend = BackendRouter(LocalDaemonBackend(endpoint: endpoint))
    } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "local-hold-\(UUID().uuidString)")!)
      model.replyDrafts["c1"] = "go on"
      let sending = try #require(
        model.sendReply(
          session: Session(id: "s1", title: "Work"), chatID: "c1", transcript: Transcript(canHoldReplies: true)))
      await sending.value
      return model
    }
  }

  private func withSocket(_ body: (SocketDaemon) async throws -> Void) async throws {
    let daemon = try SocketDaemon()
    defer { daemon.remove() }
    try await body(daemon)
  }
}

/// bossd's token and socket files, with nobody listening until asked to.
final class SocketDaemon: Sendable {
  let endpoint: DaemonEndpoint
  private let folder: URL
  private let listener: Int32

  init() throws {
    // A unix socket's path has to fit in 104 bytes, which the temporary directory's can fill.
    folder = URL(fileURLWithPath: "/tmp/boss-hold-\(UUID().uuidString.prefix(8))")
    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    endpoint = DaemonEndpoint(socketPath: folder.appendingPathComponent("bossd.sock").path)
    try Data(String(repeating: "a", count: 64).utf8).write(to: URL(fileURLWithPath: endpoint.tokenPath))
    listener = socket(AF_UNIX, SOCK_STREAM, 0)
    var address = sockaddr_un()
    address.sun_family = sa_family_t(AF_UNIX)
    withUnsafeMutableBytes(of: &address.sun_path) { $0.copyBytes(from: endpoint.socketPath.utf8) }
    let bound = withUnsafePointer(to: &address) {
      $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(listener, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
    }
    guard bound == 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }
  }

  /// Reads some of each request, then closes, after `answer` if there is one.
  func hangUpOnEachRequest(after answer: String = "") throws {
    guard listen(listener, 8) == 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }
    let listener = listener
    Thread.detachNewThread {
      while case let connection = accept(listener, nil, nil), connection >= 0 {
        var byte: UInt8 = 0
        _ = read(connection, &byte, 1)
        _ = answer.withCString { write(connection, $0, strlen($0)) }
        close(connection)
      }
    }
  }

  func remove() {
    close(listener)
    try? FileManager.default.removeItem(at: folder)
  }
}

/// bossd's socket, answering each procedure with a fixed body and keeping what was asked of it.
final class ScriptedDaemon: HTTPClientInterface, Sendable {
  private let answers: [String: Data]
  private let requests = Mutex<[HTTPRequest<Data?>]>([])

  init(_ answers: [String: Data]) { self.answers = answers }

  func sent(_ procedure: String) -> [Data] {
    requests.withLock { $0.filter { $0.url.lastPathComponent == procedure }.compactMap(\.message) }
  }

  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    requests.withLock { $0.append(request) }
    onResponse(
      HTTPResponse(
        code: .ok, headers: ["content-type": ["application/proto"]], message: answers[request.url.lastPathComponent],
        trailers: [:], error: nil, tracingInfo: nil))
    return Cancelable {}
  }

  func stream(request: HTTPRequest<Data?>, responseCallbacks: ResponseCallbacks) -> RequestCallbacks<Data> {
    fatalError("holding a reply opens no stream")
  }
}
