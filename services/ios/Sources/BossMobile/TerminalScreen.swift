import BossApp
import BossClient
import BossCore
import Sharing
import SwiftTerm
import SwiftUI

/// A chat's terminal, streamed through Bossanova Cloud: SwiftTerm draws what arrives, and what is
/// typed and the terminal's size go back. Its key row over the keyboard has Esc, Tab, Ctrl and the
/// arrows.
struct TerminalScreen: View {
  let session: Session
  let model: AppModel
  let chat: Chat?
  /// Why the session's chats could not be read.
  var error: (any Error)?

  var body: some View {
    let backend = model.router.current
    if !model.capabilities.contains(.machineContent) {
      NotVerifiedNote(model: model, session: session)
    } else if let chat {
      if let first = backend.terminalChannel(sessionID: session.id, chatID: chat.id, daemonID: session.daemonID) {
        LiveTerminal(model: model, session: session, open: { backend.terminalChannel(sessionID: session.id, chatID: chat.id, daemonID: session.daemonID) ?? first })
          .id(chat.id)
      } else {
        EmptyNote(title: "Terminal", message: "This chat’s terminal can’t be reached from here.", icon: .terminal)
      }
    } else if let error {
      LoadFailure(title: "The chats couldn’t be loaded", error: error, model: model)
    } else {
      EmptyNote(title: "No chats yet", message: "Start a chat to open its terminal.", icon: .terminal)
    }
  }
}

private struct LiveTerminal: View {
  let model: AppModel
  let session: Session
  /// Opens a fresh stream: the first, and again on Reconnect.
  let open: () -> any ChatTerminalChannel
  @State private var channel: (any ChatTerminalChannel)?
  @State private var phase = Phase.connecting
  @State private var attempt = 0
  @SharedReader(.machines) private var machines

  var isEnded: Bool { if case .ended = phase { true } else { false } }
  /// The computer, when this iPhone has not confirmed it, which is why the terminal ended.
  var untrusted: DeviceList.Device? { isEnded ? model.devices?.untrusted(session.daemonID) : nil }

  enum Phase: Equatable {
    case connecting, live, reconnecting, offline
    case ended(String)
  }

  var body: some View {
    Group {
      if let channel {
        TerminalHost(channel: channel) { event in
          switch event {
          case .connected: phase = .live
          case .reconnecting: phase = .reconnecting
          case .daemonOffline: phase = .offline
          case .ended(let why): phase = .ended(why)
          case .output, .resync: if phase != .live { phase = .live }
          }
        }
        .id(attempt)
        .padding(.horizontal, Scale.sp6)
      } else {
        Token.bg
      }
    }
    .background(Token.bg.ignoresSafeArea())
    .overlay(alignment: .top) { if untrusted == nil { notice.animation(.snappy, value: phase) } }
    .overlay {
      if let d = untrusted {
        let name = d.quotedName(machines)
        EmptyNote(title: "Check \(name)", message: "Its key changed since this iPhone confirmed it. Check it once to open its terminals.", icon: .key) {
          Button("Check \(name)…") { model.confirmingComputer = d }.buttonStyle(.pillPrimary)
        }
        .background(Token.bg)
      }
    }
    .findsUntrustedComputer(model, when: isEnded)
    .onChange(of: model.devices?.untrusted(session.daemonID)) { old, new in if old != nil, new == nil, isEnded { reconnect() } }
    .onAppear { if channel == nil { channel = open() } }
  }

  @ViewBuilder var notice: some View {
    switch phase {
    case .live: EmptyView()
    case .connecting: capsule { Text("Connecting to the terminal…") }
    case .reconnecting: capsule { Text("Reconnecting…") }
    case .offline: capsule { Text("The machine is offline. Waiting for it to come back…") }
    case .ended(let why):
      capsule {
        Text(why)
        Button("Reconnect", action: reconnect).foregroundStyle(Token.link)
      }
    }
  }

  func reconnect() {
    channel = open()
    phase = .connecting
    attempt += 1
  }

  func capsule<C: View>(@ViewBuilder _ content: () -> C) -> some View {
    HStack(spacing: Scale.sp10) { content() }
      .font(Face.small)
      .foregroundStyle(Palette.body)
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp10)
      .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 24))
      .padding(Scale.sp12)
  }
}

private struct TerminalHost: UIViewRepresentable {
  let channel: any ChatTerminalChannel
  let report: (TerminalEvent) -> Void

  func makeCoordinator() -> RemoteTerminal { RemoteTerminal(channel: channel, report: report) }

  func makeUIView(context: Context) -> TerminalView {
    context.coordinator.start()
    return context.coordinator.terminal
  }

  func updateUIView(_ view: TerminalView, context: Context) {}

  static func dismantleUIView(_ view: TerminalView, coordinator: RemoteTerminal) { coordinator.stop() }
}

@MainActor
private final class RemoteTerminal: NSObject, @preconcurrency TerminalViewDelegate {
  let terminal = ScrollingTerminal(frame: .zero)
  let channel: any ChatTerminalChannel
  let report: (TerminalEvent) -> Void
  var reading: Task<Void, Never>?

  init(channel: any ChatTerminalChannel, report: @escaping (TerminalEvent) -> Void) {
    self.channel = channel
    self.report = report
    super.init()
    terminal.terminalDelegate = self
    terminal.sendsScrolls { bytes in Task { await channel.send(bytes) } }
    terminal.font = UIFont.monospacedSystemFont(ofSize: 11, weight: .regular)
    terminal.nativeBackgroundColor = UIColor(Token.bg)
    terminal.nativeForegroundColor = UIColor(Token.text)
    terminal.caretColor = UIColor(Token.accent)
    terminal.backgroundColor = UIColor(Token.bg)
  }

  func start() {
    let channel = self.channel
    reading = Task { [weak self] in
      for await event in await channel.events() {
        guard let self else { return }
        switch event {
        case .output(let bytes): terminal.feed(byteArray: ArraySlice(bytes))
        case .resync: terminal.getTerminal().resetToInitialState()
        default: break
        }
        report(event)
      }
    }
  }

  func stop() {
    terminal.settle()
    reading?.cancel()
    let channel = self.channel
    Task { await channel.close() }
  }

  func send(source: TerminalView, data: ArraySlice<UInt8>) {
    let bytes = Data(data)
    let channel = self.channel
    Task { await channel.send(bytes) }
  }

  func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
    let channel = self.channel
    Task { await channel.resize(cols: newCols, rows: newRows) }
  }

  /// Output is the agent's, so only web links open, in the browser.
  func requestOpenLink(source: TerminalView, link: String, params: [String: String]) {
    guard let url = URL(string: link), ["http", "https"].contains(url.scheme?.lowercased() ?? "") else { return }
    Platform.open(url)
  }

  func clipboardCopy(source: TerminalView, content: Data) {
    if let text = String(data: content, encoding: .utf8) { Platform.copy(text) }
  }

  func setTerminalTitle(source: TerminalView, title: String) {}
  func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
  func scrolled(source: TerminalView, position: Double) {}
  func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
}
