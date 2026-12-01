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
          ResizeHandle(width: $detailsWidth, range: .details, column: .trailing, label: "Resize the details panel")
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
      if let s = session {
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
/// list, the repository and pull request, and the title, which a double-click renames; then the
/// pinned actions, the current view and the details panel showing as on, Merge, and More.
struct SessionHeader: View {
  let session: Session
  @Bindable var model: AppModel
  @State var isMoreShown = false

  var body: some View {
    if model.windowLayout == .compact { compact } else { wide }
  }

  var wide: some View {
    FrameHeader {
      SidebarToggle(model: model)
      CrumbRoot(title: "Sessions") { model.selectedSessionID = nil }
        .help("Back to the sessions")
      CrumbSeparator()
      IDValue(value: session.reference, usesSurroundingFont: true).fixedSize()
      CrumbSeparator()
      title
      Spacer(minLength: Scale.sp12)
      tools
    }
  }

  /// A one-pane window's header, as the web's phone header (SessionPhone): back to the list, the
  /// title over its reference, then More, which holds every action. Nothing in it keeps its width,
  /// so the pane never grows past the window.
  var compact: some View {
    HStack(spacing: Scale.sp8) {
      Button { model.selectedSessionID = nil } label: { Label("Back to the sessions", web: .left) }
        .roundItem()
        .help("Back to the sessions")
      VStack(alignment: .leading, spacing: 0) {
        Text(session.displayTitle).font(.system(size: Scale.fsRegular, weight: .medium)).foregroundStyle(Palette.title)
        Text(session.reference).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
      }
      .lineLimit(1)
      .truncationMode(.tail)
      .frame(maxWidth: .infinity, alignment: .leading)
      more
    }
    // Clear of the window's close, minimise and zoom buttons.
    .padding(.leading, Metrics.trafficLightsWidth)
    .padding(.trailing, Scale.sp8)
    .frame(height: Scale.hBar + Scale.sp8)
    .overlay(alignment: .bottom) { Rectangle().fill(Token.borderPanel).frame(height: 1) }
  }

  var more: some View {
    Button { isMoreShown.toggle() } label: { Label("More actions", web: .more) }
      .roundItem()
      .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(isMoreShown ? Palette.selection : .clear))
      .help("More actions")
      .tokenPopover(isPresented: $isMoreShown, arrowEdge: .bottom) {
        SessionMoreMenu(session: session, model: model) { isMoreShown = false }
      }
      // Labels… from the menu opens the label picker where the menu hung.
      .background {
        Color.clear.tokenPopover(
          isPresented: Binding(
            get: { model.labelPickerSessionID == session.id && !isMoreShown },
            set: { if !$0 { model.labelPickerSessionID = nil } }),
          arrowEdge: .bottom
        ) { LabelPickerView(session: session, model: model) }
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
      Text(session.displayTitle)
        .lineLimit(1)
        .truncationMode(.tail)
        .onTapGesture(count: 2) { model.renamingSessionID = session.id }
        .help(session.displayTitle)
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
      more
    }
  }

  /// Whether a pinned view or toggle is the one showing, as the web marks its round buttons.
  func isOn(_ action: SessionAction) -> Bool {
    switch action {
    case .proof: model.detailTab == .proof
    case .chat: model.detailTab == .chats
    case .terminal: model.detailTab == .terminal
    case .details: model.isDetailsShown
    default: false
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

  init(session: Session, model: AppModel, close: @escaping () -> Void) {
    self.session = session
    self.model = model
    self.close = close
    _chats = SharedReader(.chats(session.id))
  }

  var actions: [SessionAction] { SessionAction.allCases.filter { model.applies($0, to: session) } }

  /// The chat on screen, whose actions the menu offers: on Chats or Terminal only.
  var shownChat: Chat? {
    guard model.detailTab != .proof else { return nil }
    return chats.chats.first { $0.id == model.selectedChatID } ?? chats.defaultChat
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      ForEach(actions.filter { $0.kind != .act }) { row($0) }
      separator
      ForEach(actions.filter { $0.kind == .act && $0 != .archive }) { row($0) }
      if session.prNumber != nil {
        MenuRow(icon: .check, title: "Verify again") { run { model.verifyAgain(session) } }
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
    MenuRow(icon: .pencil, title: "Rename chat") {
      run {
        model.selectedChatID = chat.id
        model.renamingChatID = chat.id
      }
    }
    if model.capabilities.contains(.stopChats), chat.status == .working {
      MenuRow(icon: .stop, title: "Stop agent…") { run { model.askStopChat(session, chat) } }
    }
    MenuRow(icon: .trash, title: "Delete chat…") { run { model.askDeleteChat(session, chat) } }
  }

  func run(_ body: @escaping () -> Void) {
    close()
    body()
  }

  func row(_ action: SessionAction) -> some View {
    let pinned = model.pinnedActions.contains(action.id)
    return HStack(spacing: 0) {
      MenuRow(icon: action.webIcon(for: session), title: action.label(for: session), isDanger: action == .archive) {
        run { model.perform(action, on: session) }
      }
      PinToggle(isPinned: pinned, label: action.label(for: session)) { model.setPin(action, !pinned) }
    }
  }
}

/// A menu row's pin (`.session-more-pin`): faint until pinned, then filled in the link colour.
struct PinToggle: View {
  let isPinned: Bool
  let label: String
  let toggle: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: toggle) {
      Image(web: .pin, size: Scale.iconMd, filled: isPinned)
        .foregroundStyle(isPinned ? Token.link : Palette.tertiary)
        .frame(width: Scale.hCtlLg, height: Scale.hCtlLg)
        .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isHovered ? Palette.menuHover : .clear))
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .padding(.trailing, Scale.sp6)
    .onHover { isHovered = $0 }
    .help(isPinned ? "Unpin from the header" : "Pin to the header")
    .accessibilityLabel("\(isPinned ? "Unpin" : "Pin") \(label)")
    .accessibilityAddTraits(isPinned ? .isSelected : [])
  }
}

/// A menu row (`.ui-menu-item`): 32 points, 6 in from the menu, its icon and label lit on hover.
struct MenuRow: View {
  let icon: WebIconName
  let title: String
  var isDanger = false
  let action: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp8) {
        Image(web: icon, size: Scale.iconLg).foregroundStyle(isDanger ? Token.red : Palette.secondary)
        Text(title).foregroundStyle(isDanger ? Token.red : isHovered ? Token.text : Palette.body)
        Spacer(minLength: 0)
      }
      .font(.system(size: Scale.fsSmall))
      .lineLimit(1)
      .padding(.horizontal, Scale.sp8)
      .frame(height: Scale.hCtlLg)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isHovered ? Palette.menuHover : .clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .padding(.horizontal, Scale.sp6)
    .onHover { isHovered = $0 }
  }
}

/// Every action that applies to a session, shared by the row's context menu and the header's
/// More actions menu.
struct SessionMenu: View {
  let session: Session
  let model: AppModel

  var body: some View {
    Section {
      ForEach(DetailTab.allCases) { tab in
        Button {
          model.open(sessionID: session.id, tab: tab)
        } label: {
          Label(tab.title, web: tab.icon)
        }
      }
    }
    Section {
      if session.need == .merge || session.need == .review {
        Button("Merge…") { model.askMerge(session) }.disabled(session.prNumber == nil)
      }
      if session.need == .review || session.need == .merge {
        Button("Send back…") { model.sendBackSession = session }
      }
      if session.prNumber != nil {
        Button("Verify again") { model.verifyAgain(session) }
      }
      Button("Resume the run…") { model.askResume(session) }
      if model.capabilities.contains(.snooze) {
        Button("Not now, until it changes") { model.snooze(session) }
      }
      if session.hasServeCommand {
        Button(session.isServeRunning ? "Stop serving" : "Start serving") {
          model.setServing(session, !session.isServeRunning)
        }
      }
      Button("Labels…") { model.labelSession = session }
      Button("History") { model.historySession = session }
      Button("Rename session") {
        model.selectedSessionID = session.id
        model.renamingSessionID = session.id
      }
    }
    Section {
      if let url = session.prLink {
        Button(SessionAction.github.label(for: session)) { NSWorkspace.shared.open(url) }
      }
      if let url = session.trackerLink {
        Button(SessionAction.linear.label(for: session)) { NSWorkspace.shared.open(url) }
      }
      if let link = session.prLink?.absoluteString {
        Button("Copy link") {
          NSPasteboard.general.clearContents()
          NSPasteboard.general.setString(link, forType: .string)
        }
      }
    }
    Section {
      Button("Archive session…", role: .destructive) { model.askArchive(session) }
        .disabled(session.archivePending)
    }
  }
}

/// The published review page itself, in a web view, through a link minted for this viewer.
