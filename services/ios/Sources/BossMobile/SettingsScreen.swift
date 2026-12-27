import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// Settings as the web's phone lays them out: the pages in groups under a search, Personal first,
/// then the daemons, then each organization's; a tap pushes the page.
struct SettingsScreen: View {
  @Bindable var model: AppModel
  @SharedReader(.organizations) var organizations
  @Environment(\.dismiss) private var dismiss
  @State private var path: [SettingsDestination] = []
  @State private var search = ""

  var body: some View {
    NavigationStack(path: $path) {
      TokenForm {
        group("Personal", SettingsPages.personal(model))
        group("Your computers", SettingsPages.machines)
        if model.capabilities.contains(.organizations) {
          ForEach(organizations) { org in
            group(heading(org), SettingsPages.organization(org), also: org.name)
          }
          if matches("New organization") { group("", [.init(page: .newOrganization, label: "New organization", icon: .plus)]) }
        }
        if let account = model.account, search.isEmpty { AccountSection(account: account) { dismiss() } }
        if search.isEmpty { VersionNote() }
      }
      .searchable(text: $search, prompt: "Search settings")
      .navigationTitle("Settings")
      .toolbarTitleDisplayMode(.inline)
      .toolbar { ToolbarItem(placement: .cancellationAction) { CloseButton { dismiss() } } }
      .navigationDestination(for: SettingsDestination.self) { SettingsPageView(page: $0, model: model, path: $path) }
    }
    .tint(Token.accent)
    .preferredColorScheme(model.theme.colorScheme)
    .overlay(alignment: .top) { BannerHost(model: model, isRoot: false) }
    .onChange(of: model.requestedSettingsPage, initial: true) {
      guard let page = model.requestedSettingsPage else { return }
      model.requestedSettingsPage = nil
      path = [page]
    }
  }

  /// An organization's name; one named as the first group is says it is an organization.
  func heading(_ org: Organization) -> String {
    let name = org.name == "Personal" ? "Personal organization" : org.name
    return org.isOwner ? name : "\(name) · member"
  }

  var query: String { search.trimmingCharacters(in: .whitespaces).lowercased() }
  func matches(_ texts: String...) -> Bool { query.isEmpty || texts.contains { $0.lowercased().contains(query) } }

  @ViewBuilder func group(_ title: String, _ entries: [SettingsPages.Entry], also: String = "") -> some View {
    let shown = entries.filter { matches($0.label, also) }
    if !shown.isEmpty {
      Section(titled: title) {
        ForEach(shown, id: \.page) { e in
          NavigationLink(value: e.page) { IconRow(icon: e.icon, title: e.label) }
        }
      }
    }
  }
}

/// Which pages there are, in the web's order.
@MainActor
enum SettingsPages {
  struct Entry {
    let page: SettingsDestination
    let label: String
    let icon: WebIconName
  }

  static func personal(_ model: AppModel) -> [Entry] {
    let account = model.capabilities.contains(.accountSettings)
    return [
      Entry(page: .preferences, label: "Preferences", icon: .display),
      account ? Entry(page: .profile, label: "Profile", icon: .user) : nil,
      model.devices != nil || model.account != nil ? Entry(page: .devices, label: "Devices", icon: .device) : nil,
      Entry(page: .notifications, label: "Notifications", icon: .bell),
      account || model.account != nil ? Entry(page: .security, label: "Security & access", icon: .key) : nil,
      Entry(page: .agentAccounts, label: "Agent accounts", icon: .sparkle),
      Entry(page: .sessionActions, label: "Session actions", icon: .pin),
      Entry(page: .views, label: "Views & favorites", icon: .layers),
    ].compactMap { $0 }
  }

  static let machines = [
    Entry(page: .machines, label: "Computers", icon: .computer), Entry(page: .repositories, label: "Repositories", icon: .repo),
    Entry(page: .scheduler, label: "Scheduler", icon: .clock),
  ]

  /// Members see neither Webhooks nor Billing.
  static func organization(_ o: Organization) -> [Entry] {
    let pages: [(String, String, WebIconName)] = [
      ("general", "General", .gear), ("members", "Members", .members), ("repositories", "Repositories", .repo),
      ("daemons", "Computers", .computer), ("scheduler", "Scheduler", .clock), ("triggers", "Triggers", .bolt),
      ("webhooks", "Webhooks", .link), ("proof-pages", "Review pages", .proof), ("notes", "Notes", .pencil),
      ("billing", "Billing", .card),
    ]
    return pages.filter { o.isOwner || ($0.0 != "webhooks" && $0.0 != "billing") }
      .map { Entry(page: .org(o.id, $0.0), label: $0.1, icon: $0.2) }
  }

  nonisolated static func named(_ name: String) -> SettingsDestination? {
    let all: [String: SettingsDestination] = [
      "preferences": .preferences, "profile": .profile, "security": .security, "devices": .devices, "notifications": .notifications, "views": .views,
      "actions": .sessionActions, "daemons": .machines, "repositories": .repositories, "scheduler": .scheduler, "accounts": .agentAccounts,
    ]
    return all[name]
  }
}

private struct SettingsPageView: View {
  let page: SettingsDestination
  let model: AppModel
  @Binding var path: [SettingsDestination]

  var body: some View {
    switch page {
    // The App Store updates this app, so it has no Updates page.
    case .preferences, .updates: PreferencesPage(model: model)
    case .profile, .account: ProfilePage(model: model)
    case .devices: DevicesPage(model: model)
    case .security: SecurityPage(model: model)
    case .notifications: NotificationsPage(model: model)
    case .views: FavoritesPage(model: model)
    case .sessionActions: SessionActionsPage(model: model)
    case .machines: DaemonsPage(model: model)
    case .repositories: RepositoriesPage(model: model)
    case .scheduler: SchedulerPage(model: model)
    case .agentAccounts: AgentAccountsPage(model: model)
    case .newOrganization: NewOrganizationPage(model: model, path: $path)
    case .org(let id, "general"): OrgGeneralPage(model: model, organizationID: id, path: $path)
    case .org(let id, "members"): MembersPage(model: model, organizationID: id) { path = [] }
    case .org(let id, "repositories"): RepositoriesPage(model: model, organizationID: id)
    case .org(let id, "daemons"): DaemonsPage(model: model, organizationID: id)
    case .org(let id, "scheduler"): SchedulerPage(model: model, organizationID: id)
    case .org(let id, "triggers"): TriggersPage(model: model, organizationID: id)
    case .org(let id, "webhooks"): WebhooksPage(model: model, organizationID: id)
    case .org(let id, "proof-pages"): ReviewPagesPage(model: model, organizationID: id)
    case .org(let id, "notes"): NotesPage(model: model, organizationID: id)
    case .org(let id, "billing"): BillingPage(model: model, organizationID: id)
    case .org(let id, let p): WebPage(title: p.capitalized, path: "\(id)/settings/\(p)", model: model)
    }
  }
}

/// Which build this is, as TestFlight names it.
private struct VersionNote: View {
  static let words: String = {
    let info = Bundle.main.infoDictionary
    let part = { (key: String) in info?[key] as? String ?? "?" }
    return "Version \(part("CFBundleShortVersionString")) (\(part("CFBundleVersion")))"
  }()

  var body: some View {
    Text(Self.words).font(Face.mini).foregroundStyle(Palette.secondary).textSelection(.enabled)
      .frame(maxWidth: .infinity)
      .listRowBackground(Color.clear)
  }
}

private struct AccountSection: View {
  let account: AccountModel
  let done: () -> Void
  @Environment(PushRegistration.self) private var push: PushRegistration?
  @State private var isAsking = false

  var body: some View {
    if case .signedIn(let email) = account.state {
      Section {
        RowButton("Sign out", isDanger: true) { isAsking = true }
      } footer: {
        FootNote("Signed in as \(email)")
      }
      .confirmationDialog("Sign out of Bossanova?", isPresented: $isAsking, titleVisibility: .visible) {
        Button("Sign out", role: .destructive) {
          done()
          Task {
            // While there is still an account to withdraw this phone from.
            await push?.withdraw()
            account.signOut()
          }
        }
      } message: {
        Text("Your sessions keep running on their machines.")
      }
    }
  }
}
