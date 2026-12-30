import AppKit
import BossApp
import BossClient
import BossCore
import BossUI
import BossUpdate
import Dependencies
import SwiftUI

// Renders every screen and state of the app from the web's design world, in light and dark,
// into PNGs and an index page. Windows render offscreen, so this needs neither Screen Recording
// nor Accessibility and works with the screen locked; the clock and data are pinned, so the same
// code gives the same pixels.
//
//   swift run bossanova-snapshots [--out <dir>] [--only <state>[,<state>…]]

struct Shot {
  var screen: NativeScreen
  var size = CGSize(width: 1440, height: 900)
  /// A settings page alone: the web's settings body at its 1440×900 window, the frame's 244pt
  /// sidebar and 44pt top bar taken off, so both sides place each element at the same point.
  static let settingsPage = CGSize(width: 1196, height: 856)
  /// A part of a page alone, as the web's scoped screens are: no title bar, whose buttons the web's
  /// part never has and under which an offscreen scroll view draws blank.
  var isBorderless = false
  var capabilities: BackendCapabilities = .all
  /// Prepares the world and the window model, then returns the view to draw.
  var make: @MainActor (FakeBackend, AppModel) -> AnyView
  /// What happens once the view has drawn its first answers, before it is captured.
  var then: (@MainActor (FakeBackend) async throws -> Void)?

  var name: String { screen.rawValue }
  var title: String { screen.title }
}

/// Opens a session on the tab a click opens it on, as the root view does when the selection
/// changes; a shot sets the selection before that view exists to see it change.
@MainActor
func open(_ id: String, _ fake: FakeBackend, _ m: AppModel) {
  let s = fake.world.sessions.first { $0.id == id }
  m.selectedSessionID = id
  m.detailTab = m.openingTab(for: s)
  if s?.need == .answer, let chat = s?.attention.targetChatID, !chat.isEmpty { m.selectedChatID = chat }
}

/// The shot for each native screen. The switch is exhaustive, so a new screen needs a shot.
@MainActor
func shot(_ screen: NativeScreen) -> Shot {
  func window(_ prepare: @escaping @MainActor (FakeBackend, AppModel) -> Void = { _, _ in }) -> Shot {
    Shot(screen: screen) { fake, m in
      prepare(fake, m)
      return AnyView(RootView(model: m, opaqueColumns: true, showsFirstRun: false))
    }
  }
  func firstRun(_ at: FirstRunPreview.Screen) -> Shot {
    Shot(screen: screen, size: CGSize(width: 1100, height: 760)) { fake, m in
      // A new Mac has none yet.
      fake.update { $0.repositories = [] }
      m.account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore()), local: { fake }, worksSignedOut: true, enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in MemoryDeviceKeyStore() }, enrolmentRefresher: { _, _ in .empty })
      return AnyView(FirstRunPreview(model: m, screen: at))
    }
  }
  switch screen {
  case .list: return window()
  case .needsYou: return window { _, m in m.view = .needs }
  case .question: return window { fake, m in open("fc-plans", fake, m) }
  case .taskCard:
    return window { fake, m in
      fake.update { $0.askTasks(of: "fc-plans") }
      m.beginCatchUp(fake.world.sessions.filter { $0.id == "fc-plans" }.needIDs)
    }
  case .taskInChat:
    return window { fake, m in
      fake.update { $0.askTasks(of: "fc-plans") }
      open("fc-plans", fake, m)
    }
  case .taskElsewhere:
    return window { fake, m in
      fake.update { $0.askTasks(of: "fc-plans") }
      open("fc-plans", fake, m)
      m.selectedChatID = "fc-plans-c2"
    }
  case .merge: return window { fake, m in open("s12644", fake, m) }
  case .stackList: return window { fake, _ in fake.update { $0.stackSessions(now: FakeBackend.designNow) } }
  case .prBuilder:
    return window { fake, m in
      fake.update { $0.buildPullRequests(now: FakeBackend.designNow) }
      m.layout = .board
    }
  case .prBuilderChat:
    return window { fake, m in
      fake.update { $0.buildPullRequests(now: FakeBackend.designNow) }
      open(FakeBackend.World.supervisorID, fake, m)
      m.selectedChatID = FakeBackend.World.buildingChatID
    }
  case .prBuilderOrder:
    return Shot(screen: screen, size: CGSize(width: 700, height: 640)) { fake, m in
      fake.update { $0.buildPullRequests(now: FakeBackend.designNow) }
      return AnyView(StackSheetPreview(model: m, moving: nil))
    }
  case .stack:
    return window { fake, m in
      fake.update { $0.stackSessions(now: FakeBackend.designNow) }
      open("tax-report", fake, m)
      m.isInspectorShown = true
    }
  case .offers: return window { fake, _ in fake.update { $0.makeOffers(now: FakeBackend.designNow) } }
  case .ruleSuggestion:
    return window { fake, m in
      fake.update { $0.makeOffers(now: FakeBackend.designNow) }
      m.beginCatchUp(Array(fake.world.sessions.needIDs.prefix(1)))
      Task { @MainActor in
        while m.ruleOffer == nil { try? await Task.sleep(for: .milliseconds(20)) }
        if let id = m.catchUp?.currentID { m.catchUp?.finish(id, .skipped) }
      }
    }
  case .mergeRules:
    return Shot(screen: screen, size: CGSize(width: Shot.settingsPage.width, height: 1700)) { fake, m in
      fake.update { $0.makeOffers(now: FakeBackend.designNow) }
      return AnyView(RepoSettingsPreview(model: m))
    }
  case .continueWith:
    return window { fake, m in
      fake.update { w in w.limitChat(w.chats["fc-plans"]?.first?.id ?? "", now: FakeBackend.designNow) }
      open("fc-plans", fake, m)
    }
  case .mergeOrder, .moveSession:
    return Shot(screen: screen, size: CGSize(width: 700, height: 640)) { fake, m in
      fake.update { $0.stackSessions(now: FakeBackend.designNow) }
      return AnyView(StackSheetPreview(model: m, moving: screen == .moveSession ? fake.world.sessions.first { $0.id == "export" } : nil))
    }
  case .working:
    return window { _, m in
      m.view = .working
      m.selectedSessionID = "s12702"
    }
  case .repository: return window { _, m in m.quick = QuickSelection(repository: "github.com/freshclaim/fresh-claim") }
  case .filtered:
    return window { _, m in
      m.filter.toggle(.agent, "claude")
      m.filter.toggle(.status, "needs")
    }
  case .groupedByNeed: return window { _, m in m.grouping = .needs }
  case .reviewReplies:
    // The pane at its first width beside the web's 1440 by 900 review page, under the 44pt header.
    return Shot(screen: screen, size: CGSize(width: 350, height: 856), isBorderless: true) { fake, m in
      AnyView(RepliesPreview(model: m, session: fake.world.sessions.first { $0.id == "s12680" }!))
    }
  case .reviewChat:
    // The same pane once its chat exists, mid-conversation with the agent at work.
    return Shot(screen: screen, size: CGSize(width: 350, height: 856), isBorderless: true) { fake, m in
      fake.update { $0.addProofChat(sessionID: "s12680", now: FakeBackend.designNow) }
      return AnyView(RepliesPreview(model: m, session: fake.world.sessions.first { $0.id == "s12680" }!))
    }
  case .board:
    return window { _, m in
      m.layout = .board
    }
  case .trash: return window { _, m in m.sidebarSelection = .trash }
  case .favorites:
    return window { fake, m in
      fake.update {
        $0.favorites = ["builtin:needs", QuickSelection(machine: "delta", repository: "github.com/freshclaim/fresh-claim").target!]
      }
      m.quick = QuickSelection(machine: "delta", repository: "github.com/freshclaim/fresh-claim")
    }
  case .savedView:
    return window { fake, m in
      var f = FacetFilter()
      f.toggle(.status, "needs")
      f.toggle(.repository, "github.com/freshclaim/fresh-claim")
      let v = SavedView(id: "v-web-needs", name: "Web, needs me", filter: f)
      fake.update {
        $0.savedViews = [v, SavedView(id: "v-big", name: "Large PRs", filter: { var g = FacetFilter(); g.toggle(.size, "l"); return g }())]
        $0.favorites = [v.target]
      }
      m.open(v)
    }
  case .search: return window { _, m in m.search = "terminal" }
  case .newView: return window { _, m in m.isNamingView = true }
  case .terminal:
    return window { fake, m in
      open("fc-plans", fake, m)
      m.detailTab = .terminal
      m.isInspectorShown = false
    }
  case .filterMenu:
    return Shot(screen: screen, size: CGSize(width: 560, height: 520)) { _, m in AnyView(FilterMenuPreview(model: m)) }
  case .empty: return window { fake, _ in fake.update { $0.sessions = [] } }
  case .offline: return window { fake, _ in fake.fail(with: BackendError(.offline, "Bossanova isn’t answering on this Mac.")) }
  case .machineOffline:
    return window { fake, _ in
      fake.update {
        $0.sessions = []
        $0.offlineMachines = [offlineStudio]
      }
    }
  case .machineOfflineLine: return window { fake, _ in fake.update { $0.offlineMachines = [offlineStudio] } }
  case .reconnecting:
    var s = window()
    s.then = { fake in
      @Dependency(\.backend) var router
      fake.fail(with: BackendError(.offline, "Bossanova isn’t answering on this Mac."))
      router.readAgain()
      // Past the notice's wait for Try again.
      try await Task.sleep(for: ReadNotice.offersRetryAfter + .seconds(1))
    }
    return s
  case .keylessSession:
    var s = window { fake, m in open("fc-plans", fake, m) }
    s.capabilities = BackendCapabilities.all.subtracting([.machineContent, .sessionActions])
    return s
  case .narrowWindow:
    var s = window { fake, m in open("s12644", fake, m) }
    s.size = CGSize(width: 820, height: 720)
    return s
  case .onePaneList:
    var s = window()
    s.size = CGSize(width: 420, height: 760)
    return s
  case .onePaneSession:
    var s = window { fake, m in open("fc-plans", fake, m) }
    s.size = CGSize(width: 420, height: 760)
    return s
  case .onePaneReview:
    var s = window { fake, m in open("s12644", fake, m) }
    s.size = CGSize(width: 420, height: 760)
    return s
  case .newSession:
    return Shot(screen: screen, size: CGSize(width: 640, height: 340)) { _, m in AnyView(NewSessionPreviewHost(model: m)) }
  case .servicesMenu:
    return Shot(screen: screen, size: CGSize(width: 660, height: 400)) { _, m in AnyView(ServicesMenuPreview(model: m)) }
  case .sessionMore:
    return Shot(screen: screen, size: CGSize(width: 340, height: 720)) { _, m in AnyView(SessionMorePreview(model: m)) }
  case .dropdownMenus:
    return Shot(screen: screen, size: CGSize(width: 1100, height: 880)) { _, m in AnyView(DropdownMenusPreview(model: m)) }
  case .newChat:
    return Shot(screen: screen, size: CGSize(width: 640, height: 330)) { _, _ in AnyView(NewChatPreviewHost()) }
  case .settings:
    return Shot(screen: screen) { _, m in
      AnyView(SettingsView(model: m).environment(\.opaqueColumns, true))
    }
  case .scheduler:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(SettingsPagePreview(model: m)) }
  case .jobEditor:
    return Shot(screen: screen, size: CGSize(width: 688, height: 640)) { _, m in AnyView(JobEditorPreview(model: m)) }
  case .repositorySettings:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(RepoSettingsPreview(model: m)) }
  case .addRepository:
    return Shot(screen: screen, size: CGSize(width: 584, height: 460)) { _, m in AnyView(AddRepositoryPreview(model: m)) }
  case .machines:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(MachinesPreview(model: m)) }
  case .machineSettings:
    return Shot(screen: screen, size: Shot.settingsPage) { fake, m in
      fake.update { $0.add(AddedAgent(name: "mistral-vibe", title: "Mistral Vibe"), to: $0.machines[0].id) }
      return AnyView(MachineSettingsPreview(model: m))
    }
  case .addAgent:
    return Shot(screen: screen, size: CGSize(width: 520, height: 520)) { _, m in AnyView(AddAgentPreview(model: m, step: .list)) }
  case .addAgentCommand:
    return Shot(screen: screen, size: CGSize(width: 520, height: 330)) { _, m in AnyView(AddAgentPreview(model: m, step: .command(""))) }
  case .agentReady:
    return Shot(screen: screen, size: CGSize(width: 520, height: 260)) { _, m in
      AnyView(AddAgentPreview(model: m, step: .ready(AddedAgent(name: "goose", title: "Goose"))))
    }
  case .agentAccounts:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(AgentAccountsPreview(model: m)) }
  case .syncedAccounts:
    return Shot(screen: screen, size: Shot.settingsPage) { fake, m in
      fake.update(syncWorkAccount)
      return AnyView(AgentAccountsPreview(model: m))
    }
  case .newAgentAccount:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(NewAgentAccountPreview(model: m)) }
  case .agentAccount:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in
      AnyView(AgentAccountPreview(model: m, machineID: "delta", accountID: "acct-claude-work"))
    }
  case .sessionActions:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in
      m.pinnedActions = ["proof", "terminal", "github", "history"]
      return AnyView(SessionActionsPreview(model: m))
    }
  case .profile:
    return Shot(screen: screen, size: Shot.settingsPage) { fake, m in
      fake.update { $0.githubLogin = "dave-acme" }
      let tokens = CloudTokens(accessToken: "a", refreshToken: "r", email: "dave@acme.dev", environment: .production, name: "Dave Example")
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in MemoryDeviceKeyStore() },
        enrolmentRefresher: { _, _ in .empty })
      _ = account.initialBackend()
      m.account = account
      return AnyView(ProfilePreview(model: m))
    }
  case .deleteAccount:
    return Shot(screen: screen, size: Shot.settingsPage) { fake, m in
      let tokens = CloudTokens(accessToken: "a", refreshToken: "r", email: "dave@acme.dev", environment: .production, name: "Dave Example")
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in MemoryDeviceKeyStore() },
        enrolmentRefresher: { _, _ in .empty })
      _ = account.initialBackend()
      m.account = account
      return AnyView(DeleteAccountPreview(model: m))
    }
  case .orgGeneral:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(OrgPagePreview(model: m, page: .general)) }
  case .members:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(OrgPagePreview(model: m, page: .members)) }
  case .notes:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(OrgPagePreview(model: m, page: .notes)) }
  case .reviewPages:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(OrgPagePreview(model: m, page: .reviewPages)) }
  case .billing:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(OrgPagePreview(model: m, page: .billing)) }
  case .triggers:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in
      AnyView(TriggersPreview(model: m))
    }
  case .trigger:
    return Shot(screen: screen, size: Shot.settingsPage) { fake, m in
      AnyView(TriggerPreview(model: m, trigger: fake.world.triggers[0]))
    }
  case .webhooks:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(WebhooksPreview(model: m)) }
  case .webhook:
    return Shot(screen: screen, size: Shot.settingsPage) { fake, m in
      AnyView(WebhookPreview(model: m, webhook: fake.world.webhooks[0]))
    }
  case .security:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(SecurityPreview(model: m)) }
  case .deviceEnrol:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(DeviceEnrolPreview(model: m)) }
  case .deviceJoin:
    return Shot(screen: screen, size: CGSize(width: 1200, height: 740)) { _, m in AnyView(DeviceJoinPreview(model: m)) }
  case .newToken:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(NewTokenPreview(model: m)) }
  case .viewerDevices:
    return Shot(screen: screen, size: Shot.settingsPage) { fake, m in
      fake.update(askForApproval)
      return AnyView(SecurityPreview(model: m))
    }
  case .approveViewer:
    return Shot(screen: screen, size: Shot.settingsPage) { _, m in AnyView(ApproveViewerPreview(model: m)) }
  case .shortcuts:
    return Shot(screen: screen, size: CGSize(width: 420, height: 560)) { _, _ in AnyView(ShortcutsPreview()) }
  case .firstRunWelcome: return firstRun(.welcome)
  case .firstRunAgents: return firstRun(.agents)
  case .firstRunSignIn: return firstRun(.signIn)
  case .firstRunProjects: return firstRun(.projects)
  case .firstRunTask: return firstRun(.task)
  case .firstRunNew: return firstRun(.new)
  case .connectGitHub:
    return Shot(screen: screen, size: CGSize(width: Metrics.sidebarWidth, height: 160)) { _, m in AnyView(ConnectGitHubPreview(model: m, isSheet: false)) }
  case .connectGitHubSheet:
    return Shot(screen: screen, size: CGSize(width: 520, height: 280)) { _, m in AnyView(ConnectGitHubPreview(model: m, isSheet: true)) }
  case .menuBar:
    // The panel alone at its own size, with the session the window has open selected.
    return Shot(screen: screen, size: CGSize(width: Metrics.menuBarPanelWidth, height: 656), isBorderless: true) { _, m in
      m.selectedSessionID = "s12644"
      return AnyView(MenuBarContent(model: m))
    }
  case .menuBarKeys:
    // The keys' highlight on a row below the open session's, while the app starts bossd.
    return Shot(screen: screen, size: CGSize(width: Metrics.menuBarPanelWidth, height: 656), isBorderless: true) { _, m in
      m.selectedSessionID = "s12644"
      m.daemon = AppModel.DaemonInfo(phase: .starting, isManagedByApp: true)
      return AnyView(MenuBarKeysPreview(model: m, highlighted: "fc-plans"))
    }
  case .updateReady:
    return Shot(screen: screen) { _, m in
      AnyView(RootView(model: m, opaqueColumns: true, showsFirstRun: false).environment(AppUpdater.preview(.ready(offered))))
    }
  case .updated:
    return Shot(screen: screen) { _, m in
      AnyView(RootView(model: m, opaqueColumns: true, showsFirstRun: false).environment(AppUpdater.preview(version: "1.237.0", justUpdatedNotes: offered.notes)))
    }
  case .updateMenuBar:
    return Shot(screen: screen, size: CGSize(width: Metrics.menuBarPanelWidth, height: 656), isBorderless: true) { _, m in
      m.selectedSessionID = "s12644"
      return AnyView(MenuBarContent(model: m).environment(AppUpdater.preview(.ready(offered))))
    }
  case .updates:
    return Shot(screen: screen, size: Shot.settingsPage) { _, _ in
      AnyView(UpdatesPreview().environment(AppUpdater.preview(checkedAt: Date().addingTimeInterval(-720))))
    }
  case .updating:
    return Shot(screen: screen, size: Shot.settingsPage) { _, _ in
      AnyView(UpdatesPreview().environment(AppUpdater.preview(.ready(offered), agents: .waiting(2))))
    }
  }
}

@MainActor
func allShots() -> [Shot] { NativeScreen.allCases.map(shot) }

/// A window no screen constrains, so one placed off every screen stays there.
final class OffscreenWindow: NSWindow {
  override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }
}

@MainActor
final class Snapshotter: NSObject, NSApplicationDelegate {
  let out: URL
  let only: String?
  /// Also draws every screen as Increase Contrast shows it.
  let contrast: Bool

  /// Checks the real window's widths instead of drawing screens.
  let checksWidths: Bool

  init(out: URL, only: String?, contrast: Bool, checksWidths: Bool) {
    self.out = out
    self.only = only
    self.contrast = contrast
    self.checksWidths = checksWidths
  }

  func applicationDidFinishLaunching(_ notification: Notification) {
    Task {
      do {
        if checksWidths { try await checkWidths() } else { try await run() }
        NSApp.terminate(nil)
      } catch {
        FileHandle.standardError.write(Data("bossanova-snapshots: \(error)\n".utf8))
        exit(1)
      }
    }
  }

  func run() async throws {
    try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
    var index = "<!doctype html><meta charset=utf-8><title>Bossanova snapshots</title>"
    index += "<style>body{font:14px -apple-system;margin:24px;background:#888}figure{display:inline-block;margin:12px;vertical-align:top}img{width:640px;border-radius:10px}figcaption{color:#fff}</style>"
    // `--only` takes one screen, or several separated by commas.
    let picked = only.map { Set($0.split(separator: ",").map(String.init)) }
    for shot in allShots() where picked == nil || picked!.contains(shot.name) {
      for high in contrast ? [false, true] : [false] {
        for dark in [false, true] {
          let look = "\(dark ? "dark" : "light")\(high ? "-contrast" : "")"
          let file = "\(shot.name)-\(look).png"
          try await render(shot, dark: dark, highContrast: high, to: out.appendingPathComponent(file))
          index += "<figure><img src=\"\(file)\"><figcaption>\(shot.title) · \(look)</figcaption></figure>"
          print(file)
        }
      }
    }
    try index.write(to: out.appendingPathComponent("index.html"), atomically: true, encoding: .utf8)
    print("wrote \(out.appendingPathComponent("index.html").path)")
  }

  /// Hosts the real window, not the drawn columns, and narrows it through every layout: it must
  /// lay out at each width without crashing, in the web's layout for that width. Sizing in code
  /// skips the columns' minimum widths, so whether a drag reaches each width is the UI tests'
  /// to prove. A test process cannot host the split view, so this runs here.
  func checkWidths() async throws {
    let model = AppModel(preferences: UserDefaults(suiteName: "widths-\(UUID().uuidString)")!)
    // A session open on its chats with the inspector shown: the chat list's split view inside
    // the inspector's once crashed this window.
    model.selectedSessionID = "s12644"
    model.detailTab = .chats
    model.isInspectorShown = true
    let window = OffscreenWindow(
      contentRect: CGRect(x: 0, y: 0, width: 1440, height: 900),
      styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered,
      defer: false)
    window.isReleasedWhenClosed = false
    // A titled window's init pulls it onto a screen whatever origin it is given; once made, its
    // override lets it stay off every screen, so the check never draws over the person's work.
    window.setFrameOrigin(CGPoint(x: -20000, y: -20000))
    window.contentView = NSHostingView(rootView: RootView(model: model, showsFirstRun: false))
    window.orderFrontRegardless()
    defer { window.close() }
    var failures: [String] = []
    let steps: [(CGFloat, WindowLayout)] = [
      (1440, .wide), (861, .wide), (860, .medium), (641, .medium), (640, .compact), (Metrics.windowMinWidth, .compact),
      (1200, .wide),
    ]
    for (width, layout) in steps {
      window.setContentSize(CGSize(width: width, height: 800))
      try await Task.sleep(for: .milliseconds(600))
      window.layoutIfNeeded()
      print("\(Int(width))pt: \(model.windowLayout)")
      if model.windowLayout != layout { failures.append("at \(Int(width))pt the layout is \(model.windowLayout), not \(layout)") }
    }
    if !failures.isEmpty {
      throw CocoaError(.validationInvalidDate, userInfo: [NSLocalizedDescriptionKey: failures.joined(separator: "; ")])
    }
    print("window widths: ok")
  }

  func render(_ shot: Shot, dark: Bool, highContrast: Bool = false, to url: URL) async throws {
    let fake = FakeBackend(FakeBackend.design.world, capabilities: shot.capabilities)
    fake.update(setMachineEncryptionFixture)
    // The fixture's review host does not resolve here; the web's frame stays blank for it, so the
    // Mac's loads a blank page rather than saying it could not load.
    fake.update { $0.proofPageStandIn = URL(string: "about:blank") }
    // Throwaway preferences, so the machine's saved settings never change the pixels.
    let model = AppModel(preferences: UserDefaults(suiteName: "snapshots-\(UUID().uuidString)")!)
    model.thisMachine = fake
    // The narrow shots open with the inspector shown, so they show the width folding it away; the
    // working session shows it as the web's page opens with its Details panel.
    model.isInspectorShown = [.merge, .question, .working, .narrowWindow, .onePaneSession].contains(shot.screen)
    // The shot prepares its world before the router switches to it: a key still following the
    // previous shot's backend reads the new one at once, and would otherwise read it unprepared.
    let made = shot.make(fake, model)
    @Dependency(\.backend) var router
    router.set(fake)
    // The window sets the size: a fixed frame would sit below the title bar's safe area, and a view
    // that runs up under the bar would then reach past the window's foot.
    let view = made
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .environment(\.opaqueColumns, true)
      .environment(\.drawsIncreasedContrast, highContrast)
    let window = NSWindow(
      contentRect: CGRect(origin: CGPoint(x: -20000, y: -20000), size: shot.size),
      styleMask: shot.isBorderless ? [.borderless] : [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
      backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    window.appearance = NSAppearance(
      named: highContrast
        ? (dark ? .accessibilityHighContrastDarkAqua : .accessibilityHighContrastAqua) : (dark ? .darkAqua : .aqua))
    // The app's window has a hidden title bar; this one matches it.
    window.titlebarAppearsTransparent = true
    window.titleVisibility = .hidden
    window.titlebarSeparatorStyle = .none
    window.toolbarStyle = .unified
    window.backgroundColor = Palette.windowGround
    let host = NSHostingView(rootView: view)
    // Left to size the window, the host adds the title bar's height to the view's fixed frame.
    host.sizingOptions = []
    window.contentView = host
    // The content runs under the hidden title bar, so the whole window is the shot's size, as
    // the web's viewport is.
    window.setFrame(CGRect(origin: window.frame.origin, size: shot.size), display: false)
    window.orderFrontRegardless()
    // Let the shared keys load and SwiftUI settle.
    try await Task.sleep(for: .milliseconds(1500))
    if let then = shot.then { try await then(fake) }
    guard let frame = window.contentView?.superview else { throw CocoaError(.featureUnsupported) }
    frame.layoutSubtreeIfNeeded()
    let png: Data
    if ProcessInfo.processInfo.environment["BOSS_SNAPSHOT_LAYER"] != nil, let layer = frame.layer {
      let scale = window.backingScaleFactor
      let w = Int(frame.bounds.width * scale)
      let h = Int(frame.bounds.height * scale)
      let ctx = CGContext(
        data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
        space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
      ctx.scaleBy(x: scale, y: scale)
      layer.render(in: ctx)
      png = NSBitmapImageRep(cgImage: ctx.makeImage()!).representation(using: .png, properties: [:])!
    } else {
      guard let rep = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else { throw CocoaError(.featureUnsupported) }
      frame.cacheDisplay(in: frame.bounds, to: rep)
      guard let p = rep.representation(using: .png, properties: [:]) else { throw CocoaError(.fileWriteUnknown) }
      png = p
    }
    try png.write(to: url)
    // The parity comparison's half: every element the window exposes, as the web's half reads its
    // page (scripts/dev/macos-parity-inventory.mjs).
    try await Inventory.json(of: window).write(to: url.deletingPathExtension().appendingPathExtension("json"))
    window.orderOut(nil)
    window.close()
  }
}


/// The window's accessibility tree as assistive apps read it, flattened: each element's role,
/// name and frame in points from the window's top left. Reading it through the accessibility API
/// is also what makes SwiftUI build the tree, so the terminal running this needs the
/// Accessibility permission.
@MainActor
enum Inventory {
  struct Element: Encodable {
    let role: String
    let name: String
    let x: Int, y: Int, w: Int, h: Int
  }

  static func attribute<T>(_ e: AXUIElement, _ name: String, as: T.Type) -> T? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(e, name as CFString, &value) == .success else { return nil }
    return value as? T
  }

  static func frame(_ e: AXUIElement) -> CGRect? {
    var p = CGPoint.zero
    var z = CGSize.zero
    guard let pv = attribute(e, kAXPositionAttribute, as: AXValue.self), AXValueGetValue(pv, .cgPoint, &p),
      let sv = attribute(e, kAXSizeAttribute, as: AXValue.self), AXValueGetValue(sv, .cgSize, &z)
    else { return nil }
    return CGRect(origin: p, size: z)
  }

  static func json(of window: NSWindow) async throws -> Data {
    let app = AXUIElementCreateApplication(getpid())
    // The first read wakes SwiftUI's tree; later reads find it built, once the window is listed.
    var found: (AXUIElement, CGRect)?
    for _ in 0..<40 where found == nil {
      try await Task.sleep(for: .milliseconds(200))
      let windows = attribute(app, kAXWindowsAttribute, as: [AXUIElement].self) ?? []
      if let w = windows.first(where: { frame($0).map { abs($0.minX - window.frame.minX) < 2 } ?? false }), let f = frame(w) {
        found = (w, f)
      }
    }
    if found == nil {
      let windows = attribute(app, kAXWindowsAttribute, as: [AXUIElement].self) ?? []
      FileHandle.standardError.write(Data("inventory: window at \(window.frame), accessibility windows \(windows.compactMap { frame($0) })\n".utf8))
    }
    guard let (ax, origin) = found else { throw CocoaError(.featureUnsupported, userInfo: [NSLocalizedDescriptionKey: "no accessibility window; grant the terminal the Accessibility permission"]) }
    var out: [Element] = []
    func walk(_ e: AXUIElement, depth: Int, clip: CGRect) {
      guard depth < 80 else { return }
      let role = (attribute(e, kAXRoleAttribute, as: String.self) ?? "").replacingOccurrences(of: "AX", with: "")
      let name = [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute, kAXPlaceholderValueAttribute]
        .compactMap { attribute(e, $0, as: String.self) }.first { !$0.isEmpty } ?? ""
      // Only what the window shows: a scroll view's rows scrolled past either edge are not on screen.
      var clip = clip
      if role == "ScrollArea", let f = frame(e) { clip = clip.intersection(f) }
      if let f = frame(e), f.width > 0, f.height > 0, f.intersects(clip), !name.isEmpty || role.hasSuffix("Button") || role.hasSuffix("Field") || role == "TextArea" {
        out.append(Element(
          role: role, name: name, x: Int((f.minX - origin.minX).rounded()), y: Int((f.minY - origin.minY).rounded()),
          w: Int(f.width.rounded()), h: Int(f.height.rounded())))
      }
      for child in attribute(e, kAXChildrenAttribute, as: [AXUIElement].self) ?? [] { walk(child, depth: depth + 1, clip: clip) }
    }
    walk(ax, depth: 0, clip: origin)
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    return try encoder.encode(out)
  }
}

var arguments = CommandLine.arguments.dropFirst()
var outPath = FileManager.default.temporaryDirectory.appendingPathComponent("bossanova-snapshots").path
var only: String?
var contrast = false
var checksWidths = false
while let a = arguments.popFirst() {
  switch a {
  case "--out": outPath = arguments.popFirst() ?? outPath
  case "--only": only = arguments.popFirst()
  case "--contrast": contrast = true
  case "--check-widths": checksWidths = true
  case "--list":
    // The parity guard's manifest; `make macos-screens` writes it to native-screens.json.
    print(MainActor.assumeIsolated { NativeScreen.manifest }, terminator: "")
    exit(0)
  default:
    FileHandle.standardError.write(Data("usage: bossanova-snapshots [--out <dir>] [--only <state>[,<state>…]] [--contrast] [--check-widths] [--list]\n".utf8))
    exit(2)
  }
}

// Nothing from this Mac's network or sleep reaches the drawings.
let resume = ResumeSignal()
prepareDependencies {
  $0.resume = resume
  $0.backend = BackendRouter(FakeBackend.designed(), resume: resume)
  $0.date = .constant(FakeBackend.designNow)
}

let app = NSApplication.shared
// Never the active app: the windows draw off-screen and must not take focus from the reader.
app.setActivationPolicy(.prohibited)
let delegate = MainActor.assumeIsolated { Snapshotter(out: URL(fileURLWithPath: outPath), only: only, contrast: contrast, checksWidths: checksWidths) }
app.delegate = delegate
app.run()

/// A registered machine of the design world's that went offline four minutes ago. Computed: a
/// stored global here would not be set before the app runs.
var offlineStudio: Machine {
  Machine(id: "studio", hostname: "studio", isOnline: false, lastConnectedAt: FakeBackend.designNow.addingTimeInterval(-240))
}

/// The design world's work account synced to the macbook too, and its codex account seen again on
/// the cloud machine, which the registry suggests linking. The web's fixture syncs nothing, so this
/// shot has no web pair.
func syncWorkAccount(_ w: inout FakeBackend.World) {
  let work = w.agentAccounts["delta"]?.first { $0.id == "acct-claude-work" }
  if var copy = work {
    copy.id = "acct-claude-work-mb"
    w.agentAccounts["macbook", default: []].append(copy)
  }
  var codex = AgentAccountInfo(id: "acct-codex-cloud", provider: "codex", label: "personal", tier: "pro", priority: 1)
  codex.usage = w.agentAccounts["delta"]?.first { $0.id == "acct-codex-personal" }?.usage
  w.agentAccounts["cloud", default: []].append(codex)
  w.syncedAccounts = SyncedAccounts(
    accounts: [
      SyncedAgentAccount(
        id: "sa-work", provider: "claude", label: "work@anthropic.com",
        members: [.init(machineID: "delta", localAccountID: "acct-claude-work"), .init(machineID: "macbook", localAccountID: "acct-claude-work-mb")]),
      SyncedAgentAccount(
        id: "sa-codex", provider: "codex", label: "personal", priority: 1, members: [.init(machineID: "delta", localAccountID: "acct-codex-personal")]),
      SyncedAgentAccount(
        id: "sa-codex-cloud", provider: "codex", label: "personal", priority: 2,
        members: [.init(machineID: "cloud", localAccountID: "acct-codex-cloud")]),
    ],
    suggestions: [.init(firstID: "sa-codex", secondID: "sa-codex-cloud")])
}

/// The preview's browsers on the design world: one waiting for this Mac's approval and one it
/// approved. The web's fixture registers none, so this shot has no web pair.
func askForApproval(_ w: inout FakeBackend.World) {
  let preview = FakeBackend.World.preview
  w.viewerDevices = preview.viewerDevices
  w.localViewerDevices = preview.localViewerDevices
}

func setMachineEncryptionFixture(_ w: inout FakeBackend.World) {
  for i in w.machines.indices {
    if w.machines[i].id == "delta" {
      w.machines[i].isEncryptionRequired = true
    } else if w.machines[i].id == "macbook" {
      w.machines[i].isEncryptionRequired = false
    }
  }
}

/// The update the updater's shots draw.
var offered: UpdateOffer {
  UpdateOffer(
    version: "1.237.0", url: URL(string: "https://example.com/Bossanova.zip")!, size: 61_800_000, sha256: "",
    notes: [
      "Pin chats to the top of a session", "Files you send show as a preview under your message", "Long chats open at once",
    ])
}
