import AppKit
import BossCore
import Sharing
import SwiftUI

/// The menu bar's panel: the session list in small, on the app's ground. The connection in a top
/// bar, the list's group bands and rows under it, and New session and Open Bossanova at the foot.
public struct MenuBarContent: View {
  let model: AppModel
  @SharedReader(.sessions) var list
  @SharedReader(.machines) var machines
  @SharedReader(.offlineMachines) var offlineMachines
  @Environment(\.openWindow) var openWindow
  /// The groups folded to their bands, as the list's fold caret folds them.
  @State var folded: Set<String> = []
  @State var panel: MenuBarPanel
  @FocusState var isFocused: Bool

  public init(model: AppModel) {
    self.init(model: model, panel: MenuBarPanel(model: model))
  }

  init(model: AppModel, panel: MenuBarPanel) {
    self.model = model
    _panel = State(initialValue: panel)
  }

  /// The list's groups by status, whatever the window groups by, so Needs you comes first: in the
  /// list's ordering, idle ones included, unfiltered, as the Dock badge counts.
  static func groups(_ sessions: [Session], model: AppModel) -> [ListGroup] {
    SessionGrouping.listGroups(model.staying(sessions), grouping: .status, ordering: model.ordering)
  }

  var groups: [ListGroup] { Self.groups(list.sessions, model: model) }
  /// The rows on show, in order, for the keys: a folded group's are not.
  var rowsShown: [Session] { groups.filter { !folded.contains($0.id) }.flatMap(\.sessions) }

  public var body: some View {
    VStack(spacing: 0) {
      FrameHeader {
        ConnectionLine(state: connection, text: connection.text(host: machines.first?.hostname ?? "this Mac"))
        Spacer(minLength: 0)
        UpdateReadyLine()
      }
      content
      foot
    }
    .frame(width: Metrics.menuBarPanelWidth)
    .background(Palette.content)
    // Takes the keyboard when the panel opens, so the list's keys reach it.
    .focusable()
    .focusEffectDisabled()
    .focused($isFocused)
    .onKeyPress(phases: .down) { press in
      guard let key = MenuBarPanel.Key(press) else { return .ignored }
      return panel.handle(key, rows: rowsShown) ? .handled : .ignored
    }
    .onAppear {
      panel.showMain = showMain
      panel.close = closePanel
      isFocused = true
    }
  }

  var connection: ConnectionState {
    ConnectionState(
      daemon: model.daemon?.phase, readError: $list.loadError?.localizedDescription, hasRows: !list.sessions.isEmpty)
  }

  @ViewBuilder var content: some View {
    if list.sessions.isEmpty, $list.isLoading || (list.isAwaitingAnswer && $list.loadError == nil) {
      ProgressView().controlSize(.small).frame(maxWidth: .infinity).frame(height: Metrics.menuBarEmptyHeight)
    } else if list.sessions.isEmpty, let error = $list.loadError {
      LoadErrorState(error: error, model: model, isCompact: true)
        .frame(height: Metrics.menuBarEmptyHeight)
    } else if list.sessions.isEmpty {
      // The foot below already offers New session.
      NoSessionsListed(offline: offlineMachines.beside(list.sessions)) { EmptyView() }
        .frame(height: Metrics.menuBarEmptyHeight)
    } else if groups.isEmpty {
      EmptyState(title: "No sessions").frame(height: Metrics.menuBarEmptyHeight)
    } else {
      rows
    }
  }

  /// The groups as the list draws them, scrolling past the panel's height with their bands held
  /// at the top; shorter, the panel shrinks to them. The highlighted row scrolls into view.
  var rows: some View {
    ScrollViewReader { proxy in
      ScrollView {
        LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
          ForEach(groups) { g in section(g) }
        }
        .padding(.vertical, Scale.sp8)
      }
      .scrollIndicators(.automatic)
      .frame(maxHeight: Metrics.menuBarListMaxHeight)
      .fixedSize(horizontal: false, vertical: true)
      .accessibilityRotor("Sessions that need you") {
        ForEach(groups.flatMap(\.sessions).filter { $0.need != nil }) { s in
          AccessibilityRotorEntry(s.displayTitle, id: s.id)
        }
      }
      .onChange(of: panel.highlightedID) {
        if let id = panel.highlightedID { withAnimation(.snappy(duration: 0.12)) { proxy.scrollTo(id) } }
      }
    }
  }

  func section(_ g: ListGroup) -> some View {
    Section {
      ForEach(folded.contains(g.id) ? [] : g.sessions) { s in
        SessionRow(
          session: s, model: model, isHighlighted: panel.shownID == s.id, isCompact: true,
          present: { panel.open(s) })
          .onTapGesture { panel.open(s) }
          .accessibilityAction { panel.open(s) }
          .id(s.id)
          .contextMenu { panel.menu(for: s) }
      }
    } header: {
      GroupHeader(
        label: g.label, glyph: g.glyph(.status), count: SessionGrouping.groupCount(g, filtered: false),
        isFolded: folded.contains(g.id)) {
        if folded.contains(g.id) { folded.remove(g.id) } else { folded.insert(g.id) }
      } trailing: {
      }
      .background(Palette.content)
    }
  }

  /// The panel's actions, as the web's dialogs end: the plain one, then the primary one.
  var foot: some View {
    HStack(spacing: Scale.sp8) {
      Spacer(minLength: 0)
      Button("Open Bossanova") { showMain() }.secondaryButton()
      Button {
        model.isNewSessionShown = true
        showMain()
      } label: {
        Image(web: .plus, size: Scale.iconMd)
        Text("New session")
      }
      .primaryButton()
      .disabled(!model.capabilities.contains(.machineContent))
    }
    .padding(Scale.sp12)
    .overlay(alignment: .top) { Rectangle().fill(Token.borderPanel).frame(height: 1) }
  }

  /// Brings the main window forward, opening it if it was closed. New session's window opens from
  /// it, once it sees the request.
  func showMain() {
    openWindow(id: "main")
    NSApp.activate()
  }

  /// Closes the panel: the window holding it is the key one while its keys arrive.
  func closePanel() {
    NSApp.keyWindow?.close()
  }
}

/// What the panel's keys and rows do, as the session list's (`AppModel.handleListKey` and the web's
/// shared/lib/shortcuts.ts `sessions`): ↑ ↓ j k move a highlight through the rows, ↩ and → open it
/// in the main window as a click does, n and c start a session and ? shows the shortcuts there,
/// and Esc closes the panel. A row's context menu is the list's, for that row's session.
@MainActor
@Observable
final class MenuBarPanel {
  enum Key: Equatable {
    case up, down, open, close
    case character(String)

    init?(_ press: KeyPress) {
      switch press.key {
      case .upArrow: self = .up
      case .downArrow: self = .down
      case .return, .rightArrow: self = .open
      case .escape: self = .close
      default:
        guard press.modifiers.isEmpty || press.modifiers == .shift, !press.characters.isEmpty else { return nil }
        self = .character(press.characters)
      }
    }
  }

  let model: AppModel
  /// The row the keys are on; until they move, the window's open session shows highlighted.
  var highlightedID: String?
  /// Brings the main window forward; the panel's view sets it.
  @ObservationIgnored var showMain: @MainActor () -> Void = {}
  /// Closes the panel; the panel's view sets it.
  @ObservationIgnored var close: @MainActor () -> Void = {}

  init(model: AppModel, highlightedID: String? = nil) {
    self.model = model
    self.highlightedID = highlightedID
  }

  var shownID: String? { highlightedID ?? model.selectedSessionID }

  /// Acts on `key` over `rows`, the rows on show in order; returns whether it did anything.
  func handle(_ key: Key, rows: [Session]) -> Bool {
    switch key {
    case .up, .character("k"): move(.up, in: rows)
    case .down, .character("j"): move(.down, in: rows)
    case .open:
      guard let s = rows.first(where: { $0.id == shownID }) else { return false }
      open(s)
    case .close: close()
    case .character("n"), .character("c"):
      guard model.capabilities.contains(.machineContent) else { return false }
      model.isNewSessionShown = true
      showMain()
    case .character("?"):
      model.isShortcutsShown = true
      showMain()
    case .character: return false
    }
    return true
  }

  func move(_ move: GridMove, in rows: [Session]) {
    if let id = BoardNavigation.step([rows.map(\.id)], from: shownID, move) { highlightedID = id }
  }

  /// Opens `s` in the main window.
  func open(_ s: Session) {
    highlightedID = s.id
    model.selectedSessionID = s.id
    showMain()
  }

  /// The list's context menu for a row, whose choices show in the main window.
  func menu(for s: Session) -> SessionMenu {
    SessionMenu(session: s, model: model) { [weak self] in self?.showMain() }
  }
}

/// The connection's state as a line (shared/ui/ConnectionNotice.tsx's words in `--text`): a dot
/// in the status colour of the web's StatusDot tone (connected, starting or reconnecting, given
/// up), then what the app is connected to, or why it is not.
struct ConnectionLine: View {
  let state: ConnectionState
  let text: String

  var dot: Color {
    switch state.tone {
    case .on: .bossSuccess
    case .warn: .bossWarning
    case .bad: .bossDanger
    }
  }

  var body: some View {
    HStack(spacing: Scale.sp8) {
      Circle().fill(dot).frame(width: Scale.sp8, height: Scale.sp8)
      Text(text)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.title)
        .lineLimit(2)
    }
    .accessibilityElement(children: .combine)
  }
}
