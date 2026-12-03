import AppKit
import BossClient
import BossCore
import Sharing
import SwiftUI
import WebKit

/// The open session: its header, then Chats, Terminal or the review page.
public struct SessionDetailView: View {
  @Bindable var model: AppModel
  let sessionID: String
  @SharedReader var session: Session?
  @AppStorage("detailsWidth") var detailsWidth = ColumnRange.details.initial

  public init(model: AppModel, sessionID: String) {
    self.model = model
    self.sessionID = sessionID
    _session = SharedReader(.session(sessionID))
  }

  /// The top bar across the whole pane, as the web lays it out; below it the view, then the
  /// details panel beside it when shown.
  func content(_ s: Session) -> some View {
    VStack(spacing: 0) {
      SessionHeader(session: s, model: model)
      HStack(spacing: 0) {
        Group {
          switch model.detailTab {
          case .chats: ChatsView(session: s, model: model)
          case .terminal: ChatsView(session: s, model: model)
          case .proof: ProofPane(session: s, model: model)
          }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        if model.isDetailsShown, !model.isDetailsOverReview {
          ResizeHandle(width: $detailsWidth, range: .details, column: .trailing, label: "Resize the details panel", showsLine: false)
          InspectorView(session: s, model: model).frame(width: ColumnRange.details.clamp(detailsWidth))
        }
      }
      // Beside the review page its replies pane takes the panel's place, so Details opens over
      // them, as the web's `.session-props.is-overlay`.
      .overlay(alignment: .trailing) {
        if model.isDetailsShown, model.isDetailsOverReview {
          InspectorView(session: s, model: model)
            .frame(width: ColumnRange.details.clamp(detailsWidth))
            .frame(maxHeight: .infinity)
            .background(Palette.content)
            .shadow(color: Palette.cardShadow, radius: 12, x: -2)
        }
      }
      .onChange(of: s.hasProofPage, initial: true) { _, has in model.openSessionHasProofPage = has }
    }
  }

  public var body: some View {
    Group {
      if let s = session, model.windowLayout == .compact {
        OnePaneSession(session: s, model: model)
          .onChange(of: s.hasProofPage, initial: true) { _, has in model.openSessionHasProofPage = has }
      } else if let s = session {
        content(s)
      } else if let error = $session.loadError {
        EmptyState(title: "Session not found", message: error.localizedDescription)
      } else {
        ProgressView("Loading session").controlSize(.small)
      }
    }
  }
}

/// The open session's top bar, as the web's SessionHeader lays it out: the breadcrumb back to the
/// list, the repository and pull request, which leads to the list of the repository's sessions,
/// and the title, which a double-click or its pencil renames; then the pinned actions, the
/// current view and the details panel showing as on, Merge, and More.
struct SessionHeader: View {
  let session: Session
  @Bindable var model: AppModel

  var body: some View {
    FrameHeader {
      SidebarToggle(model: model)
      CrumbRoot(title: "Sessions") { model.selectedSessionID = nil }
        .help("Back to the sessions")
      CrumbSeparator()
      IDValue(
        value: session.reference, usesSurroundingFont: true,
        action: session.repoOriginURL.isEmpty ? nil : { model.showRepository(of: session) },
        actionHelp: "Show this repository's sessions"
      )
      .fixedSize()
      CrumbSeparator()
      title
      Spacer(minLength: Scale.sp12)
      tools
    }
  }

  @ViewBuilder var title: some View {
    if model.renamingSessionID == session.id {
      RenameField(initial: session.title) { t in
        model.rename(session, to: t)
        model.renamingSessionID = nil
      }
      .font(Typography.crumb)
    } else {
      TitleCrumb(title: session.displayTitle) { model.perform(.rename, on: session) }
    }
  }

  var tools: some View {
    HStack(spacing: 4) {
      // Merge has its own button whenever it applies.
      ForEach(SessionAction.pinned(model.pinnedActions).filter { $0 != .merge && model.applies($0, to: session) }) { action in
        Button {
          model.perform(action, on: session)
        } label: {
          Label(action.label(for: session), web: action.webIcon(for: session))
        }
        .roundItem()
        .foregroundStyle(isOn(action) ? Palette.title : Palette.secondary)
        .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(isOn(action) ? Palette.selection : .clear))
        .overlay(alignment: .topTrailing) {
          if action == .proof, session.lacksProofPage {
            Circle().fill(Color.bossWarning).frame(width: 6, height: 6).offset(x: -4, y: 4)
          }
        }
        .help(action.label(for: session))
        .accessibilityAddTraits(isOn(action) ? .isSelected : [])
      }
      if session.need == .merge || session.need == .review {
        Button { model.askMerge(session) } label: {
          Image(web: .merge, size: Scale.iconMd)
          Text(session.isMerging ? "Merging" : "Merge")
        }
          .primaryButton()
          .disabled(session.isMerging || session.prNumber == nil)
          .keyboardShortcut("m", modifiers: [.command, .shift])
          .fixedSize()
          .padding(.leading, 4)
      }
      SessionMoreButton(session: session, model: model)
    }
  }

  /// Whether a pinned view or toggle is the one showing, as the web marks its round buttons.
  func isOn(_ action: SessionAction) -> Bool {
    switch action {
    case .proof: model.detailTab == .proof
    case .chat: model.detailTab == .chats
    case .terminal: model.detailTab == .terminal
    case .details: model.isDetailsShown
    case .orchestrator: session.isOrchestrator
    default: false
    }
  }
}

/// The open session's title in the breadcrumb, which a double-click renames, then a pencil that
/// renames it too. As IDValue's copy button, the pencil shows under the pointer, and while it has
/// the keyboard.
struct TitleCrumb: View {
  let title: String
  let rename: () -> Void
  @State var isHovered = false
  @FocusState var isPencilFocused: Bool

  var isPencilShown: Bool { isHovered || isPencilFocused }

  var body: some View {
    HStack(spacing: 0) {
      Text(title)
        .lineLimit(1)
        .truncationMode(.tail)
        .onTapGesture(count: 2, perform: rename)
        .help(title)
      Button(action: rename) {
        Image(web: .pencil, size: Scale.iconSm)
          .frame(width: Scale.iconLg, height: Scale.iconLg)
          .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .foregroundStyle(Palette.secondary)
      .padding(.leading, Scale.sp4)
      .focused($isPencilFocused)
      .opacity(isPencilShown ? 1 : 0)
      .help("Rename session")
      .accessibilityLabel("Rename session")
    }
    .animation(.snappy(duration: 0.15), value: isPencilShown)
    .onHover { isHovered = $0 }
  }
}

/// More actions on the open session: ⋯, which holds the menu, and the label picker its Labels…
/// opens where the menu hung.
struct SessionMoreButton: View {
  let session: Session
  @Bindable var model: AppModel
  @State var isMoreShown = false

  var body: some View {
    Button { isMoreShown.toggle() } label: { Label("More actions", web: .more) }
      .roundItem()
      .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(isMoreShown ? Palette.selection : .clear))
      .help("More actions")
      .tokenPopover(isPresented: $isMoreShown, arrowEdge: .bottom) {
        SessionMoreMenu(session: session, model: model) { isMoreShown = false }
      }
      .background {
        Color.clear.tokenPopover(
          isPresented: Binding(
            get: { model.labelPickerSessionID == session.id && !isMoreShown },
            set: { if !$0 { model.labelPickerSessionID = nil } }),
          arrowEdge: .bottom
        ) { LabelPickerView(session: session, model: model) }
      }
  }
}

/// ⋯ on the open session, as the web's (SessionHeader.tsx MoreMenu): the views and the details
/// toggle, then the actions, then the shown chat's own, then Archive, each part under a divider.
/// Every session action has a pin beside it that puts it in the header or takes it out.
struct SessionMoreMenu: View {
  let session: Session
  let model: AppModel
  let close: () -> Void
  @SharedReader var chats: ChatList
  @State var isLabelsShown = false
  @State var labelsHover: Task<Void, Never>?

  init(session: Session, model: AppModel, close: @escaping () -> Void) {
    self.session = session
    self.model = model
    self.close = close
    _chats = SharedReader(.chats(session.id))
  }

  var actions: [SessionAction] { SessionAction.allCases.filter { model.applies($0, to: session) } }

  /// In a one-pane window, the screen on show, where Chats and Details go as its buttons do.
  var onePaneScreen: OnePaneScreen? {
    model.windowLayout == .compact ? model.onePaneScreen(session, chats: chats.chats) : nil
  }

  /// The chat on screen, whose actions the menu offers: on Chats or Terminal only.
  var shownChat: Chat? {
    switch onePaneScreen {
    case .chat(let id?), .terminal(let id?): return chats.chats.first { $0.id == id }
    case .some: return nil
    case nil:
      guard model.detailTab != .proof else { return nil }
      return chats.chats.first { $0.id == model.selectedChatID } ?? chats.defaultChat
    }
  }

  /// Runs an action; in a one-pane window Chats and Details switch the screen, as on a phone.
  func perform(_ action: SessionAction) {
    switch (onePaneScreen, action) {
    case (let screen?, .chat): model.go(screen.chats(chats.chats))
    case (.some, .details): model.go(.details)
    default: model.perform(action, on: session)
    }
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      ForEach(actions.filter { $0.kind != .act }) { row($0) }
      separator
      ForEach(actions.filter { $0.kind == .act && $0 != .archive }) { row($0) }
      if session.prNumber != nil {
        MenuRow(icon: .check, title: "Verify again", key: AppModel.verifyAgainKey, reservesPin: true, hovered: hovering) {
          run { model.verifyAgain(session) }
        }
      }
      if let chat = shownChat { chatSection(chat) }
      if actions.contains(.archive) {
        separator
        row(.archive)
      }
    }
    .padding(.vertical, Scale.sp6)
    .frame(width: 288)
  }

  /// `.ui-menu-sep`: a line across the whole menu in the menu's separator colour.
  var separator: some View {
    Rectangle().fill(Token.menuSep).frame(height: 1).padding(.top, Scale.sp6).padding(.bottom, Scale.sp5)
  }

  @ViewBuilder func chatSection(_ chat: Chat) -> some View {
    separator
    Text("Chat “\(chats.labels(sessionTitle: session.title)[chat.id] ?? chat.title)”")
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.secondary)
      .lineLimit(1)
      .padding(.horizontal, Scale.sp14)
      .padding(.top, Scale.sp6)
      .padding(.bottom, Scale.sp2)
    MenuRow(icon: .pencil, title: "Rename chat", hovered: { _ in hovering(false) }) {
      run {
        model.selectedChatID = chat.id
        model.renamingChatID = chat.id
      }
    }
    if model.capabilities.contains(.stopChats), chat.status == .working {
      MenuRow(icon: .stop, title: "Stop agent…", hovered: { _ in hovering(false) }) { run { model.askStopChat(session, chat) } }
    }
    MenuRow(icon: .trash, title: "Delete chat…", hovered: { _ in hovering(false) }) { run { model.askDeleteChat(session, chat) } }
  }

  func run(_ body: @escaping () -> Void) {
    close()
    body()
  }

  func row(_ action: SessionAction) -> some View {
    let pinned = model.pinnedActions.contains(action.id)
    let menuRow = MenuRow(
      icon: action.webIcon(for: session), title: action.label(for: session), key: action.key, isDanger: action == .archive,
      pin: PinToggle(isPinned: pinned, label: action.label(for: session)) { model.setPin(action, !pinned) },
      hovered: { hovering($0 && action == .labels) }
    ) {
      if action == .labels { isLabelsShown = true } else { run { perform(action) } }
    }
    return Group {
      if action == .labels {
        // Labels… flies out beside the menu, which stays open, as a submenu does.
        menuRow.tokenPopover(isPresented: $isLabelsShown, arrowEdge: .trailing) {
          LabelPickerView(session: session, model: model).onHover { if $0 { labelsHover?.cancel() } }
        }
      } else {
        menuRow
      }
    }
  }

  /// A pointer on Labels… opens its flyout at once, and on another row closes it after a moment,
  /// so a pointer crossing rows on its way to the flyout does not shut it, as the web's submenus.
  func hovering(_ onLabels: Bool) {
    labelsHover?.cancel()
    guard onLabels != isLabelsShown else { return }
    if onLabels {
      isLabelsShown = true
      return
    }
    labelsHover = Task {
      try? await Task.sleep(for: .milliseconds(150))
      if !Task.isCancelled { isLabelsShown = false }
    }
  }
}

/// A menu row's pin (`.session-more-pin`): faint until pinned, then filled in the link colour. It
/// sits inside its row's highlight, so it brightens rather than drawing a highlight of its own.
struct PinToggle: View {
  let isPinned: Bool
  let label: String
  let toggle: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: toggle) {
      Image(web: .pin, size: Scale.iconMd, filled: isPinned)
        .foregroundStyle(isPinned ? Token.link : isHovered ? Token.text : Palette.tertiary)
        .frame(width: Scale.hCtlLg, height: Scale.hCtlLg)
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .help(isPinned ? "Unpin from the header" : "Pin to the header")
    .accessibilityLabel("\(isPinned ? "Unpin" : "Pin") \(label)")
    .accessibilityAddTraits(isPinned ? .isSelected : [])
  }
}

/// A menu row (`.ui-menu-item`): 32 points, 6 in from the menu, its icon and label lit on hover,
/// and at its end the key that runs it, where one does, then its pin. The highlight runs under
/// the whole row, pin included.
struct MenuRow: View {
  let icon: WebIconName
  let title: String
  var key: String?
  var isDanger = false
  var pin: PinToggle?
  /// Leaves the pin's room empty on a row that cannot be pinned, so its key lines up.
  var reservesPin = false
  var hovered: ((Bool) -> Void)?
  let action: () -> Void
  @State var isHovered = false

  var body: some View {
    HStack(spacing: 0) {
      Button(action: action) {
        HStack(spacing: Scale.sp8) {
          Image(web: icon, size: Scale.iconLg).foregroundStyle(isDanger ? Token.red : Palette.secondary)
          Text(title).foregroundStyle(isDanger ? Token.red : isHovered ? Token.text : Palette.body)
          Spacer(minLength: 0)
          if let key { KeyChip(key: key) }
        }
        .padding(.leading, Scale.sp8)
        .padding(.trailing, pin == nil && !reservesPin ? Scale.sp8 : Scale.sp4)
        .frame(height: Scale.hCtlLg)
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      if let pin {
        pin
      } else if reservesPin {
        Color.clear.frame(width: Scale.hCtlLg, height: Scale.hCtlLg)
      }
    }
    .font(.system(size: Scale.fsSmall))
    .lineLimit(1)
    .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isHovered ? Palette.menuHover : .clear))
    .padding(.horizontal, Scale.sp6)
    .onHover { isOn in
      isHovered = isOn
      hovered?(isOn)
    }
  }
}

/// Every action that applies to a session, as a row's context menu in the list, the board and the
/// menu bar panel.
struct SessionMenu: View {
  let session: Session
  let model: AppModel
  /// Brings forward the window the menu's choices show in. The window's own rows are in it; the
  /// menu bar panel's pass the way to it.
  var present: @MainActor () -> Void = {}

  /// One menu item: what it says, and what choosing it does.
  struct Item: Identifiable {
    let title: String
    var icon: WebIconName?
    var role: ButtonRole?
    var isDisabled = false
    let run: @MainActor () -> Void
    var id: String { title }
  }

  /// The items in their sections, as the menu draws them: the views, the session's actions, its
  /// links, then Archive.
  var sections: [[Item]] {
    let s = session
    let m = model
    // A choice that opens a view, sheet or dialog shows it in the main window.
    func shown(
      _ title: String, icon: WebIconName? = nil, role: ButtonRole? = nil, disabled: Bool = false,
      _ act: @escaping @MainActor () -> Void
    ) -> Item {
      Item(title: title, icon: icon, role: role, isDisabled: disabled) {
        act()
        present()
      }
    }
    let views = DetailTab.allCases.map { tab in shown(tab.title, icon: tab.icon) { m.open(sessionID: s.id, tab: tab) } }
    var actions: [Item] = []
    if s.need == .merge || s.need == .review {
      actions.append(shown("Merge…", disabled: s.prNumber == nil) { m.askMerge(s) })
      actions.append(shown("Send back…") { m.sendBackSession = s })
    }
    if s.prNumber != nil { actions.append(Item(title: "Verify again") { m.verifyAgain(s) }) }
    actions.append(shown("Resume the run…") { m.askResume(s) })
    if m.capabilities.contains(.snooze) { actions.append(Item(title: "Not now, until it changes") { m.snooze(s) }) }
    if s.hasServeCommand {
      actions.append(Item(title: s.isServeRunning ? "Stop serving" : "Start serving") { m.setServing(s, !s.isServeRunning) })
    }
    actions += [
      shown("Labels…") { m.labelSession = s },
      Item(title: SessionAction.orchestrator.label(for: s)) { m.setOrchestrator(s, !s.isOrchestrator) },
      shown("History") { m.historySession = s },
      shown("Rename session") {
        m.selectedSessionID = s.id
        m.renamingSessionID = s.id
      },
    ]
    var links: [Item] = []
    if let url = s.prLink { links.append(Item(title: SessionAction.github.label(for: s)) { NSWorkspace.shared.open(url) }) }
    if let url = s.trackerLink { links.append(Item(title: SessionAction.linear.label(for: s)) { NSWorkspace.shared.open(url) }) }
    if let link = s.prLink?.absoluteString {
      links.append(Item(title: "Copy link") {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(link, forType: .string)
      })
    }
    let archive = shown("Archive session…", role: .destructive, disabled: s.archivePending) { m.askArchive(s) }
    return [views, actions, links, [archive]]
  }

  var body: some View {
    ForEach(Array(sections.enumerated()), id: \.offset) { _, items in
      Section {
        ForEach(items) { item in
          Button(role: item.role, action: item.run) {
            if let icon = item.icon { Label(item.title, web: icon) } else { Text(item.title) }
          }
          .disabled(item.isDisabled)
        }
      }
    }
  }
}

/// The published review page itself, in a web view, through a link minted for this viewer.
