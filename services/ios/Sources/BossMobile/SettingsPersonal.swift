import BossApp
import BossClient
import BossCore
import BossCrash
import Sharing
import SwiftUI

struct PreferencesPage: View {
  @Bindable var model: AppModel
  @State private var sendsCrashReports = CrashReports.isOn

  var body: some View {
    SettingsForm("Preferences", lede: model.capabilities.contains(.accountSettings) ? "Signed in, these follow your account to the web." : nil) {
      Section(titled: "Sessions") {
        SetPicker(
          "Open a session on", "What shows first when it has both", selection: $model.opensOnReviewPage,
          options: [(true, "Review page"), (false, "Chats")])
        SetPicker("Ordering", selection: $model.ordering, options: SessionOrdering.allCases.map { ($0, $0.label) })
        SetPicker("Grouping", "A saved view keeps its own", selection: $model.grouping, options: ListGrouping.allCases.map { ($0, $0.label) })
        SetPicker(
          "Sub-sessions", "Under their parent, as rows of their own, or only counted", selection: $model.subSessions,
          options: SubSessions.allCases.map { ($0, $0.label) })
      }
      Section(titled: "Interface and theme") {
        SetPicker("Theme", selection: $model.theme, options: AppTheme.allCases.map { ($0, $0.label) })
        SetRow("Accent") { SetValue(text: "Bossanova blue") }
        NavigationLink(value: SettingsDestination.sessionActions) {
          RowWords(title: "Pinned session actions", detail: "The buttons in a session’s header on the web and the Mac app")
        }
      }
      Section(titled: "This iPhone") {
        SetToggle("Send crash reports", "Where the app failed, the iPhone’s model and its versions. Never your sessions, messages or files.", isOn: $sendsCrashReports)
          .onChange(of: sendsCrashReports) { CrashReports.isOn = sendsCrashReports }
      }
    }
  }
}

/// The signed-in person: name, email, the GitHub login their pull requests link to, and their
/// organizations.
struct ProfilePage: View {
  let model: AppModel
  @SharedReader(.organizations) var organizations
  @State private var draft = ""
  @State private var github = "…"
  @FocusState private var isNameFocused: Bool

  var email: String { if case .signedIn(let email) = model.account?.state { email } else { "" } }

  var body: some View {
    SettingsForm("Profile") {
      Section {
        HStack {
          Text("Name")
          TextField("Name", text: $draft).multilineTextAlignment(.trailing).focused($isNameFocused).submitLabel(.done).onSubmit(save)
            .foregroundStyle(Palette.secondary)
        }
        SetRow("Email") { SetValue(text: email) }
        SetRow("GitHub", "Links your sessions’ pull requests to you") { SetValue(text: github) }
      } footer: {
        FootNote("Your email is the one you sign in with; change it with your sign-in provider.")
      }
      if !organizations.isEmpty {
        Section(titled: "Organizations") {
          ForEach(organizations) { org in
            NavigationLink(value: SettingsDestination.org(org.id, "general")) { RowWords(title: org.name, detail: org.isOwner ? "Owner" : "Member") }
          }
        }
      }
      Section {
        NavigationLink { DeleteAccountPage(account: model.account) } label: { Text("Delete account").foregroundStyle(Token.red) }
      }
    }
    .onAppear { draft = model.account?.name ?? "" }
    .onChange(of: isNameFocused) { if !isNameFocused { save() } }
    .task {
      do { github = try await model.router.current.githubLogin() ?? "Not linked" } catch { github = "Could not be read" }
    }
  }

  func save() {
    let name = draft.trimmingCharacters(in: .whitespaces)
    guard let account = model.account, name != account.name else { return draft = model.account?.name ?? "" }
    guard (1...100).contains(name.count) else {
      draft = account.name
      model.banner = AppModel.Banner(text: "A name is 1 to 100 characters.", isError: true)
      return
    }
    Task {
      do { try await account.rename(name) } catch {
        model.banner = AppModel.Banner(text: "Your name could not be saved. \(error.localizedDescription)", isError: true)
      }
      draft = account.name
    }
  }
}

struct SessionActionsPage: View {
  @Bindable var model: AppModel

  var body: some View {
    SettingsForm("Session actions", lede: "Pinned actions show at the top of a session here, on the web and in the Mac app. On this iPhone Merge is always there, and a page you don’t pin is still in the ⋯ menu.") {
      Section {
        ForEach(SessionAction.allCases) { action in
          Toggle(isOn: Binding(get: { model.pinnedActions.contains(action.id) }, set: { model.setPin(action, $0) })) {
            if action == .details {
              IconRow(icon: .info, title: "Details", detail: SessionAction.chat.effect)
            } else {
              IconRow(icon: action.webIcon, title: action.label, detail: action.effect)
            }
          }
          .tint(Token.accent)
        }
      }
    }
  }
}

/// Whether this iPhone is notified, and each machine's desktop notifications.
struct NotificationsPage: View {
  @Bindable var model: AppModel
  @Environment(PushRegistration.self) private var push: PushRegistration?
  @Environment(\.openURL) private var openURL
  @SharedReader(.machines) var machines
  @State private var notifying: [String: Bool] = [:]

  var body: some View {
    SettingsForm("Notifications") {
      Section(titled: "This iPhone") {
        SetToggle(
          "Notify me when a session needs me", "Questions, fixes and reviews on your own computers",
          isOn: $model.notifyWhenNeeded)
        if model.notifyWhenNeeded, push?.isRefused == true {
          FootNote("Notifications for Bossanova are turned off in iOS Settings.")
          RowButton("Open iOS Settings") {
            if let url = URL(string: UIApplication.openNotificationSettingsURLString) { openURL(url) }
          }
        } else if model.notifyWhenNeeded {
          SetToggle(
            "Answer from the notification", "Shows the question and its answers on the Lock Screen",
            isOn: $model.answersFromNotification)
          SetToggle("Live status on the Lock Screen", "While something needs you", isOn: $model.showsLiveStatus)
        }
      }
      Section {
        if machines.isEmpty { NoRows($machines, "No computers yet.", model: model) }
        ForEach(machines) { m in
          NavigationLink { MachinePage(model: model, machine: m) } label: {
            RowWords(title: m.hostname, detail: notifying[m.id].map { "Desktop notifications \($0 ? "on" : "off")" } ?? (m.isOnline ? "Online" : "Offline"))
          }
          .disabled(!m.isOnline)
        }
      } header: {
        CardTitle("Computers")
      }
    }
    .task(id: machines.map(\.id)) {
      let backend = model.router.current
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
    SettingsForm("Views & favorites") {
      Section {
        if favorites.isEmpty { NoRows($favorites, "No favorites. Star a view to add it.", model: model) }
        ForEach(favorites.sortedByName(name), id: \.self) { target in
          HStack(spacing: Scale.sp12) {
            Image(web: .star, size: Scale.iconLg).foregroundStyle(Palette.star)
            Text(name(target))
            Spacer()
            Button("Remove") { remove(target) }.buttonStyle(.pill).accessibilityLabel("Remove \(name(target)) from favorites")
          }
          .swipeActions(allowsFullSwipe: false) { Button { remove(target) } label: { Label(menu: "Remove", .x) }.tint(Token.redFill) }
        }
      } header: {
        CardTitle("Favorites")
      } footer: {
        FootNote("Favorites show in the sidebar.")
      }
    }
  }

  func remove(_ target: String) {
    model.write {
      try await $0.removeFavorite(target)
      try? await $favorites.load()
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
