import AppKit
import BossClient
import BossCore
import Sharing
import SwiftTerm
import SwiftUI

/// What draws a terminal. SwiftTerm backs it today; the libghostty spike (BOS-2837) decides
/// whether libghostty replaces it, and only this boundary changes if it does.
@MainActor
protocol TerminalSurface: AnyObject {
  var view: NSView { get }
  func attach(tmuxSession: String)
  func detach()
}

/// A local chat's tmux session, attached the way `boss attach` does.
@MainActor
final class SwiftTermSurface: NSObject, TerminalSurface, LocalProcessTerminalViewDelegate {
  let terminal = LocalProcessTerminalView(frame: .zero)
  var view: NSView { terminal }
  private lazy var scroll = TerminalScroll(terminal) { [weak terminal] in terminal?.send(data: ArraySlice($0)) }

  override init() {
    super.init()
    terminal.processDelegate = self
    terminal.font = NSFont.monospacedSystemFont(ofSize: 12, weight: .regular)
    terminal.nativeBackgroundColor = Palette.terminalBackground
    terminal.nativeForegroundColor = Palette.terminalText
    terminal.caretColor = Palette.terminalCaret
  }

  /// tmux from Homebrew or the system, else the app's own; a GUI app's PATH has neither Homebrew prefix.
  static func tmuxPath() -> String? {
    let own = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/tmux").path
    return ["/opt/homebrew/bin/tmux", "/usr/local/bin/tmux", "/usr/bin/tmux", own].first {
      FileManager.default.isExecutableFile(atPath: $0)
    }
  }

  func attach(tmuxSession: String) {
    guard let tmux = Self.tmuxPath() else {
      terminal.feed(text: "This chat’s terminal needs tmux, which isn’t on this Mac yet. Get it from docs.bossanova.dev/install\r\n")
      return
    }
    var env = ProcessInfo.processInfo.environment
    env["TERM"] = "xterm-256color"
    env.removeValue(forKey: "TMUX")
    terminal.startProcess(
      executable: tmux, args: ["attach-session", "-t", tmuxSession],
      environment: env.map { "\($0.key)=\($0.value)" })
    scroll.start()
  }

  func detach() {
    scroll.stop()
    terminal.terminate()
  }

  nonisolated func sizeChanged(source: LocalProcessTerminalView, newCols: Int, newRows: Int) {}
  nonisolated func setTerminalTitle(source: LocalProcessTerminalView, title: String) {}
  nonisolated func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
  nonisolated func processTerminated(source: TerminalView, exitCode: Int32?) {}
}

struct TerminalHost: NSViewRepresentable {
  let tmuxSession: String

  final class Coordinator {
    var surface: TerminalSurface?
  }

  func makeCoordinator() -> Coordinator { Coordinator() }

  func makeNSView(context: Context) -> NSView {
    let s = SwiftTermSurface()
    context.coordinator.surface = s
    s.attach(tmuxSession: tmuxSession)
    return s.view
  }

  func updateNSView(_ nsView: NSView, context: Context) {}

  static func dismantleNSView(_ nsView: NSView, coordinator: Coordinator) {
    coordinator.surface?.detach()
  }
}

/// A chat's terminal on another machine, through Bossanova Cloud: SwiftTerm draws what the stream
/// sends, and what is typed and the terminal's size go back.
@MainActor
final class RemoteTerminal: NSObject, TerminalViewDelegate {
  let terminal = TerminalView(frame: .zero)
  let channel: any ChatTerminalChannel
  let report: (TerminalEvent) -> Void
  var reading: Task<Void, Never>?
  private(set) lazy var scroll = TerminalScroll(terminal) { [channel] bytes in Task { await channel.send(bytes) } }

  init(channel: any ChatTerminalChannel, report: @escaping (TerminalEvent) -> Void) {
    self.channel = channel
    self.report = report
    super.init()
    terminal.terminalDelegate = self
    terminal.font = NSFont.monospacedSystemFont(ofSize: 12, weight: .regular)
    terminal.nativeBackgroundColor = Palette.terminalBackground
    terminal.nativeForegroundColor = Palette.terminalText
    terminal.caretColor = Palette.terminalCaret
  }

  func start() {
    scroll.start()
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
    scroll.stop()
    reading?.cancel()
    let channel = self.channel
    Task { await channel.close() }
  }

  nonisolated func send(source: TerminalView, data: ArraySlice<UInt8>) {
    let bytes = Data(data)
    Task { await channel.send(bytes) }
  }

  nonisolated func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
    Task { await channel.resize(cols: newCols, rows: newRows) }
  }

  /// Output is the agent's, so only web links open, in the browser.
  nonisolated func requestOpenLink(source: TerminalView, link: String, params: [String: String]) {
    guard let url = URL(string: link), ["http", "https"].contains(url.scheme?.lowercased() ?? "") else { return }
    Task { @MainActor in NSWorkspace.shared.open(url) }
  }

  nonisolated func clipboardCopy(source: TerminalView, content: Data) {
    guard let text = String(data: content, encoding: .utf8) else { return }
    Task { @MainActor in
      NSPasteboard.general.clearContents()
      NSPasteboard.general.setString(text, forType: .string)
    }
  }

  nonisolated func setTerminalTitle(source: TerminalView, title: String) {}
  nonisolated func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
  nonisolated func scrolled(source: TerminalView, position: Double) {}
  nonisolated func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
}

struct RemoteTerminalHost: NSViewRepresentable {
  let channel: any ChatTerminalChannel
  let report: (TerminalEvent) -> Void

  func makeCoordinator() -> RemoteTerminal { RemoteTerminal(channel: channel, report: report) }

  func makeNSView(context: Context) -> TerminalView {
    context.coordinator.start()
    return context.coordinator.terminal
  }

  func updateNSView(_ view: TerminalView, context: Context) {}

  static func dismantleNSView(_ view: TerminalView, coordinator: RemoteTerminal) { coordinator.stop() }
}

/// A chat's terminal through the cloud, with what the stream is doing over it until it shows.
struct RemoteTerminalPane: View {
  /// Opens a fresh stream: the first, and again on Reconnect.
  let open: () -> any ChatTerminalChannel
  @State var channel: (any ChatTerminalChannel)?
  @State var phase = Phase.connecting
  @State var attempt = 0

  enum Phase: Equatable {
    case connecting, live, reconnecting, offline
    case ended(String)
  }

  var body: some View {
    Group {
      if let channel {
        RemoteTerminalHost(channel: channel) { event in
          switch event {
          case .connected: phase = .live
          case .reconnecting: phase = .reconnecting
          case .daemonOffline: phase = .offline
          case .ended(let why): phase = .ended(why)
          case .output, .resync: if phase != .live { phase = .live }
          }
        }
        .id(attempt)
      } else {
        Token.bg
      }
    }
    .overlay(alignment: .top) { banner }
    .onAppear { if channel == nil { channel = open() } }
  }

  @ViewBuilder var banner: some View {
    switch phase {
    case .live: EmptyView()
    case .connecting: notice("Connecting to the terminal…")
    case .reconnecting: notice("Reconnecting…")
    case .offline: notice("The computer is offline. Waiting for it to come back…")
    case .ended(let why):
      HStack(spacing: Scale.sp8) {
        Text(why)
        Button("Reconnect") {
          channel = open()
          phase = .connecting
          attempt += 1
        }
        .linkButton()
      }
      .modifier(Notice())
    }
  }

  func notice(_ text: String) -> some View {
    Text(text).modifier(Notice())
  }

  struct Notice: ViewModifier {
    func body(content: Content) -> some View {
      content
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.body)
        .padding(.horizontal, Scale.sp12)
        .padding(.vertical, Scale.sp6)
        .background(Capsule().fill(Palette.menu))
        .padding(.top, Scale.sp12)
    }
  }
}

/// The selected chat's terminal. A chat on this Mac attaches to its tmux session; one elsewhere
/// streams through Bossanova Cloud.
struct TerminalPane: View {
  let session: Session
  let model: AppModel
  @SharedReader var list: ChatList

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _list = SharedReader(.chats(session.id))
  }

  var chat: Chat? { model.shownChat(in: list, of: session.id) }

  /// The tmux session a stopped chat was woken into, by chat id, until the chat list names it.
  @State var woken: [String: String] = [:]
  @State var wakeError: String?

  var body: some View {
    content.onChange(of: chat?.tmuxSessionName) {
      // Once the chat list names the terminal, a later stop is woken afresh.
      if let chat, chat.tmuxSessionName != nil { woken[chat.id] = nil }
    }
  }

  @ViewBuilder var content: some View {
    if let chat, let tmux = chat.tmuxSessionName ?? woken[chat.id] {
      VStack(spacing: 0) {
        HStack {
          Label(list.labels(sessionTitle: session.title)[chat.id] ?? chat.title, web: .terminal)
          Spacer()
          Text(tmux).font(Typography.mono).foregroundStyle(Palette.secondary)
        }
        .font(Typography.rowSecondary)
        .padding(.horizontal, 12)
        .frame(height: Metrics.listRowHeight)
        Divider()
        TerminalHost(tmuxSession: tmux).id(tmux)
      }
    } else if chat == nil {
      NoChatState(
        why: NoChat(list, isLoading: $list.isLoading, error: $list.loadError), model: model, start: "Start a chat to open its terminal.")
    } else if let chat, let first = model.router.current.terminalChannel(sessionID: session.id, chatID: chat.id, daemonID: session.daemonID) {
      let backend = model.router.current
      RemoteTerminalPane(open: { backend.terminalChannel(sessionID: session.id, chatID: chat.id, daemonID: session.daemonID) ?? first })
        .id(chat.id)
    } else if let chat {
      // A chat on this Mac whose terminal ended, stopped or reaped while idle, is woken before
      // attaching, as the web's chat terminal does.
      Group {
        if let wakeError {
          EmptyState(title: "Terminal", message: wakeError)
        } else {
          EmptyState(title: "Terminal", message: "Starting this chat’s terminal…")
        }
      }
      .task(id: chat.id) { await wake(chat) }
    }
  }

  func wake(_ chat: Chat) async {
    wakeError = nil
    switch await Self.wake(model.router.current, sessionID: session.id, chatID: chat.id) {
    case .attach(let tmux): woken[chat.id] = tmux
    case .elsewhere: wakeError = "This chat runs on another computer, so its terminal can’t be shown here. The Chats tab still works."
    case .failed(let message): wakeError = "This chat’s terminal could not be started: \(message)"
    }
  }

  enum Wake: Equatable {
    case attach(String)
    /// The backend cannot wake a chat here: it runs on another machine.
    case elsewhere
    case failed(String)
  }

  static func wake(_ backend: any BossBackend, sessionID: String, chatID: String) async -> Wake {
    do {
      guard let tmux = try await backend.wakeChat(sessionID: sessionID, chatID: chatID) else { return .elsewhere }
      return .attach(tmux)
    } catch {
      return .failed(error.localizedDescription)
    }
  }
}
