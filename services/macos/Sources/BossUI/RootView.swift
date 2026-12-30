import BossClient
import Carbon.HIToolbox
import CoreSpotlight
import BossCore
import BossUpdate
import Sharing
import SwiftUI

/// The window: the sidebar beside the session list, or beside the open session in the list's
/// place, as the web app shows them. The inspector sits on the open session.
public struct RootView: View {
  @Bindable var model: AppModel
  @SharedReader(.sessions) var list
  @Environment(\.openWindow) var openWindow
  @Environment(\.openSettings) var openSettings
  @Environment(\.undoManager) var undoManager
  /// Kept for callers; the window now draws without the system's glass at every width.
  let opaqueColumns: Bool
  /// Whether a first launch opens the first run over the window; screenshot runs draw the window alone.
  let showsFirstRun: Bool

  public init(model: AppModel, opaqueColumns: Bool = false, showsFirstRun: Bool = true) {
    self.model = model
    self.opaqueColumns = opaqueColumns
    self.showsFirstRun = showsFirstRun
  }

  func detail(_ id: String) -> some View {
    SessionDetailView(model: model, sessionID: id).id(id)
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .background(Palette.content)
  }

  /// The window: the sidebar beside the pane where it is shown, else the pane alone. The window
  /// has no title bar, so both run to its top edge and the window's buttons sit over them.
  var frame: some View {
    HStack(spacing: 0) {
      if model.isSidebarShown, model.windowLayout != .compact {
        SidebarView(model: model)
          // Below the window's buttons, which sit where the web puts the workspace menu.
          .padding(.top, Metrics.trafficLightsHeight)
          .frame(width: Metrics.sidebarWidth)
          .background(Palette.sidebar)
        // The main panel's left edge (app/frame/AppFrame.css `.frame-main`).
        Rectangle().fill(Token.borderPanel).frame(width: 1)
      }
      main.frame(maxWidth: .infinity, maxHeight: .infinity)
    }
    .ignoresSafeArea(.container, edges: .top)
    .environment(\.opaqueColumns, true)
    .onChange(of: model.sidebarSelection) { model.isSidebarPopoverShown = false }
  }

  /// The list, or in its place the open session, as the web app shows them. The breadcrumb at the
  /// top of each leads back.
  @ViewBuilder var main: some View {
    if let id = model.selectedSessionID {
      detail(id)
        .toolbar(removing: .title)
        .modifier(LeavesReply(model: model))
        .onChange(of: model.detailTab) { model.hasLeftReply = false }
        .background(
          UnclaimedKeys { sessionKey($0, id: id) } cancel: {
            // A field's own Esc stays the field's, as on the web.
            if !AppModel.isTextEntry(NSApp.keyWindow?.firstResponder) { model.selectedSessionID = nil }
          })
    } else if model.isTrashShown {
      SessionTrashView(model: model)
    } else {
      SessionListView(model: model)
    }
  }

  /// The web's single keys on an open session, wherever the keyboard sits in the page: each
  /// action's key, and ← back to the list, as Esc is. A held key acts once, as on the web. While a
  /// chat shows, characters are typing and go to its box, until the person leaves it. Those that
  /// follow the shown chat changing by itself are dropped.
  func sessionKey(_ event: NSEvent, id: String) -> Bool {
    if StrayTyping.drop(event, model: model) { return true }
    if !model.hasLeftReply, StrayTyping.take(event) { return true }
    let modifiers = event.modifierFlags.intersection([.command, .control, .option, .shift])
    if modifiers.isEmpty, event.keyCode == kVK_LeftArrow {
      model.selectedSessionID = nil
      return true
    }
    guard !event.isARepeat, modifiers.isEmpty || modifiers == .shift, let key = event.characters,
      let open = list.sessions.first(where: { $0.id == id })
    else { return false }
    switch key {
    case "j" where !AppModel.isTypingText: return model.step(\.next, in: list.sessions)
    case "k" where !AppModel.isTypingText: return model.step(\.previous, in: list.sessions)
    default: return model.handleSessionKey(key, session: open)
    }
  }

  /// The first launch has the whole window to itself, and gives way to the app when it is done.
  var isFirstRun: Bool { showsFirstRun && !model.hasCompletedFirstRun }

  public var body: some View {
    ZStack {
      if isFirstRun { FirstRunView(model: model).transition(.opacity) } else { frame.transition(.opacity) }
    }
    .animation(.smooth(duration: 0.5), value: isFirstRun)
    // Things draws no toolbar band: each column's background runs to the window's top edge, and
    // the panes' actions sit in their breadcrumb rows.
    .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
    .toolbar(removing: .title)
    .frame(minWidth: Metrics.windowMinWidth, minHeight: 420)
    .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width in
      model.setWindowLayout(WindowLayout(width: width))
    }
    .onChange(of: model.windowLayout, initial: true) {
      model.isSidebarShown = model.windowLayout == .wide
    }
    // New session opens in its own window; the flag is a request, cleared once it is answered.
    .onChange(of: model.isNewSessionShown, initial: true) {
      guard model.isNewSessionShown else { return }
      model.isNewSessionShown = false
      openWindow(id: NewSessionWindow.id)
    }
    .tokenSheet(isPresented: $model.isCommandMenuShown) { CommandPalette(model: model) }
    .tokenSheet(isPresented: $model.isShortcutsShown) { ShortcutsView() }
    .tokenSheet(item: $model.sendBackSession) { s in SendBackView(session: s, model: model) }
    .tokenSheet(item: $model.historySession) { s in HistoryView(session: s, model: model) }
    .tokenSheet(item: $model.movingSession) { s in MoveSessionView(session: s, model: model) }
    .tokenSheet(isPresented: $model.isMergeOrderShown) { MergeOrderView(model: model) }
    .tokenSheet(item: $model.chatTrashSession) { s in ChatTrashView(session: s, model: model) }
    // A context menu's Labels… has nothing to hang a popover from, so the picker opens as a sheet.
    .tokenSheet(item: $model.labelSession) { s in LabelPickerView(session: s, model: model) }
    .tokenSheet(
      item: Binding(
        get: { model.pendingDeviceJoin },
        set: { next in
          if next == nil, let current = model.pendingDeviceJoin {
            model.deferDeviceJoin(current)
          } else {
            model.pendingDeviceJoin = next
          }
        }
      ),
      onDismiss: {
        model.openQueuedDeviceJoinIfNeeded()
      }
    ) { request in
      DeviceJoinSheet(request: request, model: model).id(request.id)
    }
    .tokenSheet(isPresented: $model.isRecoveryPhraseShown) { RecoveryPhraseSheet(model: model) }
    .alert(
      model.confirm?.title ?? "", isPresented: Binding(get: { model.confirm != nil }, set: { if !$0 { model.confirm = nil } }),
      presenting: model.confirm
    ) { c in
      Button(c.actionTitle, role: c.isDestructive ? .destructive : nil) { Task { await c.action() } }
      Button(c.cancelTitle, role: .cancel) {}
        .keyboardShortcut(c.isCancelDefault ? .defaultAction : .cancelAction)
    } message: { c in
      Text(c.message)
    }
    .modifier(EscapeKeeps(model: model))
    .modifier(CatchUpLayer(model: model))
    .modifier(DeleteStaysInText())
    .modifier(BannerHost(model: model))
    .modifier(UpdateAnnouncement(model: model))
    .onChange(of: model.banner?.id) {
      if let banner = model.banner { ActionUndo.shared.offer(banner, in: undoManager, of: model) }
    }
    .onChange(of: model.merges) { _, merges in
      for (id, stage) in merges where stage == .merged { LookedAt.shared.did(id) }
    }
    // Signed out, what waits for Undo must not go as whoever signs in next.
    .onChange(of: model.account?.isSignedIn == true) { _, isSignedIn in
      if !isSignedIn {
        model.forgetLeaving()
        model.sentFiles.clear()
        model.forgetReplyFiles()
      }
    }
    // Enrolment that needs another device opens Settings on Security & access by itself.
    .onChange(of: model.settingsOpenRequest) { openSettings() }
    .onChange(of: model.newChatSessionID) {
      guard let id = model.newChatSessionID else { return }
      model.newChatSessionID = nil
      openWindow(id: NewChatWindow.id, value: id)
    }
    .onChange(of: model.selectedSessionID) {
      model.sessionSelected(list.sessions.first { $0.id == model.selectedSessionID })
    }
    .focusedSceneValue(\.appModel, model)
    .onContinueUserActivity(CSSearchableItemActionType) { activity in
      if let id = SpotlightIndex.sessionID(from: activity) {
        model.sidebarSelection = .view(.all)
        model.selectedSessionID = id
      }
    }
  }
}

struct BannerView: View {
  let banner: AppModel.Banner
  let close: () -> Void

  /// The web's toast (`.toast`): a 384pt card on the menu fill with a hairline ring, its icon grey
  /// unless it reports a failure, then the words and a dismiss button.
  var body: some View {
    HStack(spacing: Scale.sp8) {
      Image(web: banner.isError ? .info : .check, size: Scale.iconLg)
        .foregroundStyle(banner.isError ? Token.red : Token.menuText3)
      Text(banner.text).lineLimit(3).frame(maxWidth: .infinity, alignment: .leading)
      if let undo = banner.undo {
        Button("Undo") {
          ActionUndo.shared.drop(banner.id)
          undo()
          close()
        }
        .linkButton()
      } else if let link = banner.link {
        Button(link.title) {
          link.open()
          close()
        }
        .linkButton()
      }
      Button(action: close) { Image(web: .x, size: Scale.iconSm).foregroundStyle(Token.menuText3) }
        .buttonStyle(.plain)
        .accessibilityLabel("Dismiss")
    }
    .font(.system(size: Scale.fsSmall, weight: .medium))
    .foregroundStyle(Token.text)
    .padding(.horizontal, Scale.sp12)
    .padding(.vertical, Scale.sp4)
    .frame(width: 384)
    .frame(minHeight: 41)
    .background(RoundedRectangle(cornerRadius: Scale.rXl).fill(Palette.menu))
    .overlay(RoundedRectangle(cornerRadius: Scale.rXl).strokeBorder(Token.ringMenu, lineWidth: 0.5))
    .shadow(color: Palette.cardShadow, radius: 8, y: 2)
    .task(id: banner.id) {
      // A replaced banner cancels its timer; that must not dismiss the banner replacing it.
      guard let stays = banner.stays else { return }
      do { try await Task.sleep(for: stays) } catch { return }
      close()
    }
  }
}

public struct AppModelKey: FocusedValueKey {
  public typealias Value = AppModel
}

extension FocusedValues {
  public var appModel: AppModel? {
    get { self[AppModelKey.self] }
    set { self[AppModelKey.self] = newValue }
  }
}

/// The menu bar's commands, which act on the focused window's model.
public struct BossCommands: Commands {
  @FocusedValue(\.appModel) var model
  /// The app's own model and updater, there when no window is.
  let app: AppModel?
  let updater: AppUpdater?

  public init(app: AppModel? = nil, updater: AppUpdater? = nil) {
    self.app = app
    self.updater = updater
  }

  public var body: some Commands {
    CommandGroup(after: .appInfo) {
      if let app, let updater, updater.isRelease { CheckForUpdatesCommand(model: app, updater: updater) }
    }
    CommandGroup(replacing: .newItem) {
      Button("New Session") { model?.isNewSessionShown = true }
        .keyboardShortcut("n")
        .disabled(model?.capabilities.contains(.machineContent) != true)
    }
    CommandGroup(before: .sidebar) {
      Button(model?.isSidebarShown == false ? "Show Sidebar" : "Hide Sidebar") { model?.isSidebarShown.toggle() }
        .keyboardShortcut("s", modifiers: [.control, .command])
    }
    CommandMenu("Go") {
      Button("All Sessions") { model?.show(.view(.all)) }.keyboardShortcut("1")
      Button("Needs You") { model?.show(.view(.needs)) }.keyboardShortcut("2")
      Button("Working") { model?.show(.view(.working)) }.keyboardShortcut("3")
      Button("Trash") { model?.show(.trash) }
      CatchUpCommand(model: model)
      Divider()
      Button("Command Menu…") { model?.isCommandMenuShown = true }.keyboardShortcut("k")
    }
    CommandMenu("Session") {
      Button("Review Page") { model?.detailTab = .proof }
        .keyboardShortcut("1", modifiers: [.command, .option])
        .disabled(model?.capabilities.contains(.machineContent) != true)
      Button("Chats") { model?.detailTab = .chats }
        .keyboardShortcut("2", modifiers: [.command, .option])
        .disabled(model?.capabilities.contains(.machineContent) != true)
      Button("Terminal") { model?.detailTab = .terminal }
        .keyboardShortcut("3", modifiers: [.command, .option])
        .disabled(model?.capabilities.contains(.machineContent) != true)
      Divider()
      Button("Show or Hide Details") { model?.toggleDetails() }.keyboardShortcut("i", modifiers: [.command, .option])
      Button("Rename Session") {
        if let id = model?.selectedSessionID { model?.renamingSessionID = id }
      }
      .keyboardShortcut("e", modifiers: [.command, .shift])
      .disabled(model?.selectedSessionID == nil || model?.capabilities.contains(.sessionActions) != true)
      Divider()
      SessionCommandItems(model: model)
    }
    CommandGroup(replacing: .help) {
      Button("Welcome to Bossanova") { model?.hasCompletedFirstRun = false }.disabled(model == nil)
      Button("Keyboard Shortcuts") { model?.isShortcutsShown = true }.keyboardShortcut("/", modifiers: [.command, .shift])
    }
  }
}

/// A system alert gives each button one key. Where Return is the cancel button's, Escape is taken
/// here, so that both keep what the alert asks about.
struct EscapeKeeps: ViewModifier {
  let model: AppModel
  @State private var monitor: Any?

  func body(content: Content) -> some View {
    content
      .onAppear {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [model] event in
          // The alert is a sheet; a key for any other window is left alone.
          let taken = MainActor.assumeIsolated {
            event.window?.sheetParent != nil && event.keyCode == kVK_Escape && model.keepOnEscape()
          }
          return taken ? nil : event
        }
      }
      .onDisappear {
        monitor.map(NSEvent.removeMonitor)
        monitor = nil
      }
  }
}

/// Shows the model's banner at the bottom of whichever window is in front, so an action taken in
/// Settings reports there and not behind it in the main window.
struct BannerHost: ViewModifier {
  let model: AppModel
  /// Keeps the banner back while this window shows something its words must not pass for.
  var isHeld = false
  @Environment(\.controlActiveState) var activeState
  @Environment(\.opaqueColumns) var offscreen
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  func body(content: Content) -> some View {
    content
      // Bottom right, as the web's toasts sit.
      .overlay(alignment: .bottomTrailing) {
        if let b = model.banner, !isHeld, activeState != .inactive || offscreen {
          BannerView(banner: b) { if model.banner?.id == b.id { model.banner = nil } }
            .padding(.trailing, Scale.sp24)
            .padding(.bottom, Scale.sp12)
            // Under Reduce Motion it fades in place rather than sliding.
            .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
        }
      }
      .animation(.snappy(duration: 0.2), value: model.banner)
  }
}
