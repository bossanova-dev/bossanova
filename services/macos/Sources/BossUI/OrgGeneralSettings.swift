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
  @SharedReader(.machines) var machines
  @SharedReader(.repositories) var repositories
  @SharedReader var jobs: [ScheduledJob]
  @Environment(\.openSettingsPage) var openPage
  @Dependency(\.backend) var router
  @State var draft = ""
  @State var error: String?
  @State var exit: Exit?
  @State var typed = ""
  @FocusState var isNameFocused: Bool

  init(model: AppModel, organizationID: String, exited: @escaping () -> Void) {
    self.model = model
    self.organizationID = organizationID
    self.exited = exited
    _jobs = model.capabilities.contains(.machineContent) ? SharedReader(.scheduledJobs) : SharedReader(value: [])
  }

  enum Exit: Identifiable { case leave, delete; var id: Self { self } }

  var org: Organization? { organizations.first { $0.id == organizationID } }

  var body: some View {
    Group {
      if let org {
        SettingsPage(org.name, lede: org.isOwner ? nil : "You are a member of \(org.name). Only owners can change these settings.") {
          general(org)
          SettingsSection("Sessions") {
            SettingsRow("Share sessions with members", description: "Members can see and open each other’s sessions") {
              if org.isOwner {
                SettingsToggle(
                  label: "Share sessions with members",
                  isOn: Binding(get: { org.isMemberSessionSharingEnabled }, set: { setSharing(org, $0) }))
              } else {
                SettingsValue(text: org.isMemberSessionSharingEnabled ? "On" : "Off")
              }
            }
          }
          inThisOrganization(org)
          // The server refuses both on a personal organization, so it shows neither.
          if !org.isPersonal { dangerZone(org) }
        }
      } else {
        SettingsPage("General") {
          SettingsGroup { SettingsEmptyRow(note: "This organization is no longer in your account.") }
        }
      }
    }
    .onAppear { draft = org?.name ?? "" }
    .onChange(of: org?.name) { if !isNameFocused { draft = org?.name ?? "" } }
    .onChange(of: error) { if let error, exit == nil { model.banner = .init(text: error, isError: true) } }
    .tokenSheet(item: $exit) { action in
      if let org { exitSheet(action, org) }
    }
  }

  func general(_ org: Organization) -> some View {
    SettingsSection("General") {
      SettingsRow("Name", description: "Shown in the sidebar and on invitations") {
        if org.isOwner {
          TextField("Name", text: $draft)
            .labelsHidden()
            .accessibilityLabel("Name")
            .focused($isNameFocused)
            .settingsField(isFocused: isNameFocused)
            .onSubmit { rename(org) }
            .onChange(of: isNameFocused) { if !isNameFocused { rename(org) } }
        } else {
          SettingsValue(text: org.name)
        }
      }
      SettingsRow("Your role") { RolePill(text: org.isOwner ? "Owner" : "Member", isMuted: !org.isOwner) }
    }
  }

  /// The organization's other pages, each with how many it holds.
  func inThisOrganization(_ org: Organization) -> some View {
    let machineIDs = Set(machines.filter { $0.organizationID == org.id }.map(\.id))
    let repos = repositories.filter { $0.organizationID == org.id }.count
    let schedules = SchedulerPage.jobs(jobs, in: org.id, repositories: repositories).count
    return SettingsSection("In this organization") {
      SettingsNavRow(
        icon: .members, title: "Members", description: "Invite people and set roles",
        value: Self.counted(org.memberCount, "member", "members")
      ) { openPage(.org(org.id, "members")) }
      SettingsNavRow(
        icon: .repo, title: "Repositories", description: "Repository settings and GitHub links",
        value: Self.counted(repos, "repository", "repositories")
      ) { openPage(.org(org.id, "repositories")) }
      SettingsNavRow(
        icon: .computer, title: "Computers", description: "Computers that run this organization’s sessions",
        value: Self.counted(machineIDs.count, "computer", "computers")
      ) { openPage(.org(org.id, "daemons")) }
      SettingsNavRow(
        icon: .clock, title: "Scheduler", description: "Runs that start on a schedule",
        value: model.capabilities.contains(.machineContent) ? Self.counted(schedules, "schedule", "schedules") : ""
      ) { openPage(.org(org.id, "scheduler")) }
    }
  }

  static func counted(_ n: Int, _ one: String, _ many: String) -> String { "\(n) \(n == 1 ? one : many)" }

  func dangerZone(_ org: Organization) -> some View {
    SettingsSection("Danger zone") {
      SettingsRow("Leave organization", description: "You lose access to its sessions") {
        Button("Leave") { exit = .leave }.pillButton(small: true)
      }
      if org.isOwner {
        SettingsRow("Delete organization", description: "Deletes its settings, schedules and webhooks") {
          Button("Delete…", role: .destructive) { exit = .delete }.pillButton(.danger, small: true)
        }
      }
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
        TextField("Type \(org.name) to confirm", text: $typed).settingsField(width: nil)
      }
      if let error { Text(error).foregroundStyle(Color.bossDanger) }
      HStack {
        Spacer()
        Button("Cancel") {
          exit = nil
          typed = ""
        }
        .pillButton()
        .keyboardShortcut(.cancelAction)
        Button(action == .leave ? "Leave Organization" : "Delete Organization", role: .destructive) { run(action, org) }
          .pillButton(.danger)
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
