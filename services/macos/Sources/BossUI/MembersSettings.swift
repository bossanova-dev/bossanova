import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The organization's members, as the web's Members list: a search, a role filter, then the
/// active members and the invitations. Each row's menu is the web's member menu: owners set roles,
/// remove people and revoke invitations; everyone copies an email and leaves from their own row.
/// Inviting stays on the web.
struct MembersPage: View {
  let model: AppModel
  let organizationID: String
  /// Called once the caller has left, so Settings can move off the organization's pages.
  var exited: () -> Void = {}
  @SharedReader(.organizations) var organizations
  @State var members: [OrganizationMember] = []
  @State var error: String?
  @State var query = ""
  @State var role: String?
  @State var dialog: Dialog?
  @Dependency(\.date.now) var now

  /// The confirmation open over the page: removing a member, or leaving.
  enum Dialog: Identifiable {
    case remove(OrganizationMember)
    case leave

    var id: String {
      switch self {
      case .remove(let m): "remove:\(m.id)"
      case .leave: "leave"
      }
    }
  }

  static let columns = [
    SettingsColumn(title: "Name", weight: 3), SettingsColumn(title: "Email", weight: 2), SettingsColumn(title: "Role"),
    SettingsColumn(title: "Joined", weight: 0.8), SettingsColumn(title: "Last seen"), SettingsColumn(title: "", width: 44),
  ]

  var org: Organization? { organizations.first { $0.id == organizationID } }
  var orgName: String { org?.name ?? "this organization" }
  var isOwner: Bool { org?.isOwner ?? false }

  var callerEmail: String {
    if case .signedIn(let email) = model.account?.state { email } else { "" }
  }

  var shown: [OrganizationMember] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return members.filter { m in
      (q.isEmpty || "\(m.displayName) \(m.email)".lowercased().contains(q)) && (role == nil || Self.role(m) == role)
    }
  }

  static func role(_ m: OrganizationMember) -> String { m.isOwner ? "Owner" : "Member" }

  func menu(for m: OrganizationMember) -> MemberMenu {
    MemberMenu(
      member: m, isCaller: m.isCaller(email: callerEmail), canManage: isOwner, canLeave: !(org?.isPersonal ?? true),
      ownerCount: OrganizationMember.activeOwnerCount(members))
  }

  var body: some View {
    SettingsListPage("Members") {
      SettingsTools(placeholder: "Search by name or email", query: $query) {
        SettingsListFilter(allLabel: "All", options: ["Owner", "Member"], selection: $role)
      } actions: {
        if isOwner {
          Button("Invite") { openWeb() }.pillButton(.accent)
        }
      }
    } content: {
      if let error {
        SettingsListEmpty(text: error, retry: reload)
      } else if members.isEmpty {
        // Whoever reads the list is on it, so an empty one is not read yet.
        SettingsListEmpty(text: "Loading members…")
      }
      if error == nil, shown.isEmpty, !members.isEmpty { SettingsListEmpty(text: "No members match.") }
      if !shown.isEmpty {
        SettingsTable(
          columns: Self.columns,
          bands: [
            SettingsBand(label: "Active", rows: shown.filter { !$0.isInvited }),
            SettingsBand(label: "Invited", rows: shown.filter(\.isInvited)),
          ]
        ) { m in
          nameCell(m)
          SettingsCell(text: m.email)
          RolePill(text: Self.role(m), isMuted: m.isInvited || !m.isOwner)
          SettingsCell(text: m.joinedAt.map { SettingsDate.monthDay($0, now: now) } ?? "")
          lastSeen(m)
          RowMenuButton(label: "Open menu for \(m.displayName)") { menuItems(m) }
        }
      }
    }
    .task(id: organizationID) { await reload() }
    .tokenSheet(item: $dialog) { dialog in confirmation(dialog) }
  }

  @ViewBuilder func nameCell(_ m: OrganizationMember) -> some View {
    if m.isInvited {
      SettingsNameCell(avatar: .icon(.user), title: m.email, sub: m.isInviteAccepted ? "Accepted, waiting for sign-in" : "Invitation sent")
    } else {
      SettingsNameCell(avatar: .letter(m.displayName), title: m.displayName, sub: String(m.email.split(separator: "@").first ?? ""))
    }
  }

  /// When the member was last seen; an invitation's place holds Revoke for an owner instead.
  @ViewBuilder func lastSeen(_ m: OrganizationMember) -> some View {
    if m.isInvited {
      if isOwner && m.isRevocable {
        Button("Revoke") { revoke(m) }.ghostButton().accessibilityLabel("Revoke the invitation to \(m.email)")
      } else {
        SettingsCell(text: "")
      }
    } else {
      SettingsCell(text: m.lastSeenAt.map { "\(RelativeTime.since($0, now: now)) ago" } ?? "")
    }
  }

  @ViewBuilder func menuItems(_ m: OrganizationMember) -> some View {
    let menu = menu(for: m)
    if !menu.roles.isEmpty {
      MenuSectionTitle("Role")
      ForEach(menu.roles, id: \.isOwner) { r in
        MenuCheckRow(r.title, isOn: r.isCurrent) { if !r.isCurrent { setRole(m, isOwner: r.isOwner) } }
          .disabled(r.refusal != nil)
          .help(r.refusal ?? "")
      }
      MenuSeparator()
    }
    Button("Copy Email") { copyEmail(m) }
    if let exit = menu.exit {
      MenuSeparator()
      Button(exit.title(organization: orgName), role: exit == .leave ? nil : .destructive) {
        switch exit {
        case .leave: dialog = .leave
        case .remove: dialog = .remove(m)
        case .revoke: revoke(m)
        }
      }
    }
  }

  /// The web's confirmations: removing a member, and leaving the organization.
  @ViewBuilder func confirmation(_ dialog: Dialog) -> some View {
    switch dialog {
    case .remove(let m):
      SettingsConfirmSheet(
        title: "Remove \(m.displayName) from \(orgName)?",
        message: "They lose access to \(orgName)’s sessions. Sessions they started stay.",
        confirmLabel: "Remove Member"
      ) {
        try await model.router.current.removeMember(organizationID: organizationID, m)
        model.banner = .init(text: "\(m.displayName) removed from \(orgName)", isError: false)
        await reload()
      }
    case .leave:
      SettingsConfirmSheet(
        title: "Leave \(orgName)?",
        message: "You lose access to its sessions, settings and schedules. An owner can invite you back.",
        confirmLabel: "Leave Organization"
      ) {
        let name = orgName
        try await model.router.current.leaveOrganization(id: organizationID)
        model.banner = .init(text: "You left \(name)", isError: false)
        exited()
        try? await $organizations.load()
      }
    }
  }

  func reload() async {
    do {
      members = try await model.router.current.members(organizationID: organizationID)
      error = nil
    } catch {
      self.error = error.localizedDescription
    }
  }

  /// Runs a member change and tells its outcome; a refusal is the server's own reason.
  func report(_ done: String, _ work: @escaping @MainActor () async throws -> Void) {
    Task {
      do {
        try await work()
        model.banner = .init(text: done, isError: false)
      } catch {
        model.banner = .init(text: error.localizedDescription, isError: true)
      }
      await reload()
    }
  }

  func setRole(_ m: OrganizationMember, isOwner: Bool) {
    let backend = model.router.current
    report("\(m.displayName) is now \(isOwner ? "an owner" : "a member")") {
      try await backend.setMemberRole(organizationID: organizationID, m, isOwner: isOwner)
    }
  }

  func revoke(_ m: OrganizationMember) {
    let backend = model.router.current
    report("Invitation revoked") { try await backend.removeMember(organizationID: organizationID, m) }
  }

  func copyEmail(_ m: OrganizationMember) {
    NSPasteboard.general.clearContents()
    NSPasteboard.general.setString(m.email, forType: .string)
    model.banner = .init(text: "Email copied", isError: false)
  }

  func openWeb() {
    let base = model.account?.environment?.webURL ?? CloudEnvironment.production.webURL
    NSWorkspace.shared.open(base.appendingPathComponent("\(organizationID)/settings/members"))
  }
}

/// A settings confirmation, as the web's SettingsConfirmDialog: a title, what happens, and the
/// action. A refusal is the server's own reason, shown in the sheet, which stays open for it.
struct SettingsConfirmSheet: View {
  let title: String
  let message: String
  let confirmLabel: String
  var isDestructive = true
  let run: @MainActor () async throws -> Void
  @Environment(\.dismiss) var dismiss
  @State var error: String?
  @State var isBusy = false

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text(title).font(.headline)
      Text(message).fixedSize(horizontal: false, vertical: true)
      if let error { Text(error).foregroundStyle(Color.bossDanger) }
      HStack {
        Spacer()
        Button("Cancel") { dismiss() }
          .pillButton()
          .keyboardShortcut(.cancelAction)
        Button(confirmLabel, role: isDestructive ? .destructive : nil, action: confirm)
          .pillButton(isDestructive ? .danger : .accent)
          .keyboardShortcut(.defaultAction)
          .disabled(isBusy)
      }
    }
    .padding(20)
    .frame(width: 420)
  }

  func confirm() {
    isBusy = true
    Task {
      do {
        try await run()
        dismiss()
      } catch {
        self.error = error.localizedDescription
        isBusy = false
      }
    }
  }
}
