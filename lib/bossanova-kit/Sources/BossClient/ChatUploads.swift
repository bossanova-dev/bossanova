import Foundation

/// What became of one file sent to a chat's reply box.
public enum UploadResult: Sendable, Equatable {
  /// The daemon holds the file until a send names this id.
  case uploaded(id: String)
  case failed(String)
}

/// Where a chat's reply box sends its files before a message names them.
public protocol ChatUploadChannel: Sendable {
  /// Uploads the file, reporting the share the daemon has acknowledged. Cancelling the task
  /// cancels the transfer.
  func upload(_ file: URL, progress: @escaping @Sendable (Double) -> Void) async -> UploadResult
  func close() async
}

/// The upload frames of bosso's `/ws/attach` (services/web/src/features/chat/lib/wsAttach.ts):
/// `u8 kind | u24 length | payload`, every integer unsigned big-endian.
enum AttachFrame {
  static let subprotocol = "bossanova-attach.v1"
  static let maxPayload = 1 << 20
  static let maxIDBytes = 64
  static let maxNameBytes = 255
  /// The data a chunk frame carries, after its id and sequence number.
  static let chunkBytes = maxPayload - (1 + maxIDBytes + 8)
  static let maxUploadBytes = 500 * 1024 * 1024
  static let maxInFlightChunks = 4

  enum Kind: UInt8 {
    case data = 0, resize = 1, exit = 3, attachedClients = 4, resync = 5
    case start = 6, chunk, finish, cancel, ack, result
    case sealedKey = 12, sealedData = 13
  }

  enum Inbound: Equatable {
    /// Terminal output.
    case data(Data)
    /// The terminal ended; the reason is the daemon's.
    case exit(String)
    /// The daemon is about to repaint the whole screen.
    case resync
    case ack(id: String, seq: UInt64, bytes: UInt64)
    case result(id: String, ok: Bool, message: String)
    case other
  }

  /// bosso's `/ws/attach` beside its API.
  static func socketURL(_ orchestrator: URL) -> URL {
    socketURL(orchestrator, nonce: nil)
  }

  static func socketURL(_ orchestrator: URL, nonce: String?) -> URL {
    let url = orchestrator.appending(path: "ws/attach")
    guard var parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return url }
    parts.scheme = parts.scheme == "http" ? "ws" : "wss"
    if let nonce, !nonce.isEmpty {
      var items = (parts.queryItems ?? []).filter { $0.name != "attach_nonce" }
      items.append(URLQueryItem(name: "attach_nonce", value: nonce))
      parts.queryItems = items
    }
    return parts.url ?? url
  }

  static func frame(_ kind: Kind, _ payload: Data) -> Data {
    let n = payload.count
    return Data([kind.rawValue, UInt8(n >> 16 & 0xff), UInt8(n >> 8 & 0xff), UInt8(n & 0xff)]) + payload
  }

  static func idPrefix(_ id: String) -> Data {
    let bytes = Data(id.utf8)
    return Data([UInt8(bytes.count)]) + bytes
  }

  static func u64(_ v: UInt64) -> Data { withUnsafeBytes(of: v.bigEndian) { Data($0) } }

  static func start(id: String, size: UInt64, name: String) -> Data {
    let n = Data(name.utf8)
    return frame(.start, idPrefix(id) + u64(size) + withUnsafeBytes(of: UInt16(n.count).bigEndian) { Data($0) } + n)
  }

  static func data(_ bytes: Data) -> Data { frame(.data, bytes) }

  static func resize(cols: Int, rows: Int) -> Data {
    frame(.resize, withUnsafeBytes(of: UInt32(cols).bigEndian) { Data($0) } + withUnsafeBytes(of: UInt32(rows).bigEndian) { Data($0) })
  }

  static func chunk(id: String, seq: UInt64, _ data: Data) -> Data { frame(.chunk, idPrefix(id) + u64(seq) + data) }
  static func finish(id: String) -> Data { frame(.finish, idPrefix(id)) }
  static func cancel(id: String, reason: String) -> Data { frame(.cancel, idPrefix(id) + Data(reason.utf8)) }
  static func sealedData(_ payload: Data) -> Data { frame(.sealedData, payload) }

  static func header(_ data: Data) -> (kind: UInt8, payload: Data)? {
    guard data.count >= 4 else { return nil }
    let start = data.startIndex
    let length = Int(data[start + 1]) << 16 | Int(data[start + 2]) << 8 | Int(data[start + 3])
    guard length <= maxPayload, data.count >= 4 + length else { return nil }
    let payloadStart = start + 4
    return (data[start], Data(data[payloadStart..<(payloadStart + length)]))
  }

  static func decode(_ data: Data) -> Inbound? {
    guard let (rawKind, payloadData) = header(data) else { return nil }
    let payload = [UInt8](payloadData)
    switch Kind(rawValue: rawKind) {
    case .data: return .data(payloadData)
    case .resync: return .resync
    case .exit:
      struct Exit: Decodable { var reason: String? }
      return .exit((try? JSONDecoder().decode(Exit.self, from: payloadData))?.reason ?? "")
    case .ack, .result: break
    default: return .other
    }
    guard let n = payload.first.map(Int.init), n > 0, n <= maxIDBytes, payload.count > n,
      let id = String(bytes: payload[1...n], encoding: .utf8)
    else { return nil }
    let rest = Array(payload[(1 + n)...])
    func read(_ at: Int) -> UInt64 { rest[at..<at + 8].reduce(0) { $0 << 8 | UInt64($1) } }
    if rawKind == Kind.ack.rawValue {
      guard rest.count == 16 else { return nil }
      return .ack(id: id, seq: read(0), bytes: read(8))
    }
    return .result(id: id, ok: rest[0] & 1 != 0, message: String(decoding: rest.dropFirst(), as: UTF8.self))
  }

  /// Why a file cannot be sent, before a byte of it moves (wsAttach's checkUploadable).
  static func refusal(name: String, size: Int) -> String? {
    if size <= 0 { return "File is empty." }
    if size > maxUploadBytes { return "File is larger than the \(maxUploadBytes / (1024 * 1024)) MiB upload limit." }
    if name.isEmpty { return "File has no name." }
    if name == "." || name == ".." { return "File name must not contain path traversal." }
    if name.utf8.count > maxNameBytes { return "File name is too long." }
    return nil
  }
}

/// One `/ws/attach` connection as the channel sees it.
protocol AttachSocket: AnyObject, Sendable {
  func send(_ data: Data) async throws
  /// The next binary frame; a text frame is the daemon saying it is offline.
  func receive() async throws -> AttachMessage
  /// The code the server closed with, once it has.
  var closeCode: Int { get }
  func close()
}

enum AttachMessage: Sendable {
  case binary(Data)
  case text(String)
}

/// The upload-only attach socket over URLSession; the attach token rides as a subprotocol.
final class URLSessionAttachSocket: AttachSocket {
  let task: URLSessionWebSocketTask

  init(url: URL, token: String) {
    task = URLSession.shared.webSocketTask(with: url, protocols: [AttachFrame.subprotocol, token])
    task.maximumMessageSize = AttachFrame.maxPayload + 4
    task.resume()
  }

  func send(_ data: Data) async throws { try await task.send(.data(data)) }

  func receive() async throws -> AttachMessage {
    switch try await task.receive() {
    case .data(let d): return .binary(d)
    case .string(let s): return .text(s)
    @unknown default: return .text("")
    }
  }

  var closeCode: Int { task.closeCode.rawValue }
  func close() { task.cancel(with: .normalClosure, reason: nil) }
}

/// A chat's upload channel (useChatAttachments' AttachmentQueue over wsAttach's upload loop): one
/// socket opened on the first upload, at most four chunks unacknowledged per file, and a transfer
/// that hears nothing for a minute abandoned. A socket that closes fails every file still on it;
/// the next upload opens a fresh one, unless the machine refused uploads outright.
public actor AttachUploadChannel: ChatUploadChannel {
  final class Waiter: Sendable {
    let continuation: CheckedContinuation<Bool, Never>
    init(_ c: CheckedContinuation<Bool, Never>) { continuation = c }
  }

  struct Transfer {
    var size: UInt64
    var sentChunks: UInt64 = 0
    var sentBytes: UInt64 = 0
    var ackedChunks: UInt64 = 0
    var ackedBytes: UInt64 = 0
    var result: UploadResult?
    var waiters: [Waiter] = []
    var progress: @Sendable (Double) -> Void
  }

  let connect: @Sendable () async throws -> any AttachSocket
  let stallTimeout: Duration
  var socket: (any AttachSocket)?
  var transfers: [String: Transfer] = [:]
  /// Set when the machine refused uploads for good; every later upload fails with it.
  var refusal: String?

  init(stallTimeout: Duration = .seconds(60), connect: @escaping @Sendable () async throws -> any AttachSocket) {
    self.connect = connect
    self.stallTimeout = stallTimeout
  }

  /// The channel to bosso's `/ws/attach` at `orchestrator`, authorised by a fresh upload token.
  public init(orchestrator: URL, token: @escaping @Sendable () async throws -> String) {
    let target = AttachFrame.socketURL(orchestrator)
    self.init { URLSessionAttachSocket(url: target, token: try await token()) }
  }

  public func upload(_ file: URL, progress: @escaping @Sendable (Double) -> Void) async -> UploadResult {
    if let refusal { return .failed(refusal) }
    let name = file.lastPathComponent
    let size = (try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
    if let why = AttachFrame.refusal(name: name, size: size) { return .failed(why) }
    guard let handle = try? FileHandle(forReadingFrom: file) else { return .failed("The file could not be read.") }
    defer { try? handle.close() }
    let socket: any AttachSocket
    do { socket = try await open() } catch { return .failed("Could not reach Bossanova Cloud to upload.") }

    let id = "u-\(UUID().uuidString.lowercased())"
    transfers[id] = Transfer(size: UInt64(size), progress: progress)
    defer { transfers[id] = nil }
    do {
      try await socket.send(AttachFrame.start(id: id, size: UInt64(size), name: name))
      var seq: UInt64 = 0
      while transfers[id]?.result == nil, let t = transfers[id], t.sentBytes < t.size {
        if Task.isCancelled { return await abandon(id, socket, "Upload canceled.") }
        if t.sentChunks - t.ackedChunks >= UInt64(AttachFrame.maxInFlightChunks) {
          if await !nextEvent(id) { return await abandon(id, socket, "The upload stalled.") }
          continue
        }
        guard let data = try handle.read(upToCount: AttachFrame.chunkBytes), !data.isEmpty else {
          return await abandon(id, socket, "The file changed while it was uploading.")
        }
        try await socket.send(AttachFrame.chunk(id: id, seq: seq, data))
        seq += 1
        transfers[id]?.sentChunks = seq
        transfers[id]?.sentBytes += UInt64(data.count)
      }
      if transfers[id]?.result == nil { try await socket.send(AttachFrame.finish(id: id)) }
      while transfers[id]?.result == nil {
        if Task.isCancelled { return await abandon(id, socket, "Upload canceled.") }
        if await !nextEvent(id) { return await abandon(id, socket, "The upload stalled.") }
      }
      return transfers[id]?.result ?? .failed("The upload stopped.")
    } catch {
      return transfers[id]?.result ?? .failed("Connection closed before the upload finished.")
    }
  }

  public func close() {
    socket?.close()
    socket = nil
    settleAll("Upload canceled.")
  }

  func open() async throws -> any AttachSocket {
    if let socket { return socket }
    let opened = try await connect()
    if let socket {
      opened.close()
      return socket
    }
    socket = opened
    Task { await read(opened) }
    return opened
  }

  func read(_ s: any AttachSocket) async {
    while true {
      let message: AttachMessage
      do { message = try await s.receive() } catch { break }
      switch message {
      case .text:
        // bosso's only text frame says the machine's daemon is offline; it closes next.
        settleAll("Daemon offline.")
      case .binary(let data):
        receive(data)
      }
    }
    guard socket == nil || socket === s else { return }
    socket = nil
    switch s.closeCode {
    case 4005: refusal = "File attachments need a newer boss on this machine."
    case 4004: refusal = "This machine keeps its content local, so files cannot be attached."
    case 4003: refusal = "This chat is no longer available."
    default: break
    }
    settleAll(refusal ?? "Connection closed before the upload finished.")
  }

  func receive(_ data: Data) {
    switch AttachFrame.decode(data) {
    case .ack(let id, let seq, let bytes):
      // An ack can only trail what went out, so a peer cannot open the window past it.
      guard var t = transfers[id], seq < t.sentChunks else { return }
      t.ackedChunks = max(t.ackedChunks, seq + 1)
      t.ackedBytes = min(t.sentBytes, max(t.ackedBytes, bytes))
      t.progress(t.size == 0 ? 1 : Double(t.ackedBytes) / Double(t.size))
      transfers[id] = t
      wake(id)
    case .result(let id, let ok, let message):
      guard transfers[id]?.result == nil else { return }
      transfers[id]?.result = ok ? .uploaded(id: id) : .failed(message.isEmpty ? "The upload failed." : message)
      wake(id)
    default: break
    }
  }

  func settleAll(_ message: String) {
    for id in transfers.keys where transfers[id]?.result == nil {
      transfers[id]?.result = .failed(message)
      wake(id)
    }
  }

  func abandon(_ id: String, _ s: any AttachSocket, _ why: String) async -> UploadResult {
    if let done = transfers[id]?.result { return done }
    try? await s.send(AttachFrame.cancel(id: id, reason: why))
    return .failed(why)
  }

  func wake(_ id: String) {
    let waiting = transfers[id]?.waiters ?? []
    transfers[id]?.waiters = []
    for w in waiting { w.continuation.resume(returning: true) }
  }

  /// Waits for an ack or result on the upload, or for the upload's task to be cancelled; false
  /// when the stall timeout passed first.
  func nextEvent(_ id: String) async -> Bool {
    guard transfers[id] != nil, !Task.isCancelled else { return true }
    return await withTaskCancellationHandler {
      await withCheckedContinuation { c in
        let waiter = Waiter(c)
        transfers[id]?.waiters.append(waiter)
        let timeout = stallTimeout
        Task { [weak self] in
          try? await Task.sleep(for: timeout)
          await self?.expire(id, waiter)
        }
      }
    } onCancel: {
      Task { [weak self] in await self?.wake(id) }
    }
  }

  func expire(_ id: String, _ waiter: Waiter) {
    guard let at = transfers[id]?.waiters.firstIndex(where: { $0 === waiter }) else { return }
    transfers[id]?.waiters.remove(at: at)
    waiter.continuation.resume(returning: false)
  }
}
