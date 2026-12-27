import BossApp
import BossClient
import BossCore
import SwiftUI

/// What deleting the account does, anything to settle first, then a fresh sign-in and it is gone, as
/// the iPhone's and the web's pages.
struct DeleteAccountPage: View {
  let account: AccountModel?
  @State private var deleter: AccountDeleter
  @State private var isAsking = false
  @Environment(\.openSettingsPage) private var openPage
  @Environment(\.openURL) private var openURL

  init(account: AccountModel?) {
    self.account = account
    _deleter = State(initialValue: AccountDeleter(account: account))
  }

  var body: some View {
    SettingsPage("Delete account", lede: "This can’t be undone.") {
      if let deletion = deleter.deletion {
        if deletion.needingOwner.isEmpty { effects(deletion) } else { needingOwner(deletion.needingOwner) }
      } else {
        SettingsGroup {
          SettingsEmptyRow(note: deleter.error ?? "Loading…") {
            if deleter.error != nil { Button("Try again") { Task { await deleter.load() } }.pillButton() }
          }
        }
      }
    }
    .settingsDrill("Delete account")
    .task { await deleter.load() }
    // A sign-in finished after the page was left would still delete the account.
    .onDisappear { deleter.cancel() }
    // The page about an account that is gone gives way to the one that says so.
    .onChange(of: account?.wasDeleted) { _, isGone in if isGone == true { openPage(.account) } }
  }

  @ViewBuilder func effects(_ deletion: AccountDeletion) -> some View {
    SettingsSection("What happens") {
      ForEach(deletion.effects) { SettingsRow($0.title, description: $0.detail) }
    }
    SettingsSection("Delete account") {
      switch deleter.step {
      case .asking:
        SettingsRow("Delete your account", description: "Signed in as \(deletion.email)") {
          Button("Delete account…") { isAsking = true }.pillButton(.danger)
        }
      case .signingIn(let code, let url):
        SettingsRow("1. Sign in once more in your browser", description: "It shows it’s you. Your account is deleted as soon as you do.") {
          Button("Open again") { openURL(url) }.pillButton()
        }
        SettingsRow("2. Check that the page shows this code") {
          Text(code).font(Typography.mono).foregroundStyle(Palette.title).textSelection(.enabled)
        }
        SettingsEmptyRow(note: "Waiting for you to finish there") {
          ProgressView().controlSize(.small)
          Button("Cancel") { deleter.cancel() }.pillButton().keyboardShortcut(.cancelAction)
        }
      case .deleting:
        SettingsRow("Deleting your account") { ProgressView().controlSize(.small) }
      }
      if let error = deleter.error { SettingsEmptyRow(note: error) }
    }
    .confirmationDialog("Delete \(deletion.email)?", isPresented: $isAsking) {
      Button("Sign in and delete", role: .destructive) { deleter.delete() }
      Button("Cancel", role: .cancel) {}
    } message: {
      Text("Sign in once more to show it’s you. Your account is deleted as soon as you do.")
    }
  }

  func needingOwner(_ teams: [AccountDeletion.Team]) -> some View {
    SettingsSection("Do this first") {
      ForEach(teams) { team in
        SettingsRow("Give \(team.name) another owner", description: "You’re its only owner. Make someone else an owner, or remove its other members.") {
          Button("Members") { openPage(.org(team.id, "members")) }.pillButton()
        }
      }
    }
  }
}
