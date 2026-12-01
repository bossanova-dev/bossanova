import AppKit
import BossClient
import BossCore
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
  @State var error: String?
  @FocusState var isNameFocused: Bool

  var account: AccountModel? { model.account }
  var email: String {
    if case .signedIn(let email) = account?.state { return email }
    return ""
  }

  var body: some View {
    Form {
      Section("General") {
        LabeledContent("Avatar") {
          Text(String((account?.name.isEmpty == false ? account!.name : email).prefix(1)).uppercased())
            .font(.headline)
            .foregroundStyle(Palette.onAccent)
            .frame(width: 28, height: 28)
            .background(Circle().fill(Color.bossAccent))
        }
        LabeledContent {
          TextField("Name", text: $draft)
            .labelsHidden()
            .multilineTextAlignment(.trailing)
            .frame(maxWidth: 240)
            .focused($isNameFocused)
            .disabled(isSaving)
            .onSubmit(save)
            .onChange(of: isNameFocused) { if !isNameFocused { save() } }
        } label: {
          Text("Name")
          Text("Synced from your sign-in provider")
        }
        if let error {
          Text(error).foregroundStyle(Color.bossDanger)
        }
        LabeledContent {
          Text(email).textSelection(.enabled)
        } label: {
          Text("Email")
          Text("Used to sign in; change it with your sign-in provider")
        }
        LabeledContent {
          switch github {
          case nil: Text("…")
          case .success(let login?): Text(login)
          case .success(nil): Text("Not linked")
          case .failure: Text("Could not be read")
          }
        } label: {
          Text("GitHub")
          Text("Links your sessions’ pull requests to you")
        }
      }
      if !organizations.isEmpty {
        Section("Organizations") {
          ForEach(organizations) { org in
            LabeledContent(org.name, value: org.isOwner ? "Owner" : "Member")
          }
        }
      }
    }
    .tokenForm()
    .navigationTitle("Profile")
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
      error = "A name is 1 to 100 characters."
      return
    }
    error = nil
    isSaving = true
    Task {
      do {
        try await account.rename(name)
        draft = account.name
      } catch {
        draft = account.name
        self.error = "Your name could not be saved. \(error.localizedDescription)"
      }
      isSaving = false
    }
  }
}

/// Pins session actions beside a session's More actions menu, as the web's Session actions page.
struct SessionActionsPage: View {
  @Bindable var model: AppModel

  var body: some View {
    Form {
      Section {
        ForEach(SessionAction.allCases) { action in
          Toggle(isOn: Binding(
            get: { model.pinnedActions.contains(action.id) },
            set: { model.setPin(action, $0) })
          ) {
            Label {
              Text(action.label)
            } icon: {
              Image(web: action.webIcon).frame(width: 20)
            }
            Text(action.effect)
          }
        }
      } header: {
        Text("Actions")
      } footer: {
        Text(model.capabilities.contains(.accountSettings)
          ? "Pinned actions show beside a session's More actions menu, on the sessions they apply to. Your pins follow your account to the web."
          : "Pinned actions show beside a session's More actions menu, on the sessions they apply to.")
      }
    }
    .tokenForm()
    .navigationTitle("Session actions")
  }
}

struct PreferencesPage: View {
  @Bindable var model: AppModel

  var body: some View {
    Form {
      Section("Sessions") {
        Picker("Open a session on", selection: $model.opensOnReviewPage) {
          Text("Review page, if it has one").tag(true)
          Text("Chats").tag(false)
        }
        Picker("Ordering", selection: $model.ordering) {
          ForEach(SessionOrdering.allCases, id: \.self) { Text($0.label).tag($0) }
        }
        Toggle("Show idle sessions", isOn: $model.showIdle)
        Picker("Board or list", selection: $model.layout) {
          ForEach(SessionsLayout.allCases, id: \.self) { Text($0.label).tag($0) }
        }
      }
      Section {
        Picker("Interface theme", selection: $model.theme) {
          ForEach(AppTheme.allCases, id: \.self) { Text($0.label).tag($0) }
        }
        LabeledContent("Accent", value: "Bossanova blue")
        LabeledContent("App icon") { AppIconPicker() }
      } header: {
        Text("Interface and theme")
      } footer: {
        if model.capabilities.contains(.accountSettings) {
          Text("Signed in, these follow your account to the web.")
        }
      }
    }
    .tokenForm()
    .navigationTitle("Preferences")
  }
}

struct NotificationsPage: View {
  @Bindable var model: AppModel
  @SharedReader(.machines) var machines
  @Dependency(\.backend) var router
  /// Each machine's desktop notifications, filled in as it answers.
  @State var notifying: [String: Bool] = [:]

  var body: some View {
    Form {
      Section("This Mac") {
        Toggle("Notify me when a session needs me", isOn: $model.notifyWhenNeeded)
        if model.capabilities.contains(.organizations) {
          Toggle(isOn: $model.notifyAllOrganizations) {
            Text("Include sessions from all organizations")
            Text("Otherwise only the organization the list is narrowed to")
          }
          .disabled(!model.notifyWhenNeeded)
        }
        Button("Open Notification Settings…") {
          NSWorkspace.shared.open(URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension")!)
        }
      }
      Section("Machines") {
        if machines.isEmpty { Text("No machines yet.").foregroundStyle(Palette.secondary) }
        ForEach(machines) { m in
          NavigationLink {
            MachineSettingsPage(model: model, machine: m)
          } label: {
            LabeledContent {
              Text(notifying[m.id].map { "Desktop notifications \($0 ? "on" : "off")" } ?? (m.isOnline ? "Online" : "Offline"))
                .foregroundStyle(Palette.secondary)
            } label: {
              Label(m.hostname, web: .device)
            }
          }
          .disabled(!m.isOnline)
        }
      }
    }
    .tokenForm()
    .navigationTitle("Notifications")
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
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @SharedReader(.organizations) var organizations

  var body: some View {
    Form {
      Section("Favorites") {
        if favorites.isEmpty {
          Text("No favorites. Star a view to add it.").foregroundStyle(Palette.secondary)
        }
        ForEach(favorites.sortedByName(name), id: \.self) { target in
          HStack {
            Label(name(target), web: .star)
            Spacer()
            Button("Remove") {
              Task {
                try? await model.router.current.removeFavorite(target)
                try? await $favorites.load()
              }
            }
          }
        }
      }
    }
    .tokenForm()
    .navigationTitle("Views & favorites")
  }

  func name(_ target: String) -> String {
    if let v = BuiltinView(target: target) { return v.label }
    if let q = QuickSelection(target: target) {
      return model.quickName(q, names: model.facetNames(repositories: repositories, machines: machines, organizations: organizations))
    }
    return "Saved view"
  }
}
