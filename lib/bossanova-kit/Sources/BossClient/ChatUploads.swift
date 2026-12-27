import BossCore
import Foundation

/// What became of one file sent to a chat's reply box.
public enum UploadResult: Sendable, Equatable {
  /// The daemon holds the file until a send names this id.
  case uploaded(id: String)
  /// Why not, and whether sending the same file again can end differently.
  case failed(String, canRetry: Bool = true)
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
  var closeReason: String? { get }
  func close()
}

extension AttachSocket {
  var closeReason: String? { nil }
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
  var closeReason: String? { task.closeReason.flatMap { String(data: $0, encoding: .utf8) } }
  func close() { task.cancel(with: .normalClosure, reason: nil) }
}

/// A chat's upload channel (useChatAttachments' AttachmentQueue over wsAttach's upload loop): one
/// socket opened on the first upload, at most four chunks unacknowledged per file, and a transfer
/// that hears nothing for a minute abandoned. A socket that closes fails every file still on it;
/// the next upload opens a fresh one, so a machine that refused is asked again. When built with
/// `seal`, every connection generates a fresh lowercase nonce, verifies `attach_context` and the
/// daemon-signed key box, seals each chunk on direction 3, and fails closed on any error.
public actor AttachUploadChannel: ChatUploadChannel {
  private struct ControlTextFrame: Decodable {
    var type: String?
    var attach_id: String?
  }

  private enum OpenError: Error {
    case failed(String, canRetry: Bool = true)
  }

  private static let encryptionFailedMessage =
    "The upload's encryption check failed, so it was stopped."
  private static let keyTimeoutMessage =
    "The encryption key did not arrive in time. Try again."
  /// This device is not approved: the one failure that approving it puts right.
  public static let approvalRequiredMessage =
    "Approve \(ThisDevice.words) under Settings › Security & access to attach files on this computer."
  private static let cloudUnreachableMessage =
    "Could not reach Bossanova Cloud to upload."
  private static let oldDaemonMessage =
    "File attachments need a newer Bossanova on that computer."
  private static let connectionClosedMessage =
    "Connection closed before the upload finished."
  private static let oldDaemonExitReason =
    "upload attach: viewer devices are not supported"
  private static let oldDaemonCloseReason =
    "terminal sealing is not supported on this machine"
  private static let sealUnavailableExitReason =
    "terminal encryption is unavailable on this daemon"
  private static let policyRefusals: Set<String> = [
    "cloud control is read-only on this machine",
    "cloud control is private on this machine",
  ]

  final class Waiter: Sendable {
    let continuation: CheckedContinuation<Bool, Never>
    init(_ c: CheckedContinuation<Bool, Never>) { continuation = c }
  }

  private final class OpenWaiter: Sendable {
    let id: UUID
    let continuation: CheckedContinuation<Result<any AttachSocket, OpenError>, Never>
    init(id: UUID, _ c: CheckedContinuation<Result<any AttachSocket, OpenError>, Never>) {
      self.id = id
      self.continuation = c
    }
  }

  private struct OpenAttempt {
    let id: UUID
    var waiters: [OpenWaiter] = []
    var timeoutTask: Task<Void, Never>?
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

  let connect: @Sendable (String?) async throws -> any AttachSocket
  let stallTimeout: Duration
  let keyTimeout: Duration
  let makeSeal: (@Sendable (_ nonce: String) async throws -> SealedAttach)?
  var socket: (any AttachSocket)?
  var activeSeal: SealedAttach?
  private var lastTeardown: (socketID: ObjectIdentifier, message: String, canRetry: Bool)?
  private var opening: OpenAttempt?
  var isSendingSealed = false
  var sealedSendWaiters: [CheckedContinuation<Void, Never>] = []
  var transfers: [String: Transfer] = [:]

  init(
    stallTimeout: Duration = .seconds(60),
    keyTimeout: Duration = .seconds(15),
    seal: (@Sendable (_ nonce: String) async throws -> SealedAttach)?,
    connect: @escaping @Sendable (String?) async throws -> any AttachSocket
  ) {
    self.stallTimeout = stallTimeout
    self.keyTimeout = keyTimeout
    self.makeSeal = seal
    self.connect = connect
  }

  init(
    stallTimeout: Duration = .seconds(60),
    connect: @escaping @Sendable () async throws -> any AttachSocket
  ) {
    self.init(stallTimeout: stallTimeout, seal: nil) { _ in try await connect() }
  }

  /// The channel to bosso's `/ws/attach` at `orchestrator`, authorised by a fresh upload token.
  public init(orchestrator: URL, token: @escaping @Sendable () async throws -> String) {
    let target = AttachFrame.socketURL(orchestrator)
    self.init { URLSessionAttachSocket(url: target, token: try await token()) }
  }

  /// The sealed upload channel to bosso's `/ws/attach` at `orchestrator`, authorised by a fresh
  /// upload token and per-connection nonce.
  public init(
    orchestrator: URL,
    token: @escaping @Sendable () async throws -> String,
    seal: @escaping @Sendable (_ nonce: String) async throws -> SealedAttach
  ) {
    self.init(seal: seal) { nonce in
      let target = AttachFrame.socketURL(orchestrator, nonce: nonce)
      return URLSessionAttachSocket(url: target, token: try await token())
    }
  }

  public func upload(_ file: URL, progress: @escaping @Sendable (Double) -> Void) async -> UploadResult {
    let name = file.lastPathComponent
    let size = (try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
    if let why = AttachFrame.refusal(name: name, size: size) { return .failed(why, canRetry: false) }
    guard let handle = try? FileHandle(forReadingFrom: file) else { return .failed("The file could not be read.", canRetry: false) }
    defer { try? handle.close() }
    let socket: any AttachSocket
    do {
      socket = try await open()
    } catch let error as OpenError {
      switch error {
      case .failed(let message, let canRetry): return .failed(message, canRetry: canRetry)
      }
    } catch {
      return .failed(Self.cloudUnreachableMessage)
    }

    if makeSeal != nil, self.socket !== socket || activeSeal?.isKeyOpen != true {
      return failure(on: socket) ?? .failed(Self.connectionClosedMessage)
    }

    let id = "u-\(UUID().uuidString.lowercased())"
    let chunkReadBytes =
      makeSeal != nil
      ? AttachFrame.chunkBytes - SealedAttach.sealedChunkOverhead(uploadID: id)
      : AttachFrame.chunkBytes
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
        guard let data = try handle.read(upToCount: chunkReadBytes), !data.isEmpty else {
          return await abandon(id, socket, "The file changed while it was uploading.")
        }
        if makeSeal != nil {
          try await sendSealedChunk(id: id, seq: seq, totalSize: UInt64(size), data: data, on: socket)
          seq += 1
        } else {
          try await socket.send(AttachFrame.chunk(id: id, seq: seq, data))
          seq += 1
          transfers[id]?.sentChunks = seq
          transfers[id]?.sentBytes += UInt64(data.count)
        }
      }
      if transfers[id]?.result == nil { try await socket.send(AttachFrame.finish(id: id)) }
      while transfers[id]?.result == nil {
        if Task.isCancelled { return await abandon(id, socket, "Upload canceled.") }
        if await !nextEvent(id) { return await abandon(id, socket, "The upload stalled.") }
      }
      return transfers[id]?.result ?? .failed("The upload stopped.")
    } catch let error as OpenError {
      if let done = transfers[id]?.result { return done }
      switch error {
      case .failed(let message, let canRetry): return .failed(message, canRetry: canRetry)
      }
    } catch {
      return transfers[id]?.result ?? .failed(Self.connectionClosedMessage)
    }
  }

  /// Why `s` was dropped, when it was the last to be.
  private func failure(on s: any AttachSocket) -> UploadResult? {
    guard let lastTeardown, lastTeardown.socketID == ObjectIdentifier(s) else { return nil }
    return .failed(lastTeardown.message, canRetry: lastTeardown.canRetry)
  }

  public func close() {
    let currentSocket = socket
    socket = nil
    activeSeal = nil
    if let currentSocket {
      lastTeardown = (ObjectIdentifier(currentSocket), "Upload canceled.", true)
    }
    failAllOpenWaiters(message: "Upload canceled.")
    settleAll("Upload canceled.")
    currentSocket?.close()
  }

  func open() async throws -> any AttachSocket {
    guard let makeSeal else {
      if let socket { return socket }
      let opened = try await connect(nil)
      if let socket {
        opened.close()
        return socket
      }
      socket = opened
      Task { await read(opened) }
      return opened
    }
    if let socket, activeSeal?.isKeyOpen == true {
      return socket
    }
    if Task.isCancelled {
      throw OpenError.failed("Upload canceled.")
    }
    let attemptID: UUID
    if let existing = opening {
      attemptID = existing.id
    } else {
      attemptID = UUID()
      opening = OpenAttempt(id: attemptID)
      Task { [weak self] in
        await self?.driveSealedOpen(attemptID: attemptID, makeSeal: makeSeal)
      }
    }
    return try await waitForOpen(attemptID: attemptID)
  }

  private func driveSealedOpen(
    attemptID: UUID,
    makeSeal: @escaping @Sendable (_ nonce: String) async throws -> SealedAttach
  ) async {
    guard opening?.id == attemptID else { return }
    let nonce = UUID().uuidString.lowercased()
    let preparedSeal: SealedAttach
    do {
      preparedSeal = try await makeSeal(nonce)
    } catch let error where EnrolledDeviceCustody.isTransientTransportError(error) {
      failOpen(attemptID: attemptID, message: Self.cloudUnreachableMessage)
      return
    } catch {
      let why = SealedAttachCustodyError(error)
      failOpen(attemptID: attemptID, message: Self.words(for: why), canRetry: why != .daemonRemoved && why != .rosterUpgradeRequired)
      return
    }

    guard opening?.id == attemptID else { return }
    let opened: any AttachSocket
    do {
      opened = try await connect(nonce)
    } catch {
      let why = SealedAttachCustodyError(error)
      failOpen(attemptID: attemptID, message: why.refusesToken ? Self.words(for: why) : Self.cloudUnreachableMessage)
      return
    }

    guard opening?.id == attemptID else {
      opened.close()
      return
    }
    socket = opened
    activeSeal = preparedSeal
    let timeout = keyTimeout
    opening?.timeoutTask = Task { [weak self] in
      try? await Task.sleep(for: timeout)
      guard !Task.isCancelled else { return }
      await self?.expireKeyWait(attemptID: attemptID, socket: opened)
    }
    Task { await read(opened) }
  }

  private static func words(for why: SealedAttachCustodyError) -> String {
    why == .deviceNotApproved ? approvalRequiredMessage : why.localizedDescription
  }

  private func waitForOpen(attemptID: UUID) async throws -> any AttachSocket {
    let waiterID = UUID()
    let result: Result<any AttachSocket, OpenError> = await withTaskCancellationHandler {
      await withCheckedContinuation { continuation in
        if Task.isCancelled {
          continuation.resume(returning: .failure(.failed("Upload canceled.")))
          return
        }
        guard opening?.id == attemptID else {
          if let socket, activeSeal?.isKeyOpen == true {
            continuation.resume(returning: .success(socket))
          } else {
            continuation.resume(returning: .failure(.failed(Self.connectionClosedMessage)))
          }
          return
        }
        opening?.waiters.append(OpenWaiter(id: waiterID, continuation))
      }
    } onCancel: {
      Task { [weak self] in await self?.cancelOpenWaiter(attemptID: attemptID, waiterID: waiterID) }
    }
    return try result.get()
  }

  private func cancelOpenWaiter(attemptID: UUID, waiterID: UUID) {
    guard opening?.id == attemptID,
      let index = opening?.waiters.firstIndex(where: { $0.id == waiterID })
    else { return }
    let waiter = opening!.waiters.remove(at: index)
    waiter.continuation.resume(returning: .failure(.failed("Upload canceled.")))
  }

  private func expireKeyWait(attemptID: UUID, socket s: any AttachSocket) {
    guard opening?.id == attemptID, socket === s, activeSeal?.isKeyOpen != true else { return }
    teardownSocket(s, message: Self.keyTimeoutMessage)
  }

  private func succeedOpen(socket s: any AttachSocket) {
    guard let attempt = opening else { return }
    opening = nil
    attempt.timeoutTask?.cancel()
    for waiter in attempt.waiters {
      waiter.continuation.resume(returning: .success(s))
    }
  }

  private func failOpen(attemptID: UUID, message: String, canRetry: Bool = true) {
    guard opening?.id == attemptID else { return }
    failAllOpenWaiters(message: message, canRetry: canRetry)
  }

  private func failAllOpenWaiters(message: String, canRetry: Bool = true) {
    guard let attempt = opening else { return }
    opening = nil
    attempt.timeoutTask?.cancel()
    for waiter in attempt.waiters {
      waiter.continuation.resume(returning: .failure(.failed(message, canRetry: canRetry)))
    }
  }

  private func teardownSocket(_ s: any AttachSocket, message: String) {
    if socket === s {
      socket = nil
      activeSeal = nil
      lastTeardown = (ObjectIdentifier(s), message, true)
    }
    failAllOpenWaiters(message: message)
    settleAll(message)
    s.close()
  }

  private func sendSealedChunk(
    id: String,
    seq: UInt64,
    totalSize: UInt64,
    data: Data,
    on targetSocket: any AttachSocket
  ) async throws {
    if isSendingSealed {
      await withCheckedContinuation { continuation in
        sealedSendWaiters.append(continuation)
      }
    } else {
      isSendingSealed = true
    }
    defer {
      if sealedSendWaiters.isEmpty {
        isSendingSealed = false
      } else {
        sealedSendWaiters.removeFirst().resume()
      }
    }
    if transfers[id]?.result != nil { return }
    guard socket === targetSocket, var seal = activeSeal, seal.isKeyOpen else {
      throw OpenError.failed(Self.encryptionFailedMessage)
    }
    let sealed: Data
    do {
      sealed = try seal.sealUpload(uploadID: id, seq: seq, totalSize: totalSize, bytes: data)
    } catch {
      activeSeal = seal
      teardownSocket(targetSocket, message: Self.encryptionFailedMessage)
      throw OpenError.failed(Self.encryptionFailedMessage)
    }
    activeSeal = seal
    transfers[id]?.sentChunks = seq + 1
    transfers[id]?.sentBytes += UInt64(data.count)
    try await targetSocket.send(AttachFrame.chunk(id: id, seq: seq, sealed))
  }

  func read(_ s: any AttachSocket) async {
    while true {
      let message: AttachMessage
      do { message = try await s.receive() } catch { break }
      guard socket === s else { return }
      if makeSeal != nil {
        if !handleSealed(message, on: s) { return }
        continue
      }
      switch message {
      case .text:
        // bosso's only text frame says the machine's daemon is offline; it closes next.
        settleAll("Computer offline.")
      case .binary(let data):
        receive(data)
      }
    }
    guard socket === s else { return }
    let hadContext = activeSeal?.hasContext ?? false
    socket = nil
    activeSeal = nil
    let message =
      switch s.closeCode {
      case 4005: Self.oldDaemonMessage
      case 4004: "This computer keeps its content local, so files cannot be attached."
      case 4003: "This chat is no longer available."
      case 1011 where makeSeal != nil && !hadContext && s.closeReason == Self.oldDaemonCloseReason: Self.oldDaemonMessage
      default: Self.connectionClosedMessage
      }
    let canRetry = s.closeCode != 4003
    lastTeardown = (ObjectIdentifier(s), message, canRetry)
    failAllOpenWaiters(message: message, canRetry: canRetry)
    settleAll(message, canRetry: canRetry)
  }

  private func handleSealed(_ message: AttachMessage, on s: any AttachSocket) -> Bool {
    guard var seal = activeSeal else {
      teardownSocket(s, message: Self.encryptionFailedMessage)
      return false
    }
    switch message {
    case .text(let text):
      guard let frame = try? JSONDecoder().decode(ControlTextFrame.self, from: Data(text.utf8)) else {
        teardownSocket(s, message: Self.encryptionFailedMessage)
        return false
      }
      if frame.type == "attach_context" {
        guard let attachID = frame.attach_id else {
          teardownSocket(s, message: Self.encryptionFailedMessage)
          return false
        }
        do {
          try seal.context(attachID: attachID)
        } catch {
          teardownSocket(s, message: Self.encryptionFailedMessage)
          return false
        }
        activeSeal = seal
        return true
      }
      teardownSocket(s, message: "Computer offline.")
      return false
    case .binary(let data):
      guard let header = AttachFrame.header(data) else {
        teardownSocket(s, message: Self.encryptionFailedMessage)
        return false
      }
      let wasKeyOpen = seal.isKeyOpen
      do {
        _ = try seal.receive(kind: header.kind, payload: header.payload)
      } catch {
        teardownSocket(s, message: Self.encryptionFailedMessage)
        return false
      }
      activeSeal = seal
      if !wasKeyOpen && seal.isKeyOpen {
        succeedOpen(socket: s)
      }
      if header.kind == AttachFrame.Kind.sealedKey.rawValue
        || header.kind == AttachFrame.Kind.sealedData.rawValue
      {
        return true
      }
      switch AttachFrame.decode(data) {
      case .ack, .result:
        receive(data)
      case .exit(let reason):
        return handleSealedExit(reason, on: s)
      default:
        break
      }
      return true
    }
  }

  private func handleSealedExit(_ reason: String, on s: any AttachSocket) -> Bool {
    if reason == Self.oldDaemonExitReason {
      teardownSocket(s, message: Self.oldDaemonMessage)
    } else if UnknownDeviceRefusal.reasons.contains(reason) {
      teardownSocket(s, message: UnknownDeviceRefusal.message)
    } else if Self.policyRefusals.contains(reason) {
      teardownSocket(s, message: reason)
    } else if reason == Self.sealUnavailableExitReason {
      teardownSocket(s, message: Self.encryptionFailedMessage)
    } else {
      teardownSocket(s, message: Self.connectionClosedMessage)
    }
    return false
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

  func settleAll(_ message: String, canRetry: Bool = true) {
    for id in transfers.keys where transfers[id]?.result == nil {
      transfers[id]?.result = .failed(message, canRetry: canRetry)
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
