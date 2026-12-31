import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// What agents in an organization should know: add a note with a title and detail, or remove one.
/// The page leads with the hour's note writes, as the web's; a write refused for a spent quota
/// says when it resets.
struct NotesPage: View {
  let model: AppModel
  let organizationID: String
  @State var notes: [OrganizationNote]?
  /// Unknown until read, or when the read fails; the page then leaves the count out.
  @State var quota: NoteQuota?
  @State var title = ""
  @State var detail = ""
  @State var error: String?
  @State var isFormOpen = false
  @State var isSaving = false
  /// The note asked about before it is deleted: everyone's agents read it.
  @State var deleting: OrganizationNote?
  @Dependency(\.date.now) var now

  var body: some View {
    SettingsPage("Notes", lede: quota?.usage) {
      SettingsGroup {
        if isFormOpen { form }
        ForEach(notes ?? []) { note in
          SettingsRow(note.parts.title, description: description(note)) {
            Button("Delete", role: .destructive) { deleting = note }
              .pillButton(.danger, small: true)
            .accessibilityLabel("Delete \(note.parts.title)")
          }
        }
        if !isFormOpen {
          SettingsEmptyRow(note: listNote) {
            if error != nil { Button("Try again") { Task { await reload() } }.pillButton(small: true) }
            Button { isFormOpen = true } label: { ButtonLabel(title: "New note", icon: .plus) }.ghostButton()
          }
        }
      }
    }
    .task(id: organizationID) {
      await reload()
      await reloadQuota()
    }
    .confirmationDialog(
      "Delete “\(deleting?.parts.title ?? "")”?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
      presenting: deleting
    ) { note in
      Button("Delete Note", role: .destructive) { delete(note) }
    } message: { _ in
      Text("Agents stop reading it before they start.")
    }
  }

  func delete(_ note: OrganizationNote) {
    let backend = model.router.current
    Task {
      await model.attempt { try await backend.deleteNote(organizationID: organizationID, id: note.id) }
      await reload()
      await reloadQuota()
    }
  }

  /// The inline new-note form: a title, what agents should know, then Cancel and Save note.
  var form: some View {
    SettingsStackRow {
      TextField("Title", text: $title).settingsField(width: nil)
      GrowingField(label: "Note", text: $detail, prompt: "What agents should know", size: Scale.fsSmall, color: Palette.title, lines: 3...8)
        .startsLineOnShiftReturn()
        .settingsField(width: nil)
      SettingsFormButtons(error: error) {
        Button("Cancel") {
          isFormOpen = false
          error = nil
        }
        .pillButton(small: true)
        .keyboardShortcut(.cancelAction)
        Button(isSaving ? "Saving…" : "Save note", action: add)
          .pillButton(.accent, small: true)
          .disabled(isSaving || title.trimmingCharacters(in: .whitespaces).isEmpty)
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
    do {
      notes = try await model.router.current.notes(organizationID: organizationID)
      // The open form keeps the reason its own note was not saved.
      if !isFormOpen { error = nil }
    } catch {
      self.error = error.localizedDescription
    }
  }

  func reloadQuota() async {
    if let read = try? await model.router.current.noteQuota(organizationID: organizationID) { quota = read }
  }

  func add() {
    let body = OrganizationNote.compose(title: title, detail: detail)
    let backend = model.router.current
    isSaving = true
    Task {
      defer { isSaving = false }
      do {
        try await backend.addNote(organizationID: organizationID, body: body)
        title = ""
        detail = ""
        error = nil
        isFormOpen = false
        await reload()
        await reloadQuota()
      } catch {
        if let spent = error as? NoteQuotaExceeded { quota = spent.quota }
        self.error = error.localizedDescription
      }
    }
  }
}
