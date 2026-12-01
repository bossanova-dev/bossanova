import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// What agents in an organization should know: add a note with a title and detail, or remove one.
struct NotesPage: View {
  let model: AppModel
  let organizationID: String
  @State var notes: [OrganizationNote]?
  @State var title = ""
  @State var detail = ""
  @State var error: String?
  @State var isFormOpen = false
  @Dependency(\.date.now) var now

  var body: some View {
    SettingsPage("Notes") {
      SettingsGroup {
        if isFormOpen { form }
        ForEach(notes ?? []) { note in
          SettingsRow(note.parts.title, description: description(note)) {
            Button("Delete", role: .destructive) {
              let backend = model.router.current
              Task {
                try? await backend.deleteNote(organizationID: organizationID, id: note.id)
                await reload()
              }
            }
            .pillButton(.danger, small: true)
            .accessibilityLabel("Delete \(note.parts.title)")
          }
        }
        if !isFormOpen {
          SettingsEmptyRow(note: listNote) {
            Button { isFormOpen = true } label: { ButtonLabel(title: "New note", icon: .plus) }.ghostButton()
          }
        }
      }
    }
    .task(id: organizationID) { await reload() }
  }

  /// The inline new-note form: a title, what agents should know, then Cancel and Save note.
  var form: some View {
    SettingsStackRow {
      TextField("Title", text: $title).settingsField(width: nil)
      TextField("What agents should know", text: $detail, axis: .vertical)
        .lineLimit(3...8)
        .settingsField(width: nil)
        .accessibilityLabel("Note")
      SettingsFormButtons(error: error) {
        Button("Cancel") {
          isFormOpen = false
          error = nil
        }
        .pillButton(small: true)
        .keyboardShortcut(.cancelAction)
        Button("Save note", action: add)
          .pillButton(.accent, small: true)
          .disabled(title.trimmingCharacters(in: .whitespaces).isEmpty)
      }
    }
  }

  var listNote: String {
    if let error, !isFormOpen { return error }
    guard let notes else { return "Loading notes…" }
    return notes.isEmpty ? "No notes yet." : ""
  }

  func description(_ note: OrganizationNote) -> String {
    [note.parts.detail, note.createdAt.map { SettingsDate.monthDay($0, now: now) } ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
  }

  func reload() async {
    do { notes = try await model.router.current.notes(organizationID: organizationID) } catch { self.error = error.localizedDescription }
  }

  func add() {
    let body = OrganizationNote.compose(title: title, detail: detail)
    let backend = model.router.current
    Task {
      do {
        try await backend.addNote(organizationID: organizationID, body: body)
        title = ""
        detail = ""
        error = nil
        isFormOpen = false
        await reload()
      } catch {
        self.error = error.localizedDescription
      }
    }
  }
}

/// The organization's members, as the web's Members list: a search, a role filter, then the
/// active members and the invitations. Inviting and changing roles stay on the web.
struct MembersPage: View {
  let model: AppModel
  let organizationID: String
  @SharedReader(.organizations) var organizations
  @State var members: [OrganizationMember] = []
  @State var error: String?
  @State var query = ""
  @State var role: String?
  @Dependency(\.date.now) var now

  static let columns = [
    SettingsColumn(title: "Name", weight: 3), SettingsColumn(title: "Email", weight: 2), SettingsColumn(title: "Role"),
    SettingsColumn(title: "Joined", weight: 0.8), SettingsColumn(title: "Last seen"), SettingsColumn(title: "", width: 44),
  ]

  var isOwner: Bool { organizations.first { $0.id == organizationID }?.isOwner ?? false }

  var shown: [OrganizationMember] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return members.filter { m in
      (q.isEmpty || "\(m.name) \(m.email)".lowercased().contains(q)) && (role == nil || Self.role(m) == role)
    }
  }

  static func role(_ m: OrganizationMember) -> String { m.isOwner ? "Owner" : "Member" }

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
      if let error { SettingsListEmpty(text: error) }
      if error == nil, shown.isEmpty, !members.isEmpty { SettingsListEmpty(text: "No members match.") }
      if !shown.isEmpty {
        SettingsTable(
          columns: Self.columns,
          bands: [
            SettingsBand(label: "Active", rows: shown.filter { !$0.isInvitePending }),
            SettingsBand(label: "Invited", rows: shown.filter(\.isInvitePending)),
          ]
        ) { m in
          if m.isInvitePending {
            SettingsNameCell(avatar: .icon(.user), title: m.email, sub: "Invitation sent")
          } else {
            SettingsNameCell(avatar: .letter(m.name.isEmpty ? m.email : m.name), title: m.name.isEmpty ? m.email : m.name, sub: String(m.email.split(separator: "@").first ?? ""))
          }
          SettingsCell(text: m.email)
          RolePill(text: Self.role(m), isMuted: m.isInvitePending || !m.isOwner)
          SettingsCell(text: m.joinedAt.map { SettingsDate.monthDay($0, now: now) } ?? "")
          SettingsCell(text: m.lastSeenAt.map { "\(RelativeTime.since($0, now: now)) ago" } ?? "")
          RowMenuButton(label: "Open menu for \(m.isInvitePending ? m.email : m.name)") {
            Button("Copy Email") {
              NSPasteboard.general.clearContents()
              NSPasteboard.general.setString(m.email, forType: .string)
            }
            Button("Change Role on the Web…") { openWeb() }
          }
        }
      }
    }
    .task(id: organizationID) {
      do { members = try await model.router.current.members(organizationID: organizationID) } catch { self.error = error.localizedDescription }
    }
  }

  func openWeb() {
    let base = model.account?.environment?.webURL ?? CloudEnvironment.production.webURL
    NSWorkspace.shared.open(base.appendingPathComponent("\(organizationID)/settings/members"))
  }
}
