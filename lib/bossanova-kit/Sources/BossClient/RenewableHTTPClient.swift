import Connect
import Foundation
import Synchronization

/// An HTTP client whose connections can be given up on. A request on a connection that died
/// while the device slept or moved hangs, and HTTP/2 would send the next request down the same
/// one, so `renew` starts a new client. Each request holds the client it started on, so one still
/// in flight, a write among them, finishes there and is never sent twice.
final class RenewableHTTPClient: HTTPClientInterface, Sendable {
  private let make: @Sendable () -> any HTTPClientInterface
  private let current: Mutex<any HTTPClientInterface>

  init(_ make: @escaping @Sendable () -> any HTTPClientInterface) {
    self.make = make
    current = Mutex(make())
  }

  func renew() {
    let next = make()
    current.withLock { $0 = next }
  }

  @discardableResult
  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    let client = current.withLock { $0 }
    return client.unary(request: request, onMetrics: onMetrics) { response in
      withExtendedLifetime(client) { onResponse(response) }
    }
  }

  func stream(request: HTTPRequest<Data?>, responseCallbacks: ResponseCallbacks) -> RequestCallbacks<Data> {
    let client = current.withLock { $0 }
    // The callbacks hold the client until the stream closes: its delegate only holds it weakly.
    let held = ResponseCallbacks(
      receiveResponseHeaders: { headers in withExtendedLifetime(client) { responseCallbacks.receiveResponseHeaders(headers) } },
      receiveResponseData: { data in withExtendedLifetime(client) { responseCallbacks.receiveResponseData(data) } },
      receiveResponseMetrics: { metrics in withExtendedLifetime(client) { responseCallbacks.receiveResponseMetrics(metrics) } },
      receiveClose: { code, trailers, error in
        withExtendedLifetime(client) { responseCallbacks.receiveClose(code, trailers, error) }
      })
    return client.stream(request: request, responseCallbacks: held)
  }
}
