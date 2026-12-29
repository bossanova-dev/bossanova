import Connect
import Foundation
import os

/// Connect's HTTP client over a unix domain socket, the way the TUI reaches bossd.
///
/// URLSession cannot dial a unix socket, so each call opens its own socket, writes one HTTP/1.1
/// request with `Connection: close`, and parses the response as it arrives. It uses a plain
/// `AF_UNIX` socket, as the Go clients do: Network.framework's `NWConnection` reports spurious
/// ENETDOWN failures on unix sockets under load, after the request is already written.
/// bossd serves Connect over HTTP/1.1, which carries unary and server-streaming calls. Client and
/// bidirectional streams need HTTP/2 and are not supported.
public final class UnixSocketHTTPClient: HTTPClientInterface, Sendable {
  public let socketPath: String
  private let queue = DispatchQueue(label: "dev.bossanova.unix-http")

  public init(socketPath: String) {
    self.socketPath = socketPath
  }

  @discardableResult
  public func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    let body = OSAllocatedUnfairLock(initialState: Data())
    let head = OSAllocatedUnfairLock<(Int, Headers)?>(initialState: nil)
    let exchange = Exchange(
      socketPath: socketPath, queue: queue,
      onHead: { status, headers in head.withLock { $0 = (status, headers) } },
      onBody: { data in body.withLock { $0.append(data) } },
      onEnd: { error in
        onMetrics(HTTPMetrics(taskMetrics: nil))
        // A body cut off after its head is a failed call, never an `.ok` one: connect-swift reads
        // the error only when the code is not `.ok`.
        if error == nil, let (status, headers) = head.withLock({ $0 }) {
          onResponse(
            HTTPResponse(
              code: Code.fromHTTPStatus(status), headers: headers, message: body.withLock { $0 },
              trailers: [:], error: error, tracingInfo: .init(httpStatus: status)))
        } else {
          let e = error ?? ConnectError(code: .unavailable, message: "Bossanova on this Mac didn’t answer. Try again.")
          let code = e is CancellationError ? .canceled : (e as? ConnectError)?.code ?? .unavailable
          onResponse(
            HTTPResponse(
              code: code, headers: [:], message: nil, trailers: [:],
              error: ConnectError(code: code, message: "Bossanova on this Mac didn’t answer: \(e.localizedDescription)", exception: e),
              tracingInfo: nil))
        }
      })
    exchange.start(request: request, body: request.message ?? Data())
    return Cancelable { exchange.cancel() }
  }

  public func stream(
    request: HTTPRequest<Data?>, responseCallbacks: ResponseCallbacks
  ) -> RequestCallbacks<Data> {
    // A server-streaming call sends its one request message and then closes its side. HTTP/1.1
    // needs the whole body up front, so buffer until the close and then send.
    let pending = OSAllocatedUnfairLock(initialState: Data())
    let closed = OSAllocatedUnfairLock(initialState: false)
    let exchange = Exchange(
      socketPath: socketPath, queue: queue,
      onHead: { status, headers in
        let code = Code.fromHTTPStatus(status)
        guard code == .ok else {
          // Its headers are left out: connect-swift reports a plain-text refusal, as an older bossd
          // gives a call it does not know, by its content type rather than its status.
          closed.withLock { $0 = true }
          responseCallbacks.receiveClose(code, [:], nil)
          return
        }
        responseCallbacks.receiveResponseHeaders(headers)
      },
      onBody: { data in
        if !closed.withLock({ $0 }) { responseCallbacks.receiveResponseData(data) }
      },
      onEnd: { error in
        let already = closed.withLock { c -> Bool in
          defer { c = true }
          return c
        }
        guard !already else { return }
        if let error {
          responseCallbacks.receiveClose(
            .unavailable, [:], ConnectError(code: .unavailable, message: error.localizedDescription, exception: error))
        } else {
          responseCallbacks.receiveClose(.ok, [:], nil)
        }
      })
    return RequestCallbacks(
      cancel: { exchange.cancel() },
      sendData: { data in pending.withLock { $0.append(data) } },
      sendClose: { exchange.start(request: request, body: pending.withLock { $0 }) })
  }
}

/// Nothing listens on bossd's socket, so none of the request was written.
struct DialFailure: LocalizedError {
  let cause: any Error
  var errorDescription: String? { cause.localizedDescription }
}

/// One HTTP/1.1 request and response on its own socket connection.
final class Exchange: @unchecked Sendable {
  private let socketPath: String
  private let queue: DispatchQueue
  private let onHead: @Sendable (Int, Headers) -> Void
  private let onBody: @Sendable (Data) -> Void
  private let onEnd: @Sendable (Error?) -> Void
  // Touched only on `queue`.
  private var io: DispatchIO?
  private var parser = HTTP1Parser()
  private var finished = false
  private var retries = 0

  init(
    socketPath: String, queue: DispatchQueue, onHead: @escaping @Sendable (Int, Headers) -> Void,
    onBody: @escaping @Sendable (Data) -> Void, onEnd: @escaping @Sendable (Error?) -> Void
  ) {
    self.socketPath = socketPath
    self.queue = queue
    self.onHead = onHead
    self.onBody = onBody
    self.onEnd = onEnd
  }

  func start(request: HTTPRequest<Data?>, body: Data) {
    let payload = Self.encode(request, body: body)
    queue.async { self.connect(payload) }
  }

  func cancel() { queue.async { self.finish(CancellationError()) } }

  private func connect(_ payload: Data) {
    guard !finished else { return }
    let fd: Int32
    do {
      fd = try Self.dial(socketPath)
    } catch let error as POSIXError where [.ECONNREFUSED, .EAGAIN, .EINTR].contains(error.code) && retries < 5 {
      // A daemon under load can have a full accept queue for a moment; nothing was sent yet.
      retries += 1
      queue.asyncAfter(deadline: .now() + .milliseconds(25 << retries)) { self.connect(payload) }
      return
    } catch {
      return finish(DialFailure(cause: error))
    }
    let io = DispatchIO(type: .stream, fileDescriptor: fd, queue: queue) { _ in close(fd) }
    io.setLimit(lowWater: 1)
    self.io = io
    payload.withUnsafeBytes { raw in
      io.write(offset: 0, data: DispatchData(bytes: raw), queue: queue) { [weak self] done, _, errno in
        guard let self else { return }
        if errno != 0 { return self.finish(POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)) }
        if done { self.receive(io) }
      }
    }
  }

  /// A connected, blocking `AF_UNIX` stream socket. Connecting to a local socket does not block
  /// for long: it succeeds, or fails at once when nothing listens or the queue is full.
  static func dial(_ path: String) throws -> Int32 {
    let fd = socket(AF_UNIX, SOCK_STREAM, 0)
    guard fd >= 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }
    var on: Int32 = 1
    setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &on, socklen_t(MemoryLayout<Int32>.size))
    var addr = sockaddr_un()
    addr.sun_family = sa_family_t(AF_UNIX)
    let bytes = Array(path.utf8)
    guard bytes.count < MemoryLayout.size(ofValue: addr.sun_path) else {
      close(fd)
      throw POSIXError(.ENAMETOOLONG)
    }
    withUnsafeMutableBytes(of: &addr.sun_path) { dst in
      dst.copyBytes(from: bytes)
      dst[bytes.count] = 0
    }
    let result = withUnsafePointer(to: &addr) {
      $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
    }
    guard result == 0 else {
      let code = POSIXErrorCode(rawValue: errno) ?? .EIO
      close(fd)
      throw POSIXError(code)
    }
    return fd
  }

  static func encode(_ request: HTTPRequest<Data?>, body: Data) -> Data {
    var path = request.url.path
    if path.isEmpty { path = "/" }
    if let q = request.url.query { path += "?" + q }
    var head = "\(request.method.rawValue) \(path) HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n"
    for (name, values) in request.headers.sorted(by: { $0.key < $1.key }) {
      // connect-swift may ask for compression; bossd answers identity when it is not offered.
      if name.lowercased() == "content-length" || name.lowercased() == "host" { continue }
      for v in values { head += "\(name): \(v)\r\n" }
    }
    head += "Content-Length: \(body.count)\r\n\r\n"
    var out = Data(head.utf8)
    out.append(body)
    return out
  }

  private func receive(_ io: DispatchIO) {
    io.read(offset: 0, length: Int.max, queue: queue) { [weak self] done, data, errno in
      guard let self, !self.finished else { return }
      if let data, !data.isEmpty {
        do {
          for event in try self.parser.feed(Data(data)) {
            switch event {
            case .head(let status, let headers): self.onHead(status, headers)
            case .body(let d): self.onBody(d)
            case .end: self.finish(nil)
            }
          }
        } catch {
          return self.finish(error)
        }
      }
      guard done, !self.finished else { return }
      if errno != 0 {
        self.finish(POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO))
      } else {
        self.finish(self.parser.finish() ? nil : ConnectError(code: .unavailable, message: "Bossanova on this Mac stopped partway through its answer. Try again."))
      }
    }
  }

  private func finish(_ error: Error?) {
    guard !finished else { return }
    finished = true
    onEnd(error)
    io?.close(flags: .stop)
    io = nil
  }
}
