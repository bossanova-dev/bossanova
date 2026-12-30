import Connect
import Foundation
import Synchronization

final class RecordingHTTPClient: HTTPClientInterface, Sendable {
  struct StreamInput: Sendable {
    var path: String
    var message: Data
  }

  private let recorded = Mutex<[HTTPRequest<Data?>]>([])
  private let recordedInputs = Mutex<[StreamInput]>([])
  private let responder: @Sendable (HTTPRequest<Data?>) -> HTTPResponse
  private let streamMessages: @Sendable (HTTPRequest<Data?>) -> [Data]
  private let holdsStreams: Bool

  init(
    responder: @escaping @Sendable (HTTPRequest<Data?>) -> HTTPResponse = { _ in RecordingHTTPClient.ok() },
    streamMessages: @escaping @Sendable (HTTPRequest<Data?>) -> [Data] = { _ in [] },
    holdsStreams: Bool = false
  ) {
    self.responder = responder
    self.streamMessages = streamMessages
    self.holdsStreams = holdsStreams
  }

  static func ok(_ data: Data = Data()) -> HTTPResponse {
    HTTPResponse(
      code: .ok, headers: ["content-type": ["application/proto"]], message: data, trailers: [:], error: nil,
      tracingInfo: nil)
  }

  var requests: [HTTPRequest<Data?>] { recorded.withLock { $0 } }
  var paths: [String] { recorded.withLock { $0.map(\.url.path) } }
  var bodies: [Data?] { recorded.withLock { $0.map(\.message) } }
  var streamInputs: [StreamInput] { recordedInputs.withLock { $0 } }

  func bodies(for procedure: String) -> [Data] {
    recorded.withLock { $0.filter { $0.url.lastPathComponent == procedure }.compactMap(\.message) }
  }

  func authorization(for procedure: String) -> [String] {
    recorded.withLock { $0.filter { $0.url.lastPathComponent == procedure }.flatMap { ($0.headers["Authorization"] ?? []) + ($0.headers["authorization"] ?? []) } }
  }

  @discardableResult
  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    recorded.withLock { $0.append(request) }
    onResponse(responder(request))
    return Cancelable {}
  }

  func stream(
    request: HTTPRequest<Data?>,
    responseCallbacks: ResponseCallbacks
  ) -> RequestCallbacks<Data> {
    recorded.withLock { $0.append(request) }
    let messages = streamMessages(request)
    if !messages.isEmpty {
      responseCallbacks.receiveResponseHeaders(["content-type": ["application/connect+proto"]])
      for message in messages {
        responseCallbacks.receiveResponseData(Envelope._packMessage(message, using: nil))
      }
    }
    if !holdsStreams { responseCallbacks.receiveClose(.ok, [:], nil) }
    let path = request.url.path
    return RequestCallbacks(
      cancel: {},
      sendData: { [self] data in
        let message = (try? Envelope._unpackMessage(data, compressionPool: nil).unpacked) ?? data
        self.recordedInputs.withLock { $0.append(StreamInput(path: path, message: message)) }
      },
      sendClose: {})
  }
}
