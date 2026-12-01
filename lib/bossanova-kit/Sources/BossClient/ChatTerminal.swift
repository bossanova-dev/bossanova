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
/// repaints on attach. A machine that refuses the terminal ends the stream with why.
public actor AttachTerminalChannel: ChatTerminalChannel {
  let connect: @Sendable () async throws -> any AttachSocket
  let backoff: @Sendable (Int) -> Duration
  var socket: (any AttachSocket)?
  var continuation: AsyncStream<TerminalEvent>.Continuation?
  var size: (cols: Int, rows: Int)?
  var isClosed = false

  init(
    backoff: @escaping @Sendable (Int) -> Duration = { .seconds(min(30, 1 << min($0, 5))) },
    connect: @escaping @Sendable () async throws -> any AttachSocket
  ) {
    self.connect = connect
    self.backoff = backoff
  }

  /// The channel to bosso at `orchestrator`, authorised by a token minted for each connection.
  public init(orchestrator: URL, token: @escaping @Sendable () async throws -> String) {
    let target = AttachFrame.socketURL(orchestrator)
    self.init { URLSessionAttachSocket(url: target, token: try await token()) }
  }

  public func events() -> AsyncStream<TerminalEvent> {
    let (stream, continuation) = AsyncStream.makeStream(of: TerminalEvent.self)
    self.continuation = continuation
    continuation.onTermination = { [weak self] _ in Task { await self?.close() } }
    Task { await run() }
    return stream
  }

  public func send(_ bytes: Data) async {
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
      let s: any AttachSocket
      do { s = try await connect() } catch {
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
      if let size { try? await s.send(AttachFrame.resize(cols: size.cols, rows: size.rows)) }
      var heard = false
      while let message = try? await s.receive() {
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
      socket = nil
      switch s.closeCode {
      case 4004: return end("This machine keeps its terminals private, so they open only from an approved browser or a shell.")
      case 4003: return end("This chat is no longer available.")
      case 4005: return end("This machine's boss is too old to open its terminal here.")
      case 1009: return end("The terminal sent more than the connection allows.")
      case 4001: continue
      default:
        failures += 1
        emit(.reconnecting)
        try? await Task.sleep(for: backoff(failures))
      }
    }
  }

  /// A daemon reason ("cloud control is read-only; cannot wake chat") as a sentence.
  static func sentence(_ reason: String) -> String {
    let text = reason.trimmingCharacters(in: .whitespaces)
    let capital = text.prefix(1).uppercased() + text.dropFirst()
    return capital.hasSuffix(".") ? capital : capital + "."
  }
}
