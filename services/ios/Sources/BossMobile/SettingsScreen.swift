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
      List {
        Group {
          group("Personal", SettingsPages.personal(model))
          group("Machines", SettingsPages.machines)
          if model.capabilities.contains(.organizations) {
            ForEach(organizations) { org in
              group(org.isOwner ? org.name : "\(org.name) · member", SettingsPages.organization(org), also: org.name)
            }
            if matches("New organization") { group("", [.init(page: .newOrganization, label: "New organization", icon: .plus)]) }
          }
          if let account = model.account, search.isEmpty { AccountSection(account: account) { dismiss() } }
        }
        .listRowBackground(Palette.card)
      }
      .tokenGround()
      .searchable(text: $search, prompt: "Search settings")
      .navigationTitle("Settings")
      .toolbarTitleDisplayMode(.inline)
      .toolbar { ToolbarItem(placement: .cancellationAction) { CloseButton { dismiss() } } }
      .navigationDestination(for: SettingsDestination.self) { SettingsPageView(page: $0, model: model, path: $path) }
    }
    .tint(Token.accent)
    .preferredColorScheme(model.theme.colorScheme)
    .overlay(alignment: .top) { BannerHost(model: model) }
    .onChange(of: model.requestedSettingsPage, initial: true) {
      guard let page = model.requestedSettingsPage else { return }
      model.requestedSettingsPage = nil
      path = [page]
    }
  }

  var query: String { search.trimmingCharacters(in: .whitespaces).lowercased() }
  func matches(_ texts: String...) -> Bool { query.isEmpty || texts.contains { $0.lowercased().contains(query) } }

  @ViewBuilder func group(_ title: String, _ entries: [SettingsPages.Entry], also: String = "") -> some View {
    let shown = entries.filter { matches($0.label, also) }
    if !shown.isEmpty {
      Section(title) {
        ForEach(shown, id: \.page) { e in
          NavigationLink(value: e.page) {
            HStack(spacing: Scale.sp12) {
              Image(web: e.icon, size: Scale.fs18).foregroundStyle(Palette.secondary).frame(width: 24)
              Text(e.label).font(Face.body).foregroundStyle(Palette.title)
            }
          }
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
      Entry(page: .notifications, label: "Notifications", icon: .bell),
      account || model.account != nil ? Entry(page: .security, label: "Security & access", icon: .key) : nil,
      Entry(page: .agentAccounts, label: "Agent accounts", icon: .sparkle),
      Entry(page: .sessionActions, label: "Session actions", icon: .pin),
      Entry(page: .views, label: "Views & favorites", icon: .layers),
    ].compactMap { $0 }
  }

  static let machines = [
    Entry(page: .machines, label: "Daemons", icon: .device), Entry(page: .repositories, label: "Repositories", icon: .repo),
    Entry(page: .scheduler, label: "Scheduler", icon: .clock),
  ]

  /// Members see neither Webhooks nor Billing.
  static func organization(_ o: Organization) -> [Entry] {
    let pages: [(String, String, WebIconName)] = [
      ("general", "General", .gear), ("members", "Members", .members), ("repositories", "Repositories", .repo),
      ("daemons", "Daemons", .device), ("scheduler", "Scheduler", .clock), ("triggers", "Triggers", .bolt),
      ("webhooks", "Webhooks", .link), ("proof-pages", "Review pages", .proof), ("notes", "Notes", .pencil),
      ("billing", "Billing", .card),
    ]
    return pages.filter { o.isOwner || ($0.0 != "webhooks" && $0.0 != "billing") }
      .map { Entry(page: .org(o.id, $0.0), label: $0.1, icon: $0.2) }
  }

  nonisolated static func named(_ name: String) -> SettingsDestination? {
    let all: [String: SettingsDestination] = [
      "preferences": .preferences, "profile": .profile, "security": .security, "notifications": .notifications, "views": .views,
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
    case .preferences: PreferencesPage(model: model, path: $path)
    case .profile, .account: ProfilePage(model: model, path: $path)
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

private struct AccountSection: View {
  let account: AccountModel
  let done: () -> Void
  @State private var isAsking = false

  var body: some View {
    if case .signedIn(let email) = account.state {
      Section {
        Button("Sign out", role: .destructive) { isAsking = true }.font(Face.body).foregroundStyle(Token.red)
      } footer: {
        FootNote("Signed in as \(email)")
      }
      .confirmationDialog("Sign out of Bossanova?", isPresented: $isAsking, titleVisibility: .visible) {
        Button("Sign out", role: .destructive) {
          done()
          account.signOut()
        }
      } message: {
        Text("Your sessions keep running on their machines.")
      }
    }
  }
}

// MARK: - Parts

/// A settings page: a form on the web's ground under its title.
struct SettingsForm<Content: View>: View {
  let title: String
  var lede: String?
  @ViewBuilder let content: Content

  init(_ title: String, lede: String? = nil, @ViewBuilder content: () -> Content) {
    self.title = title
    self.lede = lede
    self.content = content()
  }

  var body: some View {
    Form {
      Group {
        if let lede, !lede.isEmpty {
          Section {} header: { Text(lede).font(Face.small).foregroundStyle(Palette.secondary) }
        }
        content.listRowBackground(Palette.card)
      }
    }
    .font(Face.body)
    .contentMargins(.top, Scale.sp8, for: .scrollContent)
    .tokenForm()
    .navigationTitle(title)
    .toolbarTitleDisplayMode(.inline)
  }
}

/// The words under a group, as quiet as the ones that open a page.
struct FootNote: View {
  let words: String
  init(_ words: String) { self.words = words }
  var body: some View { Text(words).font(Face.small).foregroundStyle(Palette.secondary) }
}

/// A row: what it is over a quiet description, then its control.
struct SetRow<Control: View>: View {
  let title: String
  var detail: String?
  @ViewBuilder let control: Control

  init(_ title: String, _ detail: String? = nil, @ViewBuilder control: () -> Control) {
    self.title = title
    self.detail = detail
    self.control = control()
  }

  var body: some View {
    HStack(spacing: Scale.sp12) {
      RowWords(title: title, detail: detail)
      Spacer(minLength: Scale.sp8)
      control
    }
  }
}

struct RowWords: View {
  let title: String
  var detail: String?

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Text(title).foregroundStyle(Palette.title)
      if let detail, !detail.isEmpty { Text(detail).font(Face.mini).foregroundStyle(Palette.secondary) }
    }
    .padding(.vertical, Scale.sp3)
  }
}

struct SetToggle: View {
  let title: String
  var detail: String?
  @Binding var isOn: Bool

  init(_ title: String, _ detail: String? = nil, isOn: Binding<Bool>) {
    self.title = title
    self.detail = detail
    _isOn = isOn
  }

  var body: some View { Toggle(isOn: $isOn) { RowWords(title: title, detail: detail) }.tint(Token.accent) }
}

struct SetValue: View {
  let text: String
  var body: some View { Text(text).foregroundStyle(Palette.secondary).multilineTextAlignment(.trailing).textSelection(.enabled) }
}

/// A coloured dot and its word.
struct StatusDot: View {
  let text: String
  let intent: DisplayIntent

  var color: Color {
    switch intent {
    case .success: Token.green
    case .warning: Token.orange
    case .danger: Token.red
    case .info: Token.accentTint
    case .muted, .unspecified: Palette.tertiary
    }
  }

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Circle().fill(color).frame(width: Scale.sp8, height: Scale.sp8)
      if !text.isEmpty { Text(text).font(Face.small).foregroundStyle(Palette.secondary) }
    }
    .fixedSize()
  }
}

/// A line where a list has nothing, is loading, or could not be read.
struct ListNote: View {
  let text: String
  var body: some View { if !text.isEmpty { Text(text).font(Face.small).foregroundStyle(Palette.secondary) } }
}

/// A command to run on a machine: a tap copies it.
struct CommandRow: View {
  let title: String
  let detail: String
  let command: String
  let model: AppModel

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      RowWords(title: title, detail: detail)
      CopyValue(text: command, value: command, model: model)
        .font(Face.monoMini)
        .foregroundStyle(Palette.body)
        .padding(.horizontal, Scale.sp12)
        .padding(.vertical, Scale.sp4)
        .background(RoundedRectangle(cornerRadius: Scale.rXl, style: .continuous).fill(Token.codeBg))
    }
    .padding(.vertical, Scale.sp4)
  }
}

/// A secret shown once, with Copy and Done.
struct SecretRow: View {
  let title: String
  let detail: String
  let value: String
  let model: AppModel
  let done: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      RowWords(title: title, detail: detail)
      Text(value).font(Face.monoMini).textSelection(.enabled).privacySensitive()
        .padding(Scale.sp12).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Scale.rXl).fill(Token.codeBg))
      HStack(spacing: Scale.sp8) {
        Button("Copy") { model.copy(value) }.buttonStyle(.pillPrimary)
        Button("Done", action: done).buttonStyle(.pill)
      }
    }
    .padding(.vertical, Scale.sp4)
  }
}

/// A page with no native screen: it opens on the web, signed in as the same account.
struct WebPage: View {
  let title: String
  let path: String
  let model: AppModel

  var body: some View {
    EmptyNote(title: title, message: "This page opens in your browser.", icon: .globe) {
      Button("Open in browser") { model.openExternal(model.webURL(path)) }.buttonStyle(.pillPrimary)
    }
    .background(Palette.content.ignoresSafeArea())
    .navigationTitle(title)
    .toolbarTitleDisplayMode(.inline)
  }
}

enum Day {
  /// "Dec 1" this year, "Dec 1, 2025" before.
  static func short(_ d: Date) -> String {
    let isThisYear = Calendar.current.isDate(d, equalTo: Date(), toGranularity: .year)
    return d.formatted(isThisYear ? .dateTime.month(.abbreviated).day() : .dateTime.month(.abbreviated).day().year())
  }
}

extension AppModel {
  /// Runs a settings write, then says so, or says why it failed.
  func write(_ done: String? = nil, _ body: @escaping @MainActor (any BossBackend) async throws -> Void) {
    Task {
      do {
        try await body(router.current)
        if let done { banner = Banner(text: done, isError: false) }
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    }
  }
}
