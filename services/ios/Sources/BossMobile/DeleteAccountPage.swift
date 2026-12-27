import BossApp
import BossClient
import BossCore
import SwiftUI

/// What deleting the account does, anything to settle first, then a fresh sign-in and it is gone.
struct DeleteAccountPage: View {
  @State private var deleter: AccountDeleter
  @State private var isAsking = false

  init(account: AccountModel?) { _deleter = State(initialValue: AccountDeleter(account: account)) }

  var body: some View {
    SettingsForm("Delete account", lede: "This can’t be undone.") {
      if let deletion = deleter.deletion {
        if deletion.needingOwner.isEmpty { effects(deletion) } else { needingOwner(deletion.needingOwner) }
      } else if deleter.error == nil {
        LoadingNote()
      }
      if let error = deleter.error { ErrorNote(error) }
    }
    .navigationBarBackButtonHidden(deleter.step == .deleting)
    // Read again on the way back from a page that settles something.
    .onAppear { Task { await deleter.load() } }
    .fullScreenCover(item: Binding(get: { page }, set: { if $0 == nil { deleter.cancel() } })) { SignInPage(page: $0) { deleter.cancel() } }
  }

  var page: SignInPage.Page? {
    if case .signingIn(let code, let url) = deleter.step { .init(code: code, url: url) } else { nil }
  }

  @ViewBuilder func effects(_ deletion: AccountDeletion) -> some View {
    Section(titled: "What happens") {
      ForEach(deletion.effects) { RowWords(title: $0.title, detail: $0.detail) }
    }
    Section {
      RowButton(deleter.step == .deleting ? "Deleting…" : "Delete account…", isDanger: true) { isAsking = true }
        .disabled(!deleter.canDelete)
        .confirmationDialog("Delete \(deletion.email)?", isPresented: $isAsking, titleVisibility: .visible) {
          Button("Sign in and delete", role: .destructive) { deleter.delete() }
        } message: {
          Text("Sign in once more to show it’s you. Your account is deleted as soon as you do.")
        }
    }
  }

  func needingOwner(_ teams: [AccountDeletion.Team]) -> some View {
    Section(titled: "Do this first") {
      ForEach(teams) { team in
        NavigationLink(value: SettingsDestination.org(team.id, "members")) {
          RowWords(title: "Give \(team.name) another owner", detail: "You’re its only owner. Make someone else an owner, or remove its other members.")
        }
      }
    }
  }
}
