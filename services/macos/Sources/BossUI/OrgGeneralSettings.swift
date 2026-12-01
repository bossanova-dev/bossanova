import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// An organization's General page, as the web's: its name and the caller's role, whether members
/// share sessions, and, outside a personal organization, leaving it or (for owners) deleting it.
/// Members see the settings without being able to change them.
struct OrgGeneralPage: View {
  let model: AppModel
  let organizationID: String
  /// Called once the caller has left or deleted it, so Settings can move off its pages.
  let exited: () -> Void
  @SharedReader(.organizations) var organizations
  @Dependency(\.backend) var router
  @State var draft = ""
  @State var error: String?
  @State var exit: Exit?
  @State var typed = ""
  @FocusState var isNameFocused: Bool

  enum Exit: Identifiable { case leave, delete; var id: Self { self } }

  var org: Organization? { organizations.first { $0.id == organizationID } }

  var body: some View {
    Form {
      if let org {
        if !org.isOwner {
          Text("You are a member of \(org.name). Only owners can change these settings.").foregroundStyle(Palette.secondary)
        }
        Section("General") {
          LabeledContent {
            if org.isOwner {
              TextField("Name", text: $draft)
                .labelsHidden()
                .multilineTextAlignment(.trailing)
                .frame(maxWidth: 240)
                .focused($isNameFocused)
                .onSubmit { rename(org) }
                .onChange(of: isNameFocused) { if !isNameFocused { rename(org) } }
            } else {
              Text(org.name)
            }
          } label: {
            Text("Name")
            Text("Shown in the sidebar and on invitations")
          }
          LabeledContent("Your role", value: org.isOwner ? "Owner" : "Member")
          LabeledContent("Members", value: "\(org.memberCount)")
        }
        Section("Sessions") {
          if org.isOwner {
            Toggle(isOn: Binding(get: { org.isMemberSessionSharingEnabled }, set: { setSharing(org, $0) })) {
              Text("Share sessions with members")
              Text("Members can see and open each other’s sessions")
            }
          } else {
            LabeledContent {
              Text(org.isMemberSessionSharingEnabled ? "On" : "Off")
            } label: {
              Text("Share sessions with members")
              Text("Members can see and open each other’s sessions")
            }
          }
        }
        if let error { Text(error).foregroundStyle(Color.bossDanger) }
        // The server refuses both on a personal organization, so it shows neither.
        if !org.isPersonal {
          Section("Danger zone") {
            LabeledContent {
              Button("Leave…") { exit = .leave }
            } label: {
              Text("Leave organization")
              Text("You lose access to its sessions")
            }
            if org.isOwner {
              LabeledContent {
                Button("Delete…", role: .destructive) { exit = .delete }
              } label: {
                Text("Delete organization")
                Text("Deletes its settings, schedules and webhooks")
              }
            }
          }
        }
      } else {
        Text("This organization is no longer in your account.").foregroundStyle(Palette.secondary)
      }
    }
    .tokenForm()
    .navigationTitle(org?.name ?? "General")
    .onAppear { draft = org?.name ?? "" }
    .onChange(of: org?.name) { if !isNameFocused { draft = org?.name ?? "" } }
    .tokenSheet(item: $exit) { action in
      if let org { exitSheet(action, org) }
    }
  }

  func exitSheet(_ action: Exit, _ org: Organization) -> some View {
    VStack(alignment: .leading, spacing: 12) {
      Text(action == .leave ? "Leave \(org.name)?" : "Delete \(org.name)?").font(.headline)
      Text(
        action == .leave
          ? "You lose access to its sessions, settings and schedules. An owner can invite you back."
          : "Its settings, members, schedules, triggers, webhooks and notes are deleted. Repositories and pull requests stay on GitHub."
      )
      .fixedSize(horizontal: false, vertical: true)
      if action == .delete {
        TextField("Type \(org.name) to confirm", text: $typed).textFieldStyle(.roundedBorder)
      }
      if let error { Text(error).foregroundStyle(Color.bossDanger) }
      HStack {
        Spacer()
        Button("Cancel") {
          exit = nil
          typed = ""
        }
        .keyboardShortcut(.cancelAction)
        Button(action == .leave ? "Leave Organization" : "Delete Organization", role: .destructive) { run(action, org) }
          .keyboardShortcut(.defaultAction)
          .disabled(action == .delete && typed != org.name)
      }
    }
    .padding(20)
    .frame(width: 420)
  }

  func rename(_ org: Organization) {
    let name = draft.trimmingCharacters(in: .whitespaces)
    guard name != org.name else { return }
    guard !name.isEmpty else {
      draft = org.name
      return
    }
    Task {
      do {
        try await router.current.renameOrganization(id: org.id, name: name)
        error = nil
        try? await $organizations.load()
      } catch {
        draft = org.name
        self.error = "The name could not be saved. \(error.localizedDescription)"
      }
    }
  }

  func setSharing(_ org: Organization, _ on: Bool) {
    Task {
      do {
        try await router.current.setMemberSessionSharing(organizationID: org.id, on)
        error = nil
        try? await $organizations.load()
      } catch {
        self.error = error.localizedDescription
      }
    }
  }

  func run(_ action: Exit, _ org: Organization) {
    Task {
      do {
        if action == .leave {
          try await router.current.leaveOrganization(id: org.id)
        } else {
          try await router.current.deleteOrganization(id: org.id)
        }
        error = nil
        exit = nil
        typed = ""
        model.banner = .init(text: action == .leave ? "You left \(org.name)" : "\(org.name) deleted", isError: false)
        exited()
        try? await $organizations.load()
      } catch {
        // The server's own reason: the last owner, members or a subscription still in place.
        self.error = error.localizedDescription
      }
    }
  }
}
