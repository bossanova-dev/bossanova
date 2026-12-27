import AppKit
import BossClient
import BossCore
import BossUpdate
import Dependencies
import Sharing
import SwiftUI

/// The Settings window (⌘,), as the web's settings frame draws it: a sidebar of the Personal
/// pages, this Mac's own, then each organization's in a group that folds, under a search that
/// narrows them; beside it the page under a top bar naming it in a breadcrumb.
public struct SettingsView: View {
  @Bindable var model: AppModel
  @SharedReader(.organizations) var organizations
  @State var page: Page? = .preferences
  @State var search = ""
  /// Organization groups the person opened or closed; the rest follow the page shown.
  @State var folds: [String: Bool] = [:]
  @State var crumb = SettingsCrumb()
  @Environment(AppUpdater.self) var updater: AppUpdater?
  /// Moving on rebuilds the page's stack, which is how the breadcrumb leads back to a list.
  @State var generation = 0

  public init(model: AppModel) {
    self.model = model
  }

  public typealias Page = SettingsDestination

  struct Entry {
    let page: Page
    let label: String
    let icon: WebIconName
  }

  /// The web's personal pages, in its order (services/web/src/app/settings/settingsNav.ts).
  var personal: [Entry] {
    let account = model.capabilities.contains(.accountSettings)
    return [
      Entry(page: .preferences, label: "Preferences", icon: .display),
      account ? Entry(page: .profile, label: "Profile", icon: .user) : nil,
      Entry(page: .notifications, label: "Notifications", icon: .bell),
      account ? Entry(page: .security, label: "Security & access", icon: .key) : nil,
      Entry(page: .agentAccounts, label: "Agent accounts", icon: .sparkle),
      Entry(page: .sessionActions, label: "Session actions", icon: .pin),
      Entry(page: .views, label: "Views & favorites", icon: .layers),
    ].compactMap { $0 }
  }

  /// What only the Mac has: its sign-in, the daemon it runs, with its repositories and jobs, and
  /// the downloaded app's updates, which TestFlight's copy leaves to TestFlight.
  var thisMac: [Entry] { Self.machine + (updater == nil ? [] : [Entry(page: .updates, label: "Updates", icon: .undo)]) }

  static let machine = [
    Entry(page: .account, label: "Account", icon: .user), Entry(page: .machines, label: "Computers", icon: .computer),
    Entry(page: .repositories, label: "Repositories", icon: .repo), Entry(page: .scheduler, label: "Scheduler", icon: .clock),
  ]

  /// The organization's pages, in the web's order; members see neither Webhooks nor Billing.
  static func orgPages(_ o: Organization) -> [(page: String, label: String, icon: WebIconName)] {
    [
      ("general", "General", .gear), ("members", "Members", .members), ("repositories", "Repositories", .repo),
      ("daemons", "Computers", .computer), ("scheduler", "Scheduler", .clock), ("triggers", "Triggers", .bolt),
      ("webhooks", "Webhooks", .link), ("proof-pages", "Review pages", .proof), ("notes", "Notes", .pencil),
      ("billing", "Billing", .card),
    ].filter { o.isOwner || ($0.0 != "webhooks" && $0.0 != "billing") }
  }

  public var body: some View {
    pageBody
      .onChange(of: model.opensSchedulerInSettings, initial: true) {
        guard model.opensSchedulerInSettings else { return }
        model.opensSchedulerInSettings = false
        open(.scheduler)
      }
      .onChange(of: model.requestedSettingsPage, initial: true) {
        guard let target = model.requestedSettingsPage else { return }
        model.requestedSettingsPage = nil
        open(target)
      }
  }

  @ViewBuilder var pageBody: some View {
    // The main window's sidebar: flat, the window's full height, always shown.
    HStack(spacing: 0) {
      sidebar
        .frame(width: Metrics.sidebarWidth)
        .background(Palette.sidebar)
      Rectangle().fill(Token.borderPanel).frame(width: 1).ignoresSafeArea()
      VStack(spacing: 0) {
        FrameHeader { breadcrumb }
        detail
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .background(Palette.content)
    }
    // The frame runs to the window's top, the top bar beside the close, minimise and zoom buttons.
    .ignoresSafeArea(.container, edges: .top)
    .environment(\.opaqueColumns, true)
    .environment(\.settingsCrumb, crumb)
    .environment(\.openSettingsPage) { open($0) }
    .toolbar(removing: .title)
    .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
    .frame(minWidth: 720, minHeight: 480)
    .modifier(BannerHost(model: model, isHeld: isComparing))
  }

  /// Whether the page shows fingerprints to compare, which the words of a banner could pass for.
  var isComparing: Bool { (page == .security || page == .devices) && model.devices?.toCompare.isEmpty == false }

  func open(_ target: Page) {
    crumb.drill = nil
    page = target
    generation += 1
  }

  var query: String { search.trimmingCharacters(in: .whitespaces).lowercased() }

  func matches(_ texts: String...) -> Bool { query.isEmpty || texts.contains { $0.lowercased().contains(query) } }

  var sidebar: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 0) {
        SettingsSidebarSearch(text: $search)
          .padding(.top, Metrics.trafficLightsHeight + Scale.sp4)
        group("Personal", personal, isFirst: true)
        group("This Mac", thisMac)
        if model.capabilities.contains(.organizations) {
          ForEach(organizations) { org in orgGroup(org) }
          if matches("New organization") {
            SettingsSidebarRow(label: "New organization", icon: .plus, isOn: page == .newOrganization) { open(.newOrganization) }
              .padding(.top, Scale.sp10)
          }
        }
        if let updater, query.isEmpty {
          Text("Version \(updater.version)")
            .font(.system(size: Scale.fsMicro))
            .foregroundStyle(Palette.tertiary)
            .textSelection(.enabled)
            .padding(.leading, Scale.sp10)
            .padding(.top, Scale.sp18)
        }
      }
      // The settings sidebar's insets (services/web/src/app/settings/SettingsSidebar.css).
      .padding(.top, Scale.sp8)
      .padding(.horizontal, Scale.sp12)
      .padding(.bottom, Scale.sp10)
    }
    .scrollIndicators(.never)
  }

  @ViewBuilder func group(_ title: String, _ entries: [Entry], isFirst: Bool = false) -> some View {
    let shown = entries.filter { matches($0.label) }
    if !shown.isEmpty {
      SettingsSidebarHeading(title: title).padding(.top, isFirst ? 29 : Scale.sp16)
      ForEach(shown, id: \.label) { e in
        SettingsSidebarRow(label: e.label, icon: e.icon, isOn: page == e.page) { open(e.page) }
      }
    }
  }

  /// An organization's group: its name folds it, a member's marked as such; a search opens every
  /// group and keeps only the rows that match.
  @ViewBuilder func orgGroup(_ org: Organization) -> some View {
    let entries = Self.orgPages(org).filter { matches($0.label, org.name) }
    if !entries.isEmpty {
      let current: String? = if case .org(let id, _) = page { id } else { nil }
      let isOpen = !query.isEmpty || (folds[org.id] ?? (org.id == (current ?? organizations.first?.id)))
      SettingsSidebarFold(title: org.name, isMember: !org.isOwner, isOpen: isOpen) { folds[org.id] = !isOpen }
      if isOpen {
        ForEach(entries, id: \.page) { e in
          SettingsSidebarRow(label: e.label, icon: e.icon, isOn: page == .org(org.id, e.page)) { open(.org(org.id, e.page)) }
        }
      }
    }
  }

  /// The top bar's "Parent › Page", or on a page opened from a list, "List › Page".
  @ViewBuilder var breadcrumb: some View {
    let (root, rootPage, current) = crumbParts
    if let drill = crumb.drill {
      CrumbRoot(title: current) { open(page ?? .preferences) }
      CrumbSeparator()
      Text(drill).foregroundStyle(Palette.title).lineLimit(1)
    } else {
      CrumbRoot(title: root) { open(rootPage) }
      CrumbSeparator()
      Text(current).foregroundStyle(Palette.title).lineLimit(1)
    }
    Spacer(minLength: 0)
  }

  /// The breadcrumb's parent, the page it leads to, and the page's own name.
  var crumbParts: (String, Page, String) {
    let shown = page ?? .preferences
    if case .org(let id, let p) = shown {
      let org = organizations.first { $0.id == id }
      let label = org.flatMap { o in Self.orgPages(o).first { $0.page == p }?.label } ?? p.capitalized
      return (org?.name ?? "Organization", .org(id, "general"), label)
    }
    if shown == .newOrganization { return ("Settings", .preferences, "New organization") }
    if let e = thisMac.first(where: { $0.page == shown }) { return ("This Mac", .account, e.label) }
    return ("Settings", .preferences, personal.first { $0.page == shown }?.label ?? "Preferences")
  }

  /// Each page is its own view: moving between two organizations' copies of a page rebuilds it, so
  /// nothing one organization loaded is shown, or saved, as the other's.
  var detail: some View {
    NavigationStack { pageView }.id(generation)
  }

  @ViewBuilder var pageView: some View {
    switch page {
    case .preferences, .none: PreferencesPage(model: model)
    case .profile: ProfilePage(model: model)
    case .security, .devices: SecurityPage(model: model)
    case .notifications: NotificationsPage(model: model)
    case .account: AccountSettings(model: model)
    case .views: FavoritesPage(model: model)
    case .sessionActions: SessionActionsPage(model: model)
    case .machines: MachinesPage(model: model)
    case .repositories: RepositoriesPage(model: model)
    case .scheduler: SchedulerPage(model: model)
    case .agentAccounts: AgentAccountsPage(model: model)
    case .updates: UpdatesPage()
    case .newOrganization: WebSettingsPage(path: "settings/new-organization", model: model)
    case .org(let id, "general"): OrgGeneralPage(model: model, organizationID: id) { open(.preferences) }
    case .org(let id, "notes"): NotesPage(model: model, organizationID: id)
    case .org(let id, "members"): MembersPage(model: model, organizationID: id) { open(.preferences) }
    case .org(let id, "repositories"): RepositoriesPage(model: model, organizationID: id)
    case .org(let id, "daemons"): MachinesPage(model: model, organizationID: id)
    case .org(let id, "scheduler"): SchedulerPage(model: model, organizationID: id)
    case .org(let id, "billing"): BillingPage(model: model, organizationID: id)
    case .org(let id, "proof-pages"): ReviewPagesPage(model: model, organizationID: id)
    case .org(let id, "triggers"): TriggersPage(model: model, organizationID: id)
    case .org(let id, "webhooks"): WebhooksPage(model: model, organizationID: id)
    case .org(let id, let p): WebSettingsPage(path: "\(id)/settings/\(p)", model: model)
    }
  }
}

/// The settings sidebar's search (`.set-ssearch`): 28pt on `--search-bg`, narrowing the rows as
/// it is typed in.
struct SettingsSidebarSearch: View {
  @Binding var text: String
  @FocusState var isFocused: Bool

  var body: some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rControl)
    HStack(spacing: Scale.sp6) {
      Image(web: .search, size: Scale.iconLg).foregroundStyle(Palette.title)
      TextField("Search…", text: $text)
        .textFieldStyle(.plain)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.title)
        .focused($isFocused)
        .accessibilityLabel("Search settings")
    }
    .padding(.horizontal, Scale.sp10)
    .frame(height: Scale.hCtl)
    .background(shape.fill(Token.searchBg).shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
    .overlay(shape.strokeBorder(isFocused ? Token.focusRing : Token.fieldBorder, lineWidth: isFocused ? 1 : Scale.strokeHair))
    .contentShape(shape)
    .onTapGesture { isFocused = true }
  }
}

/// A group's name in the settings sidebar (`.set-sec`).
struct SettingsSidebarHeading: View {
  let title: String

  var body: some View {
    Text(title)
      .font(.system(size: Scale.fsSmall, weight: .medium))
      .foregroundStyle(Palette.sidebarSecondary)
      .lineLimit(1)
      .padding(.leading, Scale.sp10)
      .padding(.bottom, Scale.sp6)
      .accessibilityAddTraits(.isHeader)
  }
}

/// An organization's name, which folds its group, with a caret after it.
struct SettingsSidebarFold: View {
  let title: String
  let isMember: Bool
  let isOpen: Bool
  let action: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp2) {
        Text(title).foregroundStyle(isHovered ? Palette.sidebarText : Palette.sidebarSecondary)
        if isMember { Text("· member").fontWeight(.regular).foregroundStyle(Palette.tertiary) }
        Image(web: isOpen ? .caret : .caretR, size: Scale.iconLg).foregroundStyle(Palette.sidebarSecondary)
      }
      .font(.system(size: Scale.fsSmall, weight: .medium))
      .lineLimit(1)
      .padding(.leading, Scale.sp10)
      .frame(maxWidth: .infinity, alignment: .leading)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .padding(.top, Scale.sp16)
    .padding(.bottom, Scale.sp6)
    .accessibilityValue(isOpen ? "expanded" : "collapsed")
  }
}

/// A settings sidebar row (`.set-nav`): a 28pt row of an icon and a page's name, filled while its
/// page is showing.
struct SettingsSidebarRow: View {
  let label: String
  let icon: WebIconName
  let isOn: Bool
  let action: () -> Void
  @State var isHovered = false

  var body: some View {
    let lit = isOn || isHovered
    Button(action: action) {
      HStack(spacing: Scale.sp6) {
        Image(web: icon, size: Scale.iconLg)
        Text(label).lineLimit(1)
        Spacer(minLength: 0)
      }
      .font(.system(size: Scale.fsSmall, weight: .medium))
      .foregroundStyle(lit ? Palette.title : Palette.sidebarSecondary)
      .padding(.leading, Scale.sp10)
      .padding(.trailing, Scale.sp8)
      .frame(height: Scale.hCtl)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isOn ? Palette.selection : isHovered ? Token.hoverNav : Color.clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .padding(.bottom, Scale.sp1)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }
}

/// A settings page that has no native screen yet: it opens on the web, signed in as the same
/// account.
struct WebSettingsPage: View {
  let path: String
  let model: AppModel

  var url: URL {
    let base = model.account?.environment?.webURL ?? CloudEnvironment.production.webURL
    return base.appendingPathComponent(path)
  }

  var body: some View {
    EmptyState(title: "Opens on the web", message: "This page is not in the Mac app yet.") {
      Button("Open in Browser") { NSWorkspace.shared.open(url) }.secondaryButton()
    }
  }
}
