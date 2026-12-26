import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

struct PreferencesPage: View {
  @Bindable var model: AppModel
  @Binding var path: [SettingsDestination]

  var body: some View {
    SettingsForm("Preferences", lede: model.capabilities.contains(.accountSettings) ? "Signed in, these follow your account to the web." : nil) {
      Section("Sessions") {
        Picker(selection: $model.opensOnReviewPage) {
          Text("Review page").tag(true)
          Text("Chats").tag(false)
        } label: { RowWords(title: "Open a session on", detail: "What shows first when it has both") }
        Picker("Ordering", selection: $model.ordering) { ForEach(SessionOrdering.allCases, id: \.self) { Text($0.label).tag($0) } }
        Picker(selection: $model.grouping) {
          ForEach(ListGrouping.allCases, id: \.self) { Text($0.label).tag($0) }
        } label: { RowWords(title: "Grouping", detail: "A saved view keeps its own") }
        Picker(selection: $model.subSessions) {
          ForEach(SubSessions.allCases, id: \.self) { Text($0.label).tag($0) }
        } label: { RowWords(title: "Sub-sessions", detail: "Under their parent, as rows of their own, or only counted") }
      }
      Section("Interface and theme") {
        Picker("Theme", selection: $model.theme) { ForEach(AppTheme.allCases, id: \.self) { Text($0.label).tag($0) } }
        SetRow("Accent") { SetValue(text: "Bossanova blue") }
        Button { path.append(.sessionActions) } label: {
          SetRow("Pinned session actions", "The buttons in a session’s header on the web and the Mac app") { Image(web: .right, size: Scale.iconMd).foregroundStyle(Palette.tertiary) }
        }
      }
    }
  }
}

/// The signed-in person: name, email, the GitHub login their pull requests link to, and their
/// organizations.
struct ProfilePage: View {
  let model: AppModel
  @Binding var path: [SettingsDestination]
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
        Section("Organizations") {
          ForEach(organizations) { org in
            Button { path.append(.org(org.id, "general")) } label: {
              SetRow(org.name, org.isOwner ? "Owner" : "Member") { Image(web: .right, size: Scale.iconMd).foregroundStyle(Palette.tertiary) }
            }
          }
        }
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
    SettingsForm("Session actions", lede: "Pinned actions show in a session’s header on the web and the Mac app. This app keeps them all under More.") {
      Section {
        ForEach(SessionAction.allCases) { action in
          Toggle(isOn: Binding(get: { model.pinnedActions.contains(action.id) }, set: { model.setPin(action, $0) })) {
            HStack(spacing: Scale.sp12) {
              Image(web: action.webIcon, size: Scale.fs18).foregroundStyle(Palette.secondary).frame(width: 24)
              RowWords(title: action.label, detail: action.effect)
            }
          }
          .tint(Token.accent)
        }
      }
    }
  }
}

/// Each machine's desktop notifications. This app sends none of its own yet.
struct NotificationsPage: View {
  let model: AppModel
  @SharedReader(.machines) var machines
  @State private var notifying: [String: Bool] = [:]

  var body: some View {
    SettingsForm("Notifications") {
      Section {
        if machines.isEmpty { ListNote(text: "No machines yet.") }
        ForEach(machines) { m in
          NavigationLink { MachinePage(model: model, machine: m) } label: {
            RowWords(title: m.hostname, detail: notifying[m.id].map { "Desktop notifications \($0 ? "on" : "off")" } ?? (m.isOnline ? "Online" : "Offline"))
          }
          .disabled(!m.isOnline)
        }
      } header: {
        Text("Machines")
      } footer: {
        FootNote("Bossanova doesn’t send notifications to this iPhone yet.")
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
        if favorites.isEmpty { ListNote(text: "No favorites. Star a view to add it.") }
        ForEach(favorites.sortedByName(name), id: \.self) { target in
          HStack(spacing: Scale.sp12) {
            Image(web: .star, size: Scale.iconLg).foregroundStyle(Palette.star)
            Text(name(target))
            Spacer()
            Button("Remove") { remove(target) }.buttonStyle(.pill).accessibilityLabel("Remove \(name(target)) from favorites")
          }
        }
      } header: {
        Text("Favorites")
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
