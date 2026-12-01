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
  @State var notes: [OrganizationNote] = []
  @State var title = ""
  @State var detail = ""
  @State var error: String?

  var body: some View {
    Form {
      Section("New note") {
        TextField("Title", text: $title)
        TextField("What agents should know", text: $detail, axis: .vertical).lineLimit(2...6)
        HStack {
          if let error { Text(error).foregroundStyle(Color.bossDanger) }
          Spacer()
          Button("Add note", action: add).disabled(title.trimmingCharacters(in: .whitespaces).isEmpty)
        }
      }
      Section("Notes") {
        if notes.isEmpty { Text("No notes yet.").foregroundStyle(Palette.secondary) }
        ForEach(notes) { note in
          HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: 2) {
              Text(note.parts.title).fontWeight(.medium)
              if !note.parts.detail.isEmpty {
                Text(note.parts.detail).font(Typography.rowSecondary).foregroundStyle(Palette.secondary).lineLimit(2)
              }
            }
            Spacer()
            Button("Remove", role: .destructive) {
              let backend = model.router.current
              Task {
                try? await backend.deleteNote(organizationID: organizationID, id: note.id)
                await reload()
              }
            }
            .buttonStyle(.borderless)
          }
        }
      }
    }
    .tokenForm()
    .navigationTitle("Notes")
    .task(id: organizationID) { await reload() }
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
        await reload()
      } catch {
        self.error = error.localizedDescription
      }
    }
  }
}

/// The organization's members, read-only: invitations and roles stay on the web for now.
struct MembersPage: View {
  let model: AppModel
  let organizationID: String
  @State var members: [OrganizationMember] = []
  @State var error: String?
  @Dependency(\.date.now) var now

  var body: some View {
    Form {
      Section("Members") {
        if let error { Text(error).foregroundStyle(Color.bossDanger) }
        ForEach(members) { m in
          LabeledContent {
            Text(m.isInvitePending ? "Invited" : m.isOwner ? "Owner" : "Member").foregroundStyle(Palette.secondary)
          } label: {
            VStack(alignment: .leading) {
              Text(m.name.isEmpty ? m.email : m.name)
              Text(m.lastSeenAt.map { "\(m.email) · seen \(RelativeTime.since($0, now: now)) ago" } ?? m.email)
                .font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
            }
          }
        }
      }
      Section {
        Button("Invite or change roles on the web…") {
          let base = model.account?.environment?.webURL ?? CloudEnvironment.production.webURL
          NSWorkspace.shared.open(base.appendingPathComponent("\(organizationID)/settings/members"))
        }
      }
    }
    .tokenForm()
    .navigationTitle("Members")
    .task(id: organizationID) {
      do { members = try await model.router.current.members(organizationID: organizationID) } catch { self.error = error.localizedDescription }
    }
  }
}
