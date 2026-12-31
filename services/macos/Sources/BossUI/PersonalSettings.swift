import AppKit
import BossClient
import BossCore
import BossCrash
import Dependencies
import Sharing
import SwiftUI

/// The signed-in person: name (saved on Return or when the field loses focus), email, the GitHub
/// login their pull requests link to, and their organizations, as the web's Profile page.
struct ProfilePage: View {
  let model: AppModel
  @SharedReader(.organizations) var organizations
  @Dependency(\.backend) var router
  @State var draft = ""
  @State var isSaving = false
  @State var github: Result<String?, Error>?
  @FocusState var isNameFocused: Bool
  @Environment(\.openSettingsPage) var openPage

  var account: AccountModel? { model.account }
  var email: String {
    if case .signedIn(let email) = account?.state { return email }
    return ""
  }

  var initial: String { String((account?.name.isEmpty == false ? account!.name : email).prefix(1)).uppercased() }

  var githubText: String {
    switch github {
    case nil: "…"
    case .success(let login?): login
    case .success(nil): "Not linked"
    case .failure: "Could not be read"
    }
  }

  var body: some View {
    SettingsPage("Profile") {
      SettingsSection("General") {
        SettingsRow("Avatar", description: "From Gravatar for your email") {
          Text(initial)
            .font(.system(size: Scale.fsSmall, weight: .semibold))
            .foregroundStyle(Palette.title)
            .frame(width: Scale.hCtlLg, height: Scale.hCtlLg)
            .background(Circle().fill(Token.btnHover))
            .accessibilityHidden(true)
        }
        SettingsRow("Name", description: "Synced from your sign-in provider") {
          TextField("Name", text: $draft)
            .labelsHidden()
            .accessibilityLabel("Name")
            .focused($isNameFocused)
            .settingsField(isFocused: isNameFocused)
            .disabled(isSaving)
            .onSubmit(save)
            .onChange(of: isNameFocused) { if !isNameFocused { save() } }
        }
        SettingsRow("Email", description: "Used to sign in; change it with your sign-in provider") {
          SettingsValue(text: email)
        }
        SettingsRow("GitHub", description: "Links your sessions’ pull requests to you") {
          SettingsValue(text: githubText)
        }
      }
      if !organizations.isEmpty {
        SettingsSection("Organizations") {
          ForEach(organizations) { org in
            SettingsRow(org.name, description: org.isOwner ? "Owner" : "Member") {
              Button { openPage(.org(org.id, "general")) } label: {
                Text("Open")
                Image(web: .right, size: Scale.iconMd)
              }
              .ghostButton()
              .accessibilityLabel("Open \(org.name)")
            }
          }
        }
      }
      SettingsSection("Account") {
        SettingsNavLink(icon: .trash, title: "Delete account", description: "See what is deleted before you decide") { DeleteAccountPage(account: account) }
      }
    }
    .onAppear { draft = account?.name ?? "" }
    .task {
      do { github = .success(try await router.current.githubLogin()) } catch { github = .failure(error) }
    }
  }

  func save() {
    let name = draft.trimmingCharacters(in: .whitespaces)
    guard let account, !isSaving, name != account.name else {
      draft = account?.name ?? ""
      return
    }
    guard (1...100).contains(name.count) else {
      draft = account.name
      model.banner = AppModel.Banner(text: "A name is 1 to 100 characters.", isError: true)
      return
    }
    isSaving = true
    Task {
      do {
        try await account.rename(name)
        draft = account.name
      } catch {
        draft = account.name
        model.banner = AppModel.Banner(text: "Your name could not be saved. \(error.localizedDescription)", isError: true)
      }
      isSaving = false
    }
  }
}

/// Pins session actions beside a session's More actions menu, as the web's Session actions page.
struct SessionActionsPage: View {
  @Bindable var model: AppModel

  var body: some View {
    SettingsPage("Session actions") {
      SettingsSection("Actions") {
        ForEach(SessionAction.allCases) { action in
          SettingsRow(description: action.effect) {
            // The action's name reads as the row's description does, its icon before it.
            HStack(spacing: Scale.sp8) {
              Image(web: action.webIcon, size: Scale.iconLg)
              Text(action.label)
            }
            .font(.system(size: Scale.fsMini))
            .foregroundStyle(Palette.cardSecondary)
            // The web sets the name 3pt down in the title's line, which its 16pt icon makes taller.
            .padding(.top, Scale.sp3)
            .frame(minHeight: 22, alignment: .bottom)
          } control: {
            SettingsToggle(
              label: "Pin \(action.label)",
              isOn: Binding(get: { model.pinnedActions.contains(action.id) }, set: { model.setPin(action, $0) }))
          }
        }
      }
    }
  }
}

struct PreferencesPage: View {
  @Bindable var model: AppModel
  @State private var sendsCrashReports = CrashReports.isOn
  @Environment(\.openSettingsPage) var openPage

  var body: some View {
    SettingsPage("Preferences", lede: model.capabilities.contains(.accountSettings) ? "Signed in, these follow your account to the web." : nil) {
      SettingsSection("Sessions") {
        SettingsRow("Open a session on", description: "What a session shows first when it has a review page and chats") {
          SettingsSelect(
            label: "Open a session on", selection: $model.opensOnReviewPage,
            options: [(true, "Review page, if it has one"), (false, "Chats")])
        }
        SettingsRow("Grouping", description: "How the Sessions page groups sessions; a saved view keeps its own") {
          SettingsSelect(label: "Grouping", selection: $model.grouping, options: ListGrouping.allCases.map { ($0, $0.label) })
        }
        SettingsRow("Sub-sessions", description: "Under their parent, as rows of their own, or only counted") {
          SettingsSelect(
            label: "Sub-sessions", selection: $model.subSessions, options: SubSessions.allCases.map { ($0, $0.label) })
        }
        SettingsRow("Ordering", description: "Which sessions come first in the list") {
          SettingsSelect(label: "Ordering", selection: $model.ordering, options: SessionOrdering.allCases.map { ($0, $0.label) })
        }
        SettingsRow("Board or list", description: "How the Sessions page lays out by default") {
          SettingsSelect(label: "Board or list", selection: $model.layout, options: SessionsLayout.allCases.map { ($0, $0.label) })
        }
      }
      SettingsSection("Interface and theme") {
        SettingsRow("Interface theme", description: "Light, dark, or follow the system") {
          SettingsSelect(label: "Interface theme", selection: $model.theme, options: AppTheme.allCases.map { ($0, $0.label) })
        }
        SettingsRow("Accent") { SettingsValue(text: "Bossanova blue") }
        SettingsRow("App icon", description: "The icon in the Dock") { AppIconPicker() }
        SettingsRow("Pinned session actions", description: "The buttons in every session’s header") {
          Button("Customize") { openPage(.sessionActions) }.ghostButton()
        }
      }
      SettingsSection("This Mac") {
        SettingsRow(
          "Send crash reports", description: "Where the app failed, the Mac’s model and its versions. Never your sessions, messages or files."
        ) {
          SettingsToggle(label: "Send crash reports", isOn: $sendsCrashReports)
            .onChange(of: sendsCrashReports) { CrashReports.isOn = sendsCrashReports }
        }
      }
    }
  }
}

struct NotificationsPage: View {
  @Bindable var model: AppModel
  @SharedReader(.machines) var machines
  @Dependency(\.backend) var router
  /// Each machine's desktop notifications, filled in as it answers.
  @State var notifying: [String: Bool] = [:]

  var body: some View {
    SettingsPage("Notifications") {
      SettingsSection("This Mac") {
        SettingsRow("Notify me when a session needs me") {
          SettingsToggle(label: "Notify me when a session needs me", isOn: $model.notifyWhenNeeded)
        }
        if model.capabilities.contains(.organizations) {
          SettingsRow("Include sessions from all organizations", description: "Otherwise only the organization the list is narrowed to") {
            SettingsToggle(label: "Include sessions from all organizations", isOn: $model.notifyAllOrganizations)
              .disabled(!model.notifyWhenNeeded)
          }
        }
        SettingsRow("Answer from the notification", description: "Shows the agent’s question and its answers in the notification") {
          SettingsToggle(label: "Answer from the notification", isOn: $model.answersFromNotification)
            .disabled(!model.notifyWhenNeeded)
        }
        SettingsRow("System notifications", description: "Whether macOS shows Bossanova’s alerts, and how") {
          Button("Open Notification Settings…") {
            NSWorkspace.shared.open(URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension")!)
          }
          .ghostButton()
        }
      }
      SettingsSection("Computers") {
        if machines.isEmpty { SettingsEmptyRow($machines.emptyNote("No computers yet."), model: model) }
        ForEach(machines) { m in
          SettingsNavLink(
            icon: .computer, title: m.hostname,
            description: notifying[m.id].map { "Desktop notifications \($0 ? "on" : "off")" } ?? (m.isOnline ? "Online" : "Offline")
          ) {
            MachineSettingsPage(model: model, machine: m)
          }
          .disabled(!m.isOnline)
        }
      }
    }
    .task(id: machines.map(\.id)) {
      let backend = router.current
      await withTaskGroup(of: (String, Bool?).self) { group in
        for m in machines where m.isOnline {
          group.addTask { (m.id, try? await backend.machineSettings(machineID: m.id).isNotificationsEnabled) }
        }
        for await (id, on) in group { if let on { notifying[id] = on } }
      }
    }
  }
}

struct FavoritesPage: View {
  let model: AppModel
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @SharedReader(.organizations) var organizations

  var body: some View {
    SettingsPage("Views & favorites") {
      SettingsSection("Favorites") {
        ForEach(favorites.sortedByName(name), id: \.self) { target in
          SettingsRow(description: "In the sidebar") {
            HStack(spacing: Scale.sp6) {
              Image(web: .star, size: Scale.iconMd).foregroundStyle(Palette.star)
              Text(name(target))
            }
          } control: {
            Button("Remove") {
              Task {
                await model.attempt { try await model.router.current.removeFavorite(target) }
                try? await $favorites.load()
              }
            }
            .pillButton(small: true)
            .accessibilityLabel("Remove \(name(target)) from favorites")
          }
        }
        if favorites.isEmpty { SettingsEmptyRow($favorites.emptyNote("No favorites. Star a view to add it."), model: model) }
      }
    }
  }

  func name(_ target: String) -> String {
    if let v = BuiltinView(target: target) { return v.label }
    if let id = SavedView.id(fromTarget: target) { return savedViews.first { $0.id == id }?.name ?? "Saved view" }
    if let q = QuickSelection(target: target) {
      return model.quickName(q, names: model.facetNames(repositories: repositories, machines: machines, organizations: organizations))
    }
    return "Saved view"
  }
}
