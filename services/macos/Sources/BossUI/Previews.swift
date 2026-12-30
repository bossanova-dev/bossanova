import BossApp
import BossClient
import BossCore
import BossCrypto
import Dependencies
import SwiftUI

// Public hosts for screens that normally open as sheets, so screenshot runs can draw them.

public struct NewSessionPreviewHost: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { NewSessionView(model: model) }
}

public struct NewChatPreviewHost: View {
  public init() {}
  public var body: some View {
    NewChatView(session: FakeBackend.design.world.sessions.first { $0.id == "fc-plans" }!, message: .constant("")) { _, _ in }
  }
}

/// ⋯ open: the button lit, and its menu hung under it with their right edges in line, as the
/// menu panel places it.
public struct SessionMorePreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    VStack(alignment: .trailing, spacing: MenuPanelPlacement.gap) {
      Button {} label: { Label("More actions", web: .more) }
        .roundItem()
        .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(Palette.selection))
      MenuPanelShot { SessionMoreMenu(session: FakeBackend.design.world.sessions[2], model: model) {} }
    }
    .padding(Scale.sp16)
    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topTrailing)
    .background(Palette.content)
  }
}

/// The Services menu as it stands stopped, starting, running and failed.
public struct ServicesMenuPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }

  func menu(_ change: (inout Session) -> Void) -> some View {
    var session = FakeBackend.design.world.sessions[2]
    session.hasServeCommand = true
    change(&session)
    return MenuPanelShot { ServicesMenu(session: session, model: model) {} }
  }

  public var body: some View {
    HStack(alignment: .top, spacing: Scale.sp24) {
      VStack(alignment: .leading, spacing: Scale.sp24) {
        menu { _ in }
        menu { $0.isServeRunning = true }
      }
      VStack(alignment: .leading, spacing: Scale.sp24) {
        menu {
          $0.isServeRunning = true
          $0.serviceLinks = [ServiceLink(label: "app", url: "https://harbour.example.com/"), ServiceLink(label: "api", url: "https://harbour.example.com/api")]
        }
        menu { $0.serveError = "The command ended: port 5173 is already in use." }
      }
    }
    .padding(Scale.sp24)
    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    .background(Palette.content)
  }
}

/// A menu panel's content on its surface, for screenshots, which cannot see the panel's own
/// window. The shadow stands in for the one the window server draws round the panel.
struct MenuPanelShot<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    content
      .menuSurface()
      .fixedSize()
      .shadow(color: Palette.cardShadow, radius: 10, y: 4)
  }
}

/// Every dropdown the app opens, each on the menu panel's surface: the display options with
/// their Properties submenu beside them, the workspace menu, a settings select, a settings row's
/// ⋯, the one-pane chat picker, the label picker and a composer pill's picker.
public struct DropdownMenusPreview: View {
  @Bindable var model: AppModel
  public init(model: AppModel) { self.model = model }

  public var body: some View {
    let world = FakeBackend.design.world
    let session = world.sessions[2]
    HStack(alignment: .top, spacing: Scale.sp24) {
      HStack(alignment: .top, spacing: -MenuPanelPlacement.overlap) {
        MenuPanelShot { MenuList(minWidth: 220) { DisplayMenuItems(model: model) } }
        MenuPanelShot {
          MenuList {
            ForEach(RowProperty.allCases) { p in Toggle(p.label, isOn: .constant(model.properties.contains(p))) }
          }
        }
        .padding(.top, 520)
      }
      VStack(alignment: .leading, spacing: Scale.sp24) {
        MenuPanelShot {
          MenuList(minWidth: 200) {
            Button("Settings…") {}
            Button("Keyboard Shortcuts") {}
            MenuSeparator()
            Button("Log Out") {}
          }
        }
        MenuPanelShot {
          MenuList {
            ForEach(AppTheme.allCases, id: \.self) { t in MenuCheckRow(t.label, isOn: t == .system) {} }
          }
        }
        MenuPanelShot {
          MenuList {
            MenuSectionTitle("Role")
            MenuCheckRow("Owner", isOn: false) {}
            MenuCheckRow("Member", isOn: true) {}
            MenuSeparator()
            Button("Copy Email") {}
            MenuSeparator()
            Button("Remove from Acme…", role: .destructive) {}
          }
        }
      }
      VStack(alignment: .leading, spacing: Scale.sp24) {
        MenuPanelShot {
          MenuList(minWidth: 240) {
            MenuCheckRow("Plan the release", isOn: true) {}
            MenuCheckRow("Fix the flaky test", isOn: false) {}
            MenuSeparator()
            Button("Rename chat…") {}
            Button("Stop agent…") {}
            Button("Delete chat…", role: .destructive) {}
          }
        }
        MenuPanelShot { LabelPickerView(session: session, model: model) }
        MenuPanelShot {
          PickPanel(
            placeholder: "Find a repository…", isWide: false, selected: world.repositories.first?.id,
            groups: { q in PickGroups.menu(world.repositories.map { PickRow(value: $0.id, label: $0.displayName) }, query: q) },
            query: .constant("")
          ) { _ in }
        }
      }
    }
    .padding(Scale.sp24)
    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    .background(Palette.content)
  }
}

/// The menu bar's panel with the keys' highlight on `highlighted`.
public struct MenuBarKeysPreview: View {
  let model: AppModel
  let highlighted: String
  public init(model: AppModel, highlighted: String) {
    self.model = model
    self.highlighted = highlighted
  }
  public var body: some View { MenuBarContent(model: model, panel: MenuBarPanel(model: model, highlightedID: highlighted)) }
}

public struct ShortcutsPreview: View {
  public init() {}
  public var body: some View { ShortcutsView() }
}

/// The sidebar's card and the sheet it opens, on a Mac without GitHub's program.
public struct ConnectGitHubPreview: View {
  let model: AppModel
  let isSheet: Bool
  let shelf: AgentShelf

  public init(model: AppModel, isSheet: Bool) {
    (self.model, self.isSheet) = (model, isSheet)
    shelf = AgentShelf(find: { _ in nil }, install: { _, _ in }, openPage: { _, _ in }) { model.thisMacBackend }
    shelf.set(.missing, for: AgentShelf.github)
  }

  public var body: some View {
    if isSheet { ConnectGitHubSheet(shelf: shelf, startsNow: false).background(Palette.content) } else {
      ConnectGitHubRow(model: model, hasSessions: true, shelf: shelf).frame(width: Metrics.sidebarWidth)
    }
  }
}

/// The first run at each of its screens, on a Mac that has two agents and some projects.
public struct FirstRunPreview: View {
  public enum Screen: Sendable { case welcome, agents, signIn, projects, task, new }

  @State var run: FirstRun

  public init(model: AppModel, screen: Screen) {
    @Dependency(\.date) var date
    let home = "/Users/ada"
    let found = [
      FoundProject(path: "\(home)/Code/harbour", lastUsed: date.now.addingTimeInterval(-7_200), agents: ["claude"]),
      FoundProject(path: "\(home)/Code/recipes", lastUsed: date.now.addingTimeInterval(-90_000), agents: ["codex"]),
      FoundProject(path: "\(home)/Code/portfolio", lastUsed: date.now.addingTimeInterval(-600_000)),
    ]
    let isBare = screen == .agents || screen == .signIn
    let shelf = AgentShelf(
      tools: MacTools(home: home), find: { program in program == "grok" || program == "agy" || isBare && program == "claude" ? nil : program },
      install: { _, _ in }, openPage: { _, _ in }
    ) { model.thisMacBackend }
    let run = FirstRun(
      model: model, step: isBare ? .agents : screen == .projects ? .project : screen == .welcome ? .welcome : .task,
      tools: MacTools(home: home), shelf: shelf, find: { found }, askToNotify: {})
    run.preview(isNew: screen == .new)
    _run = State(initialValue: run)
    if screen == .signIn, let codex = AgentShelf.agents.first(where: { $0.id == "codex" }) { shelf.signIn(codex) }
  }

  public var body: some View { FirstRunView(run: run) }
}

public struct SettingsPagePreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  /// The first organization's Scheduler, the page the web's parity capture shows.
  public var body: some View {
    SettingsPreviewFrame { SchedulerPage(model: model, organizationID: FakeBackend.design.world.organizations[0].id) }
  }
}

public struct RepoSettingsPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let w = FakeBackend.design.world
    SettingsPreviewFrame {
      RepoSettingsPage(model: model, repo: w.repositories[1], machines: [w.machines[0]])
    }
  }
}

public struct MachineSettingsPreview: View {
  let model: AppModel
  let machine: Machine
  public init(model: AppModel, machine: Machine = FakeBackend.design.world.machines[0]) {
    self.model = model
    self.machine = machine
  }
  public var body: some View {
    SettingsPreviewFrame { MachineSettingsPage(model: model, machine: machine) }
  }
}

/// One step of adding an agent, as its sheet shows it.
public struct AddAgentPreview: View {
  @State var adder: AgentAdder
  public init(model: AppModel, step: AgentAdder.Step) {
    let adder = AgentAdder(machineID: FakeBackend.design.world.machines[0].id, backend: { model.router.current }, changed: {}, say: { _, _ in })
    adder.show(step)
    _adder = State(initialValue: adder)
  }
  public var body: some View {
    AddAgentSheet(adder: adder, machine: FakeBackend.design.world.machines[0].hostname, startSession: { _ in }).background(Palette.content)
  }
}

public struct MachinesListPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    SettingsPreviewFrame { MachinesPage(model: model) }
  }
}

public struct UpdatesPreview: View {
  public init() {}
  public var body: some View { SettingsPreviewFrame { UpdatesPage() } }
}

public struct AgentAccountsPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SettingsPreviewFrame { AgentAccountsPage(model: model) } }
}

/// The Add account sheet in the settings page's column, where the web's New account page draws it.
public struct NewAgentAccountPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    SettingsPreviewFrame {
      AddAgentAccountView(model: model, machines: FakeBackend.design.world.machines.filter(\.isOnline)) {}
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .background(Palette.content)
    }
  }
}

/// An account's edit sheet in the settings page's column, as the web's account page.
public struct AgentAccountPreview: View {
  let model: AppModel
  let machineID: String
  let accountID: String
  public init(model: AppModel, machineID: String, accountID: String) {
    self.model = model
    self.machineID = machineID
    self.accountID = accountID
  }
  public var body: some View {
    let w = FakeBackend.design.world
    let machine = w.machines.first { $0.id == machineID }
    let account = w.agentAccounts[machineID]?.first { $0.id == accountID } ?? AgentAccountInfo(id: accountID, provider: "", label: accountID)
    SettingsPreviewFrame {
      EditAgentAccountView(
        model: model, row: AccountRow(account: account, machineID: machineID, machineName: machine?.hostname ?? machineID), synced: nil,
        machines: w.machines
      ) {}
      .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
      .background(Palette.content)
    }
  }
}

public struct TriggersPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    SettingsPreviewFrame { TriggersPage(model: model, organizationID: "org-acme") }
  }
}

public struct TriggerPreview: View {
  let model: AppModel
  let trigger: OrgTrigger
  public init(model: AppModel, trigger: OrgTrigger) {
    self.model = model
    self.trigger = trigger
  }
  public var body: some View {
    SettingsPreviewFrame {
      TriggerDetailPage(model: model, organizationID: "org-acme", trigger: trigger, eventNames: ["issues.labeled": "Issue labeled"]) {}
    }
  }
}

public struct WebhooksPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    SettingsPreviewFrame { WebhooksPage(model: model, organizationID: "org-acme") }
  }
}

public struct WebhookPreview: View {
  let model: AppModel
  let webhook: OrgWebhook
  public init(model: AppModel, webhook: OrgWebhook) {
    self.model = model
    self.webhook = webhook
  }
  public var body: some View {
    SettingsPreviewFrame { WebhookDetailPage(model: model, organizationID: "org-acme", webhook: webhook) {} }
  }
}

public struct JobEditorPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let w = FakeBackend.design.world
    let repo = w.repositories[0]
    let machine = w.machines[0]
    SettingsPreviewFrame {
    JobEditor(
      model: model,
      job: ScheduledJob(
        id: "", machineID: machine.id, machineName: machine.hostname, repoID: repo.machineRepoIDs[machine.id] ?? "",
        name: "nightly-plan", prompt: "/boss-plan the next ticket", schedule: "0 2 * * *")
    ) {}
    }
  }
}

public struct SecurityPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SettingsPreviewFrame { SecurityPage(model: model) } }
}

public struct DeviceEnrolPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let payload = DeviceJoinPayload(
      requestID: "01234567-89ab-cdef-0123-456789abcdef",
      deviceKind: .browser,
      signingPub: Data(repeating: 0x33, count: 32),
      sealingPub: Data(repeating: 0x44, count: 32),
      label: "Bossanova for Mac on Studio"
    )
    let encoded = (try? DeviceRoster.encodeJoinPayload(payload)) ?? ""
    let fingerprint = (try? Fingerprint.device(signingPublicKey: payload.signingPub, sealingPublicKey: payload.sealingPub)) ?? ""
    let approvalURL = DeviceEnrolModel.approvalURL(base: model.webURL("devices/approve"), encodedPayload: encoded)
    let comparing = DeviceEnrolModel.preview(
      phase: .comparing(requestID: payload.requestID, approvalURL: approvalURL, code: "482917"),
      fingerprint: fingerprint,
      remaining: .seconds(582)
    )
    let waiting = DeviceEnrolModel.preview(
      phase: .waiting(requestID: payload.requestID, approvalURL: approvalURL),
      fingerprint: fingerprint,
      remaining: .seconds(582)
    )
    let lettingIn = DeviceEnrolModel.preview(
      phase: .lettingIn(requestID: payload.requestID, approvalURL: approvalURL), fingerprint: fingerprint)
    let mac = DeviceList.Device(id: "mac", kind: .browser, label: payload.label, fingerprint: fingerprint, addedAt: FakeBackend.previewNow, isThisDevice: true)
    let strange = DeviceList.Device(
      id: "strange", kind: .browser, label: "Chrome on Windows", fingerprint: "2SKD-EGZR-YBO6-MFTQ", addedAt: FakeBackend.previewNow)
    let devices = DeviceList(
      preview: [mac, strange], newDevices: NewDevices(letsIn: true, changedAt: FakeBackend.previewNow, changedOn: mac), letIn: ["strange"])
    SettingsPreviewFrame {
      SettingsPage("Security & access") {
        DeviceEnrolSection(enrol: lettingIn)
        NewDevicesSection(list: devices) {}
        DeviceEnrolSection(enrol: comparing)
        DeviceEnrolSection(enrol: waiting)
      }
    }
  }
}

/// The merge order, or the sheet that moves a session, as either stands over the window.
public struct StackSheetPreview: View {
  let model: AppModel
  let moving: Session?
  public init(model: AppModel, moving: Session?) { (self.model, self.moving) = (model, moving) }

  public var body: some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rPanel)
    Group {
      if let moving { MoveSessionView(session: moving, model: model) } else { MergeOrderView(model: model) }
    }
    .background(Palette.content)
    .clipShape(shape)
    .overlay(shape.strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
    .shadow(color: Palette.cardShadow, radius: 10, y: 4)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Palette.content)
  }
}

public struct DeviceJoinPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }

  public var body: some View {
    let world = FakeBackend.World.preview
    let requests = world.pendingDeviceJoins
    HStack(alignment: .top, spacing: Scale.sp24) {
      ForEach(requests) { request in
        let code = world.deviceJoinCodes[request.id] ?? "482917"
        let sheet = DeviceJoinSheetModel.preview(request: request, code: code)
        let shape = RoundedRectangle(cornerRadius: Scale.rPanel)
        DeviceJoinSheet(sheetModel: sheet, autoBegin: false)
          .clipShape(shape)
          .overlay(shape.strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
          .shadow(color: Palette.cardShadow, radius: 10, y: 4)
      }
    }
    .padding(Scale.sp24)
    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    .background(Palette.content)
  }
}

public struct NewTokenPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    // The sheet's column where the web's New API token page draws it, at the top of the page.
    SettingsPreviewFrame {
      NewTokenView(model: model, name: "Release bot") { _, _ in }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .background(Palette.content)
    }
  }
}

/// The approval sheet in the settings page's column, after a fingerprint one character off the
/// browser's was typed and refused.
public struct ApproveViewerPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let device = FakeBackend.World.preview.localViewerDevices.first { !$0.isApproved }!
    SettingsPreviewFrame {
      ApproveViewerView(
        device: device, machine: model.thisMachine, typed: "R3TV-8LQE-C5YH-2MZX", error: ViewerDeviceActions.mismatch.message
      ) {}
      .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
      .background(Palette.content)
    }
  }
}

/// A settings page as the Settings window holds it: in a navigation stack, without the window's
/// top bar, which the web's capture of the page leaves out too. A scroll view that reaches up
/// under the window's title bar draws as a blank window offscreen, so the page stays below the
/// title bar and gives up as much of its top margin as the title bar takes.
struct SettingsPreviewFrame<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    GeometryReader { g in
      NavigationStack {
        VStack(spacing: 0) {
          Color.clear.frame(height: 1)
          content.environment(\.settingsPageTop, max(Scale.sp32 - g.safeAreaInsets.top - 1, 0))
        }
      }
    }
  }
}

/// One of the preview organization's settings pages.
public struct OrgPagePreview: View {
  public enum Page { case general, members, notes, reviewPages, billing }
  let model: AppModel
  let page: Page
  public init(model: AppModel, page: Page) {
    self.model = model
    self.page = page
  }
  public var body: some View {
    let id = FakeBackend.design.world.organizations[0].id
    SettingsPreviewFrame {
      switch page {
      case .general: OrgGeneralPage(model: model, organizationID: id) {}
      case .members: MembersPage(model: model, organizationID: id)
      case .notes: NotesPage(model: model, organizationID: id)
      case .reviewPages: ReviewPagesPage(model: model, organizationID: id)
      case .billing: BillingPage(model: model, organizationID: id)
      }
    }
  }
}

/// The replies pane with a draft: one quote replied to, one open, and a comment.
/// The replies pane as a review page opens it, as the web's parity capture finds it: the helper
/// answered and nothing is quoted yet.
public struct RepliesPreview: View {
  let model: AppModel
  let session: Session
  @State var replies = ProofReplies()
  public init(model: AppModel, session: Session) {
    self.model = model
    self.session = session
  }
  public var body: some View {
    RepliesPane(session: session, model: model, proofKey: session.prProofHeadSHA, replies: replies)
      .background(Palette.content)
      .onAppear { replies.helper = .ready }
  }
}

public struct ProfilePreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SettingsPreviewFrame { ProfilePage(model: model) } }
}

public struct DeleteAccountPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SettingsPreviewFrame { DeleteAccountPage(account: model.account) } }
}

public struct SessionActionsPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SettingsPreviewFrame { SessionActionsPage(model: model) } }
}

#Preview("Window") {
  let _ = prepareDependencies { $0.backend = BackendRouter(FakeBackend.preview()) }
  RootView(model: AppModel()).frame(width: 1280, height: 800)
}

public struct FilterMenuPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let sessions = FakeBackend.design.world.sessions
    MenuPanelShot { FilterPanel(model: model, sessions: sessions, names: [:], initiallyOpen: .needs) }
      .padding(20)
      .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
      .background(Palette.content)
  }
}

/// The Add repository sheet, with projects this Mac has and Bossanova does not.
public struct AddRepositoryPreview: View {
  let model: AppModel
  @Dependency(\.date) var date
  public init(model: AppModel) { self.model = model }

  static func run(_ model: AppModel, now: Date) -> FirstRun {
    let home = "/Users/ada"
    let found = [
      FoundProject(path: "\(home)/Code/recipes", lastUsed: now.addingTimeInterval(-7_200), agents: ["claude"]),
      FoundProject(path: "\(home)/Code/portfolio", lastUsed: now.addingTimeInterval(-600_000)),
    ]
    return FirstRun(model: model, step: .project, tools: MacTools(home: home), find: { found }, askToNotify: {})
  }

  public var body: some View {
    AddRepositorySheet(model: model, run: Self.run(model, now: date.now)) { _ in }
  }
}

/// The Computers page of a Mac that runs its own service.
public struct MachinesPreview: View {
  struct Setting: CloudAccessSetting {
    func read() async throws -> CloudAccess { .full }
    func set(_ access: CloudAccess) async throws {}
  }

  let model: AppModel
  public init(model: AppModel) { self.model = model }

  public var body: some View {
    let _ = model.cloudAccess = model.cloudAccess ?? Setting()
    let _ = model.daemon = model.daemon ?? AppModel.DaemonInfo(phase: .running, isManagedByApp: true)
    SettingsPreviewFrame { MachinesPage(model: model, organizationID: nil) }
  }
}
