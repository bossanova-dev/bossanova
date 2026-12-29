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
  /// Its merge landed while it was open.
  @State var hasMerged = false

  public init(model: AppModel, sessionID: String) {
    self.model = model
    self.sessionID = sessionID
    _session = SharedReader(.session(sessionID))
  }

  /// The top bar across the whole pane, as the web lays it out; below it the view, then the
  /// details panel beside it when shown.
  func content(_ s: Session) -> some View {
    VStack(spacing: 0) {
      SessionHeader(session: s, model: model, hasMerged: hasMerged)
      HStack(spacing: 0) {
        Group {
          if model.capabilities.contains(.machineContent) {
            switch model.detailTab {
            case .chats: ChatsView(session: s, model: model)
            case .terminal: ChatsView(session: s, model: model)
            case .proof:
              if model.showsReviewPages {
                ProofPane(session: s, model: model)
              } else {
                DeviceNotVerifiedNotice(model: model, session: s)
              }
            }
          } else {
            DeviceNotVerifiedNotice(model: model, session: s)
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
      .modifier(MergeFinish(model: model, hasMerged: hasMerged))
      .onChange(of: s.hasProofPage, initial: true) { _, has in model.openSessionHasProofPage = has }
    }
  }

  public var body: some View {
    Group {
      if let s = session, model.windowLayout == .compact {
        OnePaneSession(session: s, model: model, hasMerged: hasMerged)
          .onChange(of: s.hasProofPage, initial: true) { _, has in model.openSessionHasProofPage = has }
      } else if let s = session {
        content(s)
      } else if let error = $session.loadError {
        SessionMissing(error: error, model: model)
      } else {
        ProgressView("Loading session").controlSize(.small)
      }
    }
    .modifier(Looking(sessionID: sessionID))
    .onChange(of: model.merges[sessionID]) { _, stage in if stage == .merged { hasMerged = true } }
  }
}

/// Stands in for a session that does not exist, or that could not be loaded, which is not the same.
struct SessionMissing: View {
  let error: any Error
  let model: AppModel

  var isGone: Bool { (error as? BackendError)?.kind == .notFound }
  var title: String { isGone ? "Session not found" : "The session couldn’t be loaded" }
  var message: String {
    isGone ? "It may have been deleted, or it belongs to an organization you have left." : error.localizedDescription
  }

  var body: some View {
    EmptyState(title: title, message: message) {
      if !isGone { Button("Try Again") { model.router.readAgain() }.pillButton(.accent, small: true) }
      Button("Back to Sessions") { model.selectedSessionID = nil }.pillButton(small: true)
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
  var hasMerged = false

  var body: some View {
    FrameHeader {
      SidebarToggle(model: model)
      CrumbRoot(title: "Sessions") { model.selectedSessionID = nil }
        .help("Back to the sessions")
      CrumbSeparator()
      if !session.reference.isEmpty {
        IDValue(
          value: session.reference, usesSurroundingFont: true,
          action: session.repoOriginURL.isEmpty ? nil : { model.showRepository(of: session) },
          actionHelp: "Show this repository's sessions"
        )
        .fixedSize()
        CrumbSeparator()
      }
      title
      if let note = session.snoozeNote(now: Date()) {
        Text(note)
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
          .fixedSize()
      }
      Spacer(minLength: Scale.sp12)
      tools
    }
  }

  @ViewBuilder var title: some View {
    if model.applies(.rename, to: session), model.renamingSessionID == session.id {
      RenameField(initial: session.title, leave: { model.replyFocusRequest += 1 }) { t in
        model.rename(session, to: t)
        model.renamingSessionID = nil
      }
      .font(Typography.crumb)
    } else if session.isNameLoading {
      LoadingName(seed: session.id)
    } else if model.applies(.rename, to: session) {
      TitleCrumb(title: session.displayTitle) { model.perform(.rename, on: session) }
    } else {
      Text(session.displayTitle)
        .lineLimit(1)
        .truncationMode(.tail)
        .help(session.displayTitle)
    }
  }

  var tools: some View {
    HStack(spacing: 4) {
      SessionPager(model: model).padding(.trailing, Scale.sp4)
      // Merge has its own button whenever it applies.
      ForEach(SessionAction.pinned(model.pinnedActions).filter { $0 != .merge && $0 != .serve && ($0 == .stopchat ? isChatShown : model.applies($0, to: session)) }) { action in
        if action == .stopchat {
          PinnedStop(session: session, model: model)
        } else {
          pinnedButton(action)
        }
      }
      if ServicesButton.isShown(session, model) { ServicesButton(session: session, model: model) }
      if hasMerged {
        MergedMark().padding(.leading, 4).transition(.opacity.combined(with: .scale(scale: 0.92)))
      } else if model.applies(.merge, to: session) || isMerging {
        Button { model.askMerge(session) } label: {
          Image(web: .merge, size: Scale.iconMd)
          Text(isMerging ? "Merging" : "Merge")
        }
          .primaryButton()
          .disabled(isMerging)
          .help("Merge (⇧⌘M)")
          .fixedSize()
          .padding(.leading, 4)
      }
      SessionMoreButton(session: session, model: model)
    }
    .animation(.snappy(duration: 0.2), value: hasMerged)
  }

  /// Whether a chat is on screen, in its conversation or its terminal.
  var isChatShown: Bool { model.detailTab != .proof && model.capabilities.contains(.machineContent) }

  func pinnedButton(_ action: SessionAction) -> some View {
    Button {
      model.act(action, on: session)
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
    .help(model.tip(action, on: session))
    .accessibilityAddTraits(isOn(action) ? .isSelected : [])
  }

  var isMerging: Bool { session.isMerging || model.merges[session.id] == .merging }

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

/// The pinned Stop agent, for the chat on screen while its agent runs. It reads the chats itself, so
/// the header follows them only while this is pinned.
private struct PinnedStop: View {
  let session: Session
  let model: AppModel
  @SharedReader var chats: ChatList

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  var body: some View {
    if let chat = model.shownChat(in: model.staying(chats), of: session.id), model.canStop(chat) {
      Button { model.askStopChat(session, chat) } label: { Label(SessionAction.stopchat.label, web: .stop) }
        .roundItem()
        .foregroundStyle(Palette.secondary)
        .help(SessionAction.stopchat.label)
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

/// More actions on the open session: ⋯, which holds the menu under it, and the label picker its
/// key opens there.
struct SessionMoreButton: View {
  let session: Session
  @Bindable var model: AppModel
  @State var isMoreShown = false

  var body: some View {
    Button { isMoreShown.toggle() } label: { Label("More actions", web: .more) }
      .roundItem()
      .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(isMoreShown ? Palette.selection : .clear))
      .help("More actions")
      .menuPanel(isPresented: $isMoreShown, placement: .below(.trailing)) {
        SessionMoreMenu(session: session, model: model) { isMoreShown = false }
      }
      .background {
        Color.clear.menuPanel(
          isPresented: Binding(
            get: { model.labelPickerSessionID == session.id && !isMoreShown },
            set: { if !$0 { model.labelPickerSessionID = nil } }),
          placement: .below(.trailing)
        ) { LabelPickerView(session: session, model: model) }
      }
  }
}

/// ⋯ on the open session, as the web's (SessionHeader.tsx MoreMenu): the views and the details
/// toggle, then the actions, then the shown chat's own, then Archive, each part under a divider.
/// Every session action has a pin beside it that puts it in the header or takes it out. Labels…
/// opens its picker beside the menu, as a submenu.
struct SessionMoreMenu: View {
  let session: Session
  let model: AppModel
  let close: () -> Void

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      SessionMoreMenuWithChats(session: session, model: model, close: close)
    } else {
      SessionMoreMenuContent(session: session, model: model, chats: ChatList(), close: close)
    }
  }
}

private struct SessionMoreMenuWithChats: View {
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

  var body: some View {
    SessionMoreMenuContent(session: session, model: model, chats: model.staying(chats), close: close)
  }
}

private struct SessionMoreMenuContent: View {
  let session: Session
  let model: AppModel
  let chats: ChatList
  let close: () -> Void

  var actions: [SessionAction] { SessionAction.allCases.filter { model.applies($0, to: session, chat: shownChat) } }

  /// In a one-pane window, the screen on show, where Chats and Details go as its buttons do.
  var onePaneScreen: OnePaneScreen? {
    model.windowLayout == .compact ? model.onePaneScreen(session, chats: chats.chats) : nil
  }

  /// The chat on screen, whose actions the menu offers: on Chats or Terminal only.
  var shownChat: Chat? {
    guard model.capabilities.contains(.machineContent) else { return nil }
    switch onePaneScreen {
    case .chat(let id?), .terminal(let id?): return chats.chats.first { $0.id == id }
    case .some: return nil
    case nil:
      guard model.detailTab != .proof else { return nil }
      return model.shownChat(in: chats, of: session.id)
    }
  }

  /// Runs an action; in a one-pane window Chats and Details switch the screen, as on a phone.
  func perform(_ action: SessionAction) {
    switch (onePaneScreen, action) {
    case (let screen?, .chat): model.go(screen.chats(chats.chats))
    case (.some, .details): model.go(.details)
    default: model.act(action, on: session, chat: shownChat)
    }
  }

  var body: some View {
    let top = actions.filter { $0.kind != .act }
    let mid = actions.filter { $0.kind == .act && $0 != .archive }
    let canVerify = model.capabilities.contains(.machineContent) && session.prNumber != nil
    MenuList(width: 288) {
      ForEach(top) { row($0) }
      if !mid.isEmpty || canVerify {
        if !top.isEmpty { MenuSeparator() }
        ForEach(mid) { row($0) }
        if canVerify {
          MenuRow(icon: .check, title: "Verify again", key: AppModel.verifyAgainKey, reservesPin: true) {
            run { model.verifyAgain(session) }
          }
        }
      }
      if let chat = shownChat { chatSection(chat) }
      if actions.contains(.archive) {
        MenuSeparator()
        row(.archive)
      }
    }
  }

  @ViewBuilder func chatSection(_ chat: Chat) -> some View {
    MenuSeparator()
    MenuSectionTitle("Chat “\(chats.labels(sessionTitle: session.title)[chat.id] ?? chat.title)”")
    MenuRow(icon: .pencil, title: "Rename chat") {
      run {
        model.selectedChatID = chat.id
        model.renamingChatID = chat.id
      }
    }
    MenuRow(icon: .trash, title: model.deleteChatTitle(chat), isDanger: true) { run { model.deleteChat(session, chat) } }
  }

  func run(_ body: @escaping () -> Void) {
    close()
    body()
  }

  @ViewBuilder func row(_ action: SessionAction) -> some View {
    let pinned = model.pinnedActions.contains(action.id)
    let menuRow = MenuRow(
      icon: action.webIcon(for: session), title: action.label(for: session), key: action.key.isEmpty ? nil : action.key, isDanger: action == .archive,
      pin: PinToggle(isPinned: pinned, label: action.label(for: session)) { model.setPin(action, !pinned) },
      submenu: action == .labels ? SessionAction.labels.id : nil
    ) {
      run { perform(action) }
    }
    if action == .snooze {
      menuRow
      // Under "Not now, until it changes", which stays one click: the same with a way back.
      ForEach(SnoozePreset.allCases) { preset in
        MenuRow(title: preset.label, reservesPin: true) { run { model.snooze(session, for: preset) } }
          .accessibilityLabel(preset.fullLabel)
      }
    } else if action == .labels {
      // Labels… flies out beside the menu, which stays open, as a submenu does: under a pointer
      // that rests on it, or at once on a click.
      menuRow.submenu(SessionAction.labels.id) { LabelPickerView(session: session, model: model) }
    } else {
      menuRow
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

/// A row of ⋯ (`.ui-menu-item`): its icon and label, lit with the row, and at its end the key
/// that runs it, where one does, then its pin. The highlight runs under the whole row, pin included.
struct MenuRow: View {
  /// Absent on a row that sits under another and takes its words' alignment.
  var icon: WebIconName?
  let title: String
  var key: String?
  var isDanger = false
  var pin: PinToggle?
  /// Leaves the pin's room empty on a row that cannot be pinned, so its key lines up.
  var reservesPin = false
  /// The submenu the row opens in place of running `action`.
  var submenu: String?
  let action: () -> Void

  var body: some View {
    MenuItemFrame(submenu: submenu, action: action) { isLit, run in
      HStack(spacing: 0) {
        Button(action: run) {
          HStack(spacing: Scale.sp8) {
            if let icon {
              Image(web: icon, size: Scale.iconLg).foregroundStyle(isDanger ? Token.red : Palette.secondary)
            } else {
              Color.clear.frame(width: Scale.iconLg, height: Scale.iconLg)
            }
            Text(title).foregroundStyle(isDanger ? Token.red : isLit ? Token.text : Palette.body)
            Spacer(minLength: 0)
            if let key { KeyChip(key: key) }
          }
          .padding(.leading, Scale.sp8)
          .padding(.trailing, pin == nil && !reservesPin ? Scale.sp8 : Scale.sp4)
          .frame(maxHeight: .infinity)
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        if let pin {
          pin
        } else if reservesPin {
          Color.clear.frame(width: Scale.hCtlLg, height: Scale.hCtlLg)
        }
      }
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
    var links: [Item] = []
    if let url = s.prLink { links.append(Item(title: SessionAction.github.label(for: s)) { NSWorkspace.shared.open(url) }) }
    if let url = s.trackerLink { links.append(Item(title: SessionAction.linear.label(for: s)) { NSWorkspace.shared.open(url) }) }
    if let link = s.prLink?.absoluteString {
      links.append(Item(title: "Copy link") {
        m.copy(link)
        m.banner = AppModel.Banner(text: "Link copied", isError: false)
      })
    }
    var actions: [Item] = []
    if m.applies(.merge, to: s) {
      actions.append(shown("Merge…", disabled: s.prNumber == nil) { m.askMerge(s) })
    }
    if m.applies(.sendback, to: s) {
      actions.append(shown("Send back…") { m.sendBackSession = s })
    }
    if m.capabilities.contains(.machineContent), s.prNumber != nil {
      actions.append(Item(title: "Verify again") { m.verifyAgain(s) })
    }
    if m.applies(.resume, to: s) {
      actions.append(shown("Resume the run…") { m.askResume(s) })
    }
    if m.applies(.snooze, to: s) {
      actions.append(Item(title: "Not now, until it changes") { m.snooze(s) })
      for preset in SnoozePreset.allCases {
        actions.append(Item(title: preset.fullLabel) { m.snooze(s, for: preset) })
      }
    }
    if m.applies(.serve, to: s) {
      let status = m.serveStatus(s)
      actions.append(Item(title: status.isOn ? "Stop serving" : "Start serving", isDisabled: m.serveBlock(s) != nil) { m.setServing(s, !status.isOn) })
    }
    if m.applies(.labels, to: s) {
      actions.append(shown("Labels…") { m.labelSession = s })
    }
    if m.applies(.orchestrator, to: s) {
      actions.append(Item(title: SessionAction.orchestrator.label(for: s)) { m.setOrchestrator(s, !s.isOrchestrator) })
    }
    if m.applies(.history, to: s) {
      actions.append(shown("History") { m.historySession = s })
    }
    if m.applies(.rename, to: s) {
      actions.append(
        shown("Rename session") {
          m.selectedSessionID = s.id
          m.renamingSessionID = s.id
        })
    }
    var sections: [[Item]] = [views]
    if !actions.isEmpty { sections.append(actions) }
    sections.append(links)
    if m.applies(.archive, to: s) {
      let archive = Item(title: "Archive", role: .destructive, isDisabled: s.archivePending) { m.archive(s) }
      sections.append([archive])
    }
    return sections
  }

  var body: some View {
    ForEach(Array(sections.enumerated()), id: \.offset) { _, items in
      Section {
        ForEach(items) { item in
          Button(role: item.role) {
            LookedAt.shared.did(session.id)
            item.run()
          } label: {
            if let icon = item.icon { Label(item.title, web: icon) } else { Text(item.title) }
          }
          .disabled(item.isDisabled)
        }
      }
    }
  }
}

/// The published review page itself, in a web view, through a link minted for this viewer.
