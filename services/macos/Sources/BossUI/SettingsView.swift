import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The Settings window (⌘,): Personal pages, then each organization's, as the web's settings
/// navigation orders them.
public struct SettingsView: View {
  @Bindable var model: AppModel
  @SharedReader(.organizations) var organizations
  @State var page: Page? = .preferences

  public init(model: AppModel) {
    self.model = model
  }

  enum Page: Hashable {
    case preferences, profile, security, notifications, account, views, sessionActions, machines, repositories, scheduler, agentAccounts
    case org(String, String)
  }


  /// The organization's pages, in the web's order (services/web/src/app/settings/settingsNav.ts).
  static func orgPages(_ o: Organization) -> [(String, String)] {
    [
      ("general", "General"), ("members", "Members"), ("repositories", "Repositories"), ("daemons", "Daemons"),
      ("triggers", "Triggers"), ("webhooks", "Webhooks"), ("proof-pages", "Review pages"), ("notes", "Notes"),
      ("billing", "Billing"),
    ].filter { o.isOwner || ($0.0 != "webhooks" && $0.0 != "billing") }
  }

  public var body: some View {
    pageBody
      .onChange(of: model.opensSchedulerInSettings, initial: true) {
        guard model.opensSchedulerInSettings else { return }
        model.opensSchedulerInSettings = false
        page = .scheduler
      }
  }

  @ViewBuilder var pageBody: some View {
    // The main window's sidebar: flat, the window's full height, always shown.
    HStack(spacing: 0) {
      sidebar
        .frame(width: Metrics.sidebarWidth)
        .background(Palette.sidebar)
      Rectangle().fill(Palette.hairline).frame(width: 1).ignoresSafeArea()
      NavigationStack { detail }.frame(maxWidth: .infinity, maxHeight: .infinity)
    }
    .environment(\.opaqueColumns, true)
    .toolbar(removing: .title)
    .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
    .frame(minWidth: 720, minHeight: 480)
    .modifier(BannerHost(model: model))
  }

  var sidebar: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 0) {
        // The web's personal pages, in its order (app/settings/settingsNav.ts).
        title("Personal")
        row("Preferences", .preferences)
        if model.capabilities.contains(.accountSettings) { row("Profile", .profile) }
        row("Notifications", .notifications)
        if model.capabilities.contains(.accountSettings) { row("Security & access", .security) }
        row("Agent accounts", .agentAccounts)
        row("Session actions", .sessionActions)
        row("Views & favorites", .views)
        // What only the Mac has: its sign-in, and the daemon it runs, with its repositories and jobs.
        title("This Mac")
        row("Account", .account)
        row("Daemons", .machines)
        row("Repositories", .repositories)
        row("Scheduler", .scheduler)
        if model.capabilities.contains(.organizations) {
          ForEach(organizations) { org in
            title(org.name)
            ForEach(Self.orgPages(org), id: \.0) { p in row(p.1, .org(org.id, p.0)) }
          }
        }
      }
      // The main sidebar's insets (app/frame/Sidebar.css `.frame-side`).
      .padding(.top, Scale.sp8)
      .padding(.horizontal, Scale.sp12)
      .padding(.bottom, Scale.sp10)
    }
    .scrollIndicators(.never)
  }

  /// A group's name, drawn as the main sidebar's section headings (`.frame-sec`).
  func title(_ text: String) -> some View {
    Text(text)
      .font(.system(size: Scale.fsMini, weight: .medium))
      .foregroundStyle(Palette.secondary)
      .lineLimit(1)
      .padding(.leading, Scale.sp5 + Scale.sp4)
      .frame(height: Scale.hCtl)
      .padding(.top, Scale.sp18)
      .padding(.bottom, Scale.sp3)
      .accessibilityAddTraits(.isHeader)
  }

  func row(_ text: String, _ target: Page) -> some View {
    SidebarRow(title: text, count: nil, isSelected: page == target) { page = target }
  }

  /// Each page is its own view: moving between two organizations' copies of a page rebuilds it, so
  /// nothing one organization loaded is shown, or saved, as the other's.
  var detail: some View {
    pageView.id(page)
  }

  @ViewBuilder var pageView: some View {
      switch page {
      case .preferences, .none: PreferencesPage(model: model)
      case .profile: ProfilePage(model: model)
      case .security: SecurityPage(model: model)
      case .notifications: NavigationStack { NotificationsPage(model: model) }
      case .account: AccountSettings(model: model)
      case .views: FavoritesPage(model: model)
      case .sessionActions: SessionActionsPage(model: model)
      case .machines: NavigationStack { MachinesPage(model: model) }
      case .repositories: NavigationStack { RepositoriesPage(model: model) }
      case .scheduler: SchedulerPage(model: model)
      case .agentAccounts: AgentAccountsPage(model: model)
      case .org(let id, "general"): OrgGeneralPage(model: model, organizationID: id) { page = .preferences }
      case .org(let id, "notes"): NotesPage(model: model, organizationID: id)
      case .org(let id, "members"): MembersPage(model: model, organizationID: id)
      case .org(let id, "repositories"): NavigationStack { RepositoriesPage(model: model, organizationID: id) }
      case .org(let id, "daemons"): NavigationStack { MachinesPage(model: model, organizationID: id) }
      case .org(let id, "billing"): BillingPage(model: model, organizationID: id)
      case .org(let id, "proof-pages"): NavigationStack { ReviewPagesPage(model: model, organizationID: id) }
      case .org(let id, "triggers"): NavigationStack { TriggersPage(model: model, organizationID: id) }
      case .org(let id, "webhooks"): NavigationStack { WebhooksPage(model: model, organizationID: id) }
      case .org(let id, let p): WebSettingsPage(path: "\(id)/settings/\(p)", model: model)
      }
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
