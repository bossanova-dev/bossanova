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
  @Environment(\.openWindow) var openWindow
  /// The groups folded to their bands, as the list's fold caret folds them.
  @State var folded: Set<String> = []

  public init(model: AppModel) {
    self.model = model
  }

  /// The list's groups by status, whatever the window groups by, so Needs you comes first: in the
  /// list's ordering, past its idle toggle, unfiltered, as the Dock badge counts.
  static func groups(_ sessions: [Session], model: AppModel) -> [ListGroup] {
    SessionGrouping.listGroups(sessions, grouping: .status, ordering: model.ordering, showIdle: model.showIdle)
  }

  var groups: [ListGroup] { Self.groups(list.sessions, model: model) }

  public var body: some View {
    VStack(spacing: 0) {
      FrameHeader {
        ConnectionLine(isConnected: isConnected, text: statusLine)
        Spacer(minLength: 0)
      }
      content
      foot
    }
    .frame(width: Metrics.menuBarPanelWidth)
    .background(Palette.content)
  }

  var isConnected: Bool { model.daemon?.isRunning ?? ($list.loadError == nil) }

  var statusLine: String {
    if let d = model.daemon, !d.isRunning { return d.detail }
    return $list.loadError == nil ? "Connected to \(machines.first?.hostname ?? "bossd")" : "bossd unreachable"
  }

  @ViewBuilder var content: some View {
    if list.sessions.isEmpty, $list.isLoading || (list.isAwaitingAnswer && $list.loadError == nil) {
      ProgressView().controlSize(.small).frame(maxWidth: .infinity).frame(height: Metrics.menuBarEmptyHeight)
    } else if list.sessions.isEmpty, let error = $list.loadError {
      EmptyState(title: "No sessions could be loaded", message: error.localizedDescription, isDanger: true)
        .frame(height: Metrics.menuBarEmptyHeight)
    } else if list.sessions.isEmpty {
      EmptyState(title: "No sessions are registered", message: "Start one with New session, or run `boss` in a repository.")
        .frame(height: Metrics.menuBarEmptyHeight)
    } else if groups.isEmpty {
      EmptyState(title: "No sessions").frame(height: Metrics.menuBarEmptyHeight)
    } else {
      rows
    }
  }

  /// The groups as the list draws them, scrolling past the panel's height with their bands held
  /// at the top; shorter, the panel shrinks to them.
  var rows: some View {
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
      ForEach(groups.filter { $0.id == SessionGroup.needs.rawValue }.flatMap(\.sessions)) { s in
        AccessibilityRotorEntry(s.displayTitle, id: s.id)
      }
    }
  }

  func section(_ g: ListGroup) -> some View {
    Section {
      ForEach(folded.contains(g.id) ? [] : g.sessions) { s in
        SessionRow(session: s, model: model, isHighlighted: model.selectedSessionID == s.id, isCompact: true)
          .onTapGesture { open(s) }
          .accessibilityAction { open(s) }
      }
    } header: {
      GroupHeader(
        label: g.label, glyph: g.glyph(.status), count: SessionGrouping.groupCount(g, filtered: false),
        isFolded: folded.contains(g.id)) {
        if folded.contains(g.id) { folded.remove(g.id) } else { folded.insert(g.id) }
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
    }
    .padding(Scale.sp12)
    .overlay(alignment: .top) { Rectangle().fill(Token.borderPanel).frame(height: 1) }
  }

  func open(_ s: Session) {
    model.selectedSessionID = s.id
    showMain()
  }

  /// Brings the main window forward, opening it if it was closed. New session's window opens from
  /// it, once it sees the request.
  func showMain() {
    openWindow(id: "main")
    NSApp.activate()
  }
}

/// The connection's state as a line (shared/ui/ConnectionNotice.tsx's words in `--text`): a dot
/// in the status colour, then what the app is connected to, or why it is not.
struct ConnectionLine: View {
  let isConnected: Bool
  let text: String

  var body: some View {
    HStack(spacing: Scale.sp8) {
      Circle().fill(isConnected ? Color.bossSuccess : Color.bossDanger).frame(width: Scale.sp8, height: Scale.sp8)
      Text(text)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.title)
        .lineLimit(2)
    }
    .accessibilityElement(children: .combine)
  }
}
