import BossCore
import Dependencies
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
/// repaints on attach. On the resume signal the connection is replaced at once, and what is typed
/// meanwhile goes out on the new one. A machine that refuses the terminal ends the stream with why. When built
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
    "Approve \(ThisDevice.words) on your Devices page to open this machine's encrypted terminal."
  private static let oldDaemonMessage =
    "This machine's boss is too old to open an encrypted terminal. Update boss on that machine."
  private static let approvalRefusals: Set<String> = [
    "viewer device is not approved on this daemon",
    "cloud terminals are limited to approved devices on this machine",
  ]

  /// How long input typed while the connection is replaced is kept for the new one. Older
  /// keystrokes are not run later against a screen the person has not seen.
  static let heldInputLifetime: Duration = .seconds(10)

  private struct Input: Sendable {
    var order: Int
    var bytes: Data
  }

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
  private let resume: ResumeSignal
  private let clock: any Clock<Duration>
  /// Which connection loop is current; the resume signal starts a new one.
  private var turn = 0
  private var loop: Task<Void, Never>?
  private var resuming: Task<Void, Never>?
  /// Whether the current socket has attached, so input sent now reaches the chat.
  private var isAttached = false
  private var hasAttached = false
  /// Input waiting for the replacement connection; nil while input goes straight out.
  private var held: [Input]?
  private(set) var heldExpiry: Task<Void, Never>?
  private var inputs = 0

  init(
    backoff: @escaping @Sendable (Int) -> Duration = { .seconds(min(30, 1 << min($0, 5))) },
    seal: (@Sendable (_ nonce: String) async throws -> SealedAttach)?,
    connect: @escaping @Sendable (String?) async throws -> any AttachSocket
  ) {
    @Dependency(\.resume) var resume
    @Dependency(\.readClock) var clock
    self.resume = resume
    self.clock = clock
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
    let causes = resume.events()
    resuming = Task { [weak self] in
      for await _ in causes { await self?.reattach() }
    }
    start()
    return stream
  }

  private func start() {
    let turn = turn
    loop = Task { await run(turn) }
  }

  /// Replaces the connection at once: the one held may be on a network that is gone. The stream
  /// does not end, and input typed from now until the new one attaches goes out on it.
  private func reattach() {
    guard !isClosed, continuation != nil else { return }
    if isAttached, held == nil { hold() }
    turn += 1
    loop?.cancel()
    socket?.close()
    socket = nil
    activeSeal = nil
    isAttached = false
    if hasAttached { emit(.reconnecting) }
    start()
  }

  private func hold() {
    held = []
    let clock = clock
    heldExpiry = Task {
      do { try await clock.sleep(for: Self.heldInputLifetime) } catch { return }
      // Cancelled after the sleep ended: this hold is over, and `held` may be a later one's.
      guard !Task.isCancelled else { return }
      held = nil
    }
  }

  /// The new connection has attached: what was typed meanwhile goes out, oldest first.
  private func attached(_ turn: Int) async {
    isAttached = true
    hasAttached = true
    while turn == self.turn, socket != nil, let next = held?.min(by: { $0.order < $1.order }) {
      held?.removeAll { $0.order == next.order }
      await transmit(next, isHeld: true)
    }
    guard turn == self.turn, held?.isEmpty == true else { return }
    held = nil
    heldExpiry?.cancel()
  }

  public func send(_ bytes: Data) async {
    inputs += 1
    let input = Input(order: inputs, bytes: bytes)
    if held != nil {
      held?.append(input)
      return
    }
    await transmit(input, isHeld: false)
  }

  private func transmit(_ input: Input, isHeld: Bool) async {
    let bytes = input.bytes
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
      // A replacement that began while this waited its turn takes the input with the rest.
      if held != nil, !isHeld || !isAttached {
        held?.append(input)
        return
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
    loop?.cancel()
    resuming?.cancel()
    heldExpiry?.cancel()
    held = nil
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

  private func run(_ turn: Int) async {
    var failures = 0
    // A loop the resume signal replaced leaves the channel to its successor.
    var isStale: Bool { isClosed || turn != self.turn }
    while !isStale {
      let nonce: String?
      let preparedSeal: SealedAttach?
      if let makeSeal {
        let freshNonce = UUID().uuidString.lowercased()
        do {
          preparedSeal = try await makeSeal(freshNonce)
        } catch let error as SealedAttachCustodyError
          where error == .daemonNotOnRoster || error == .rosterUpgradeRequired
        {
          if isStale { return }
          return end(error.localizedDescription)
        } catch let error where EnrolledDeviceCustody.isTransientTransportError(error) {
          if isStale { return }
          failures += 1
          emit(.reconnecting)
          try? await clock.sleep(for: backoff(failures))
          continue
        } catch {
          if isStale { return }
          return end(SealedAttachCustodyError.daemonNotTrusted.localizedDescription)
        }
        if isStale { return }
        nonce = freshNonce
      } else {
        nonce = nil
        preparedSeal = nil
      }

      let s: any AttachSocket
      do { s = try await connect(nonce) } catch {
        if isStale { return }
        failures += 1
        emit(.reconnecting)
        try? await clock.sleep(for: backoff(failures))
        continue
      }
      if isStale {
        s.close()
        return
      }
      socket = s
      activeSeal = preparedSeal
      if let size { try? await s.send(AttachFrame.resize(cols: size.cols, rows: size.rows)) }
      var heard = false
      while !isStale, let message = try? await s.receive() {
        if isStale { return }
        if makeSeal != nil {
          if !handleSealed(message, failures: &failures) { return }
          if activeSeal?.isReady == true, !isAttached || held != nil { await attached(turn) }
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
          // Only the chat's own frames show it attached: an offline machine answers in text.
          if !isAttached || held != nil { await attached(turn) }
        }
      }
      if isStale { return }
      let hadContext = activeSeal?.hasContext ?? false
      socket = nil
      activeSeal = nil
      isAttached = false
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
        try? await clock.sleep(for: backoff(failures))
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
