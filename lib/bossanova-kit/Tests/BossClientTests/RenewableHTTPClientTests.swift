import Connect
import Foundation
import Network
import Synchronization
import Testing

@testable import BossClient

/// An HTTP server on this Mac that counts the TCP connections it accepts and keeps each open.
private final class CountingServer: Sendable {
  private let listener: NWListener
  private let count = Mutex(0)
  private let queue = DispatchQueue(label: "counting-server")

  var connections: Int { count.withLock { $0 } }

  init() throws {
    listener = try NWListener(using: .tcp, on: .any)
  }

  /// Starts listening and returns the address.
  func start() async -> URL {
    listener.newConnectionHandler = { [weak self] connection in
      guard let self else { return }
      count.withLock { $0 += 1 }
      connection.start(queue: queue)
      Self.serve(connection)
    }
    let port = await withCheckedContinuation { (c: CheckedContinuation<UInt16, Never>) in
      listener.stateUpdateHandler = { [listener] state in
        if case .ready = state { c.resume(returning: listener.port!.rawValue) }
      }
      listener.start(queue: queue)
    }
    return URL(string: "http://127.0.0.1:\(port)/")!
  }

  private static func serve(_ connection: NWConnection) {
    connection.receive(minimumIncompleteLength: 1, maximumLength: 65536) { data, _, isComplete, error in
      guard data?.isEmpty == false, error == nil, !isComplete else { return connection.cancel() }
      let answer = Data("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok".utf8)
      connection.send(content: answer, completion: .contentProcessed { _ in serve(connection) })
    }
  }

  func stop() { listener.cancel() }
}

@Suite(.timeLimit(.minutes(1))) struct RenewableHTTPClientTests {
  private func get(_ client: RenewableHTTPClient, _ url: URL) async -> String {
    await withCheckedContinuation { c in
      client.unary(request: HTTPRequest(url: url, headers: [:], message: nil, method: .get, trailers: nil, idempotencyLevel: .unknown)) { _ in
      } onResponse: { response in
        c.resume(returning: String(decoding: response.message ?? Data(), as: UTF8.self))
      }
    }
  }

  @Test("Renewing sends the next request down a new connection @sessions.AC306204")
  func renewingSendsTheNextRequestDownANewConnection() async throws {
    let server = try CountingServer()
    let url = await server.start()
    defer { server.stop() }
    let client = RenewableHTTPClient { URLSessionHTTPClient(configuration: .ephemeral) }

    #expect(await get(client, url) == "ok")
    #expect(await get(client, url) == "ok")
    #expect(server.connections == 1, "the client reuses its connection")

    client.renew()
    #expect(await get(client, url) == "ok")
    #expect(server.connections == 2)
  }

  @Test("The cloud backend's requests move to a new client when its connections are renewed @sessions.AC306204")
  func renewingTheCloudBackendsConnectionsReplacesItsClient() {
    let made = Mutex(0)
    let transport = RenewableHTTPClient {
      made.withLock { $0 += 1 }
      return URLSessionHTTPClient(configuration: .ephemeral)
    }
    let auth = CloudAuth(store: MemoryTokenStore())
    let backend = CloudBackend(environment: .production, auth: auth, httpClient: transport)

    backend.renewConnections()

    #expect(made.withLock { $0 } == 2)
    #expect(CloudBackend(environment: .production, auth: auth).transport != nil, "the app's backend is renewable")
  }
}
