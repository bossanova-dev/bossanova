import Foundation

/// What a chat's terminal stream reports to the view drawing it.
public enum TerminalEvent: Sendable, Equatable {
  /// The stream is (re)connected and its first frame arrived.
  case connected
  case output(Data)
  /// The daemon repaints the whole screen next, so the view clears it.
  case resync
  /// The connection dropped and is being opened again.
  case reconnecting
  case daemonOffline
  /// The terminal ended, or the machine refused it; the stream is over.
  case ended(String)
}

/// A chat's terminal on another machine, through Bossanova Cloud.
public protocol ChatTerminalChannel: Sendable {
  /// Opens the stream; it finishes once the terminal has ended.
  func events() async -> AsyncStream<TerminalEvent>
  func send(_ bytes: Data) async
  func resize(cols: Int, rows: Int) async
  func close() async
}

/// A chat's terminal over bosso's `/ws/attach` (wsAttach.ts's connection manager): typed bytes and
/// size changes go out, output comes back. A dropped connection is reopened with a backoff, with a
/// fresh token when bosso says the old one lapsed, and the last size is sent again; the daemon
/// repaints on attach. A machine that refuses the terminal ends the stream with why. When built
/// with `seal`, every connection generates a fresh lowercase nonce, verifies `attach_context` and
/// the daemon-signed key box, seals terminal I/O on kind 13, and fails closed on any error.
public actor AttachTerminalChannel: ChatTerminalChannel {
  private struct ControlTextFrame: Decodable {
    var type: String?
    var attach_id: String?
  }

  private static let encryptionFailedMessage =
    "The terminal's encryption check failed, so it was closed."
  private static let approvalRequiredMessage =
    "Approve this Mac on your Devices page to open this machine's encrypted terminal."
  private static let oldDaemonMessage =
    "This machine's boss is too old to open an encrypted terminal. Update boss on that machine."
  private static let approvalRefusals: Set<String> = [
    "viewer device is not approved on this daemon",
    "cloud terminals are limited to approved devices on this machine",
  ]

  let connect: @Sendable (String?) async throws -> any AttachSocket
  let backoff: @Sendable (Int) -> Duration
  let makeSeal: (@Sendable (_ nonce: String) async throws -> SealedAttach)?
  var socket: (any AttachSocket)?
  var activeSeal: SealedAttach?
  var isSendingSealed = false
  var sealedSendWaiters: [CheckedContinuation<Void, Never>] = []
  var continuation: AsyncStream<TerminalEvent>.Continuation?
  var size: (cols: Int, rows: Int)?
  var isClosed = false

  init(
    backoff: @escaping @Sendable (Int) -> Duration = { .seconds(min(30, 1 << min($0, 5))) },
    seal: (@Sendable (_ nonce: String) async throws -> SealedAttach)?,
    connect: @escaping @Sendable (String?) async throws -> any AttachSocket
  ) {
    self.backoff = backoff
    self.makeSeal = seal
    self.connect = connect
  }

  init(
    backoff: @escaping @Sendable (Int) -> Duration = { .seconds(min(30, 1 << min($0, 5))) },
    connect: @escaping @Sendable () async throws -> any AttachSocket
  ) {
    self.init(backoff: backoff, seal: nil) { _ in try await connect() }
  }

  /// The channel to bosso at `orchestrator`, authorised by a token minted for each connection.
  public init(orchestrator: URL, token: @escaping @Sendable () async throws -> String) {
    let target = AttachFrame.socketURL(orchestrator)
    self.init { URLSessionAttachSocket(url: target, token: try await token()) }
  }

  /// The sealed channel to bosso at `orchestrator`, authorised by a fresh token and nonce per connection.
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

  public func events() -> AsyncStream<TerminalEvent> {
    let (stream, continuation) = AsyncStream.makeStream(of: TerminalEvent.self)
    self.continuation = continuation
    continuation.onTermination = { [weak self] _ in Task { await self?.close() } }
    Task { await run() }
    return stream
  }

  public func send(_ bytes: Data) async {
    if makeSeal != nil {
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
      guard !isClosed, let activeSocket = socket, var seal = activeSeal else { return }
      let payload: Data?
      do {
        payload = try seal.sealInput(bytes)
      } catch {
        activeSeal = nil
        return end(Self.encryptionFailedMessage)
      }
      activeSeal = seal
      guard let payload else { return }
      try? await activeSocket.send(AttachFrame.sealedData(payload))
      return
    }
    try? await socket?.send(AttachFrame.data(bytes))
  }

  public func resize(cols: Int, rows: Int) async {
    guard cols > 0, rows > 0 else { return }
    size = (cols, rows)
    try? await socket?.send(AttachFrame.resize(cols: cols, rows: rows))
  }

  public func close() {
    isClosed = true
    socket?.close()
    socket = nil
    activeSeal = nil
    continuation?.finish()
    continuation = nil
  }

  func emit(_ event: TerminalEvent) { continuation?.yield(event) }

  func end(_ why: String) {
    emit(.ended(why))
    close()
  }

  func run() async {
    var failures = 0
    while !isClosed {
      let nonce: String?
      let preparedSeal: SealedAttach?
      if let makeSeal {
        let freshNonce = UUID().uuidString.lowercased()
        do {
          preparedSeal = try await makeSeal(freshNonce)
        } catch let error as SealedAttachCustodyError
          where error == .daemonNotOnRoster || error == .rosterUpgradeRequired
        {
          if isClosed { return }
          return end(error.localizedDescription)
        } catch let error where EnrolledDeviceCustody.isTransientTransportError(error) {
          if isClosed { return }
          failures += 1
          emit(.reconnecting)
          try? await Task.sleep(for: backoff(failures))
          continue
        } catch {
          if isClosed { return }
          return end(SealedAttachCustodyError.daemonNotTrusted.localizedDescription)
        }
        if isClosed { return }
        nonce = freshNonce
      } else {
        nonce = nil
        preparedSeal = nil
      }

      let s: any AttachSocket
      do { s = try await connect(nonce) } catch {
        if isClosed { return }
        failures += 1
        emit(.reconnecting)
        try? await Task.sleep(for: backoff(failures))
        continue
      }
      if isClosed {
        s.close()
        return
      }
      socket = s
      activeSeal = preparedSeal
      if let size { try? await s.send(AttachFrame.resize(cols: size.cols, rows: size.rows)) }
      var heard = false
      while !isClosed, let message = try? await s.receive() {
        if isClosed { return }
        if makeSeal != nil {
          if !handleSealed(message, failures: &failures) { return }
          continue
        }
        if !heard {
          heard = true
          failures = 0
          emit(.connected)
        }
        switch message {
        case .text: emit(.daemonOffline)
        case .binary(let data):
          switch AttachFrame.decode(data) {
          case .data(let bytes): emit(.output(bytes))
          case .resync: emit(.resync)
          case .exit(let reason): return end(reason.isEmpty ? "The terminal ended." : Self.sentence(reason))
          default: break
          }
        }
      }
      if isClosed { return }
      let hadContext = activeSeal?.hasContext ?? false
      socket = nil
      activeSeal = nil
      switch s.closeCode {
      case 4004: return end("This machine keeps its terminals private, so they open only from an approved browser or a shell.")
      case 4003: return end("This chat is no longer available.")
      case 4005: return end("This machine's boss is too old to open its terminal here.")
      case 1009: return end("The terminal sent more than the connection allows.")
      case 1011 where makeSeal != nil && !hadContext: return end(Self.oldDaemonMessage)
      case 4001: continue
      default:
        failures += 1
        emit(.reconnecting)
        try? await Task.sleep(for: backoff(failures))
      }
    }
  }

  private func handleSealed(_ message: AttachMessage, failures: inout Int) -> Bool {
    guard var seal = activeSeal else {
      end(Self.encryptionFailedMessage)
      return false
    }
    switch message {
    case .text(let text):
      guard let frame = try? JSONDecoder().decode(ControlTextFrame.self, from: Data(text.utf8)) else {
        end(Self.encryptionFailedMessage)
        return false
      }
      if frame.type == "attach_context" {
        guard let attachID = frame.attach_id else {
          end(Self.encryptionFailedMessage)
          return false
        }
        do {
          try seal.context(attachID: attachID)
        } catch {
          end(Self.encryptionFailedMessage)
          return false
        }
        activeSeal = seal
      } else {
        emit(.daemonOffline)
      }
      return true
    case .binary(let data):
      guard let header = AttachFrame.header(data) else {
        end(Self.encryptionFailedMessage)
        return false
      }
      let wasReady = seal.isReady
      let plaintext: Data?
      do {
        plaintext = try seal.receive(kind: header.kind, payload: header.payload)
      } catch {
        end(Self.encryptionFailedMessage)
        return false
      }
      activeSeal = seal
      if !wasReady && seal.isReady {
        failures = 0
        emit(.connected)
      }
      if let plaintext {
        emit(.output(plaintext))
      } else if header.kind != AttachFrame.Kind.sealedKey.rawValue {
        switch AttachFrame.decode(data) {
        case .resync:
          emit(.resync)
        case .exit(let reason):
          if Self.approvalRefusals.contains(reason) {
            end(Self.approvalRequiredMessage)
          } else {
            end(reason.isEmpty ? "The terminal ended." : Self.sentence(reason))
          }
          return false
        default:
          break
        }
      }
      return true
    }
  }

  /// A daemon reason ("cloud control is read-only; cannot wake chat") as a sentence.
  static func sentence(_ reason: String) -> String {
    let text = reason.trimmingCharacters(in: .whitespaces)
    let capital = text.prefix(1).uppercased() + text.dropFirst()
    return capital.hasSuffix(".") ? capital : capital + "."
  }
}
