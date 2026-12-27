import AppKit
import BossClient
import SwiftUI

struct AccountSettings: View {
  let model: AppModel

  var body: some View {
    SettingsPage("Account") {
      if let account = model.account {
        AccountSection(account: account, isCloudOnly: model.isCloudOnly)
      } else {
        SettingsGroup { SettingsEmptyRow(note: "Account settings are unavailable.") }
      }
    }
  }
}

/// This Mac's sign-in to Bossanova Cloud: signed out it reads this Mac's bossd; waiting it shows
/// the code to approve; signed in it names the account.
struct AccountSection: View {
  let account: AccountModel
  var isCloudOnly = false

  var body: some View {
    SettingsSection("Bossanova Cloud") {
      switch account.state {
      case .signedOut where account.wasDeleted:
        SettingsRow("Your account was deleted", description: "Your sessions, agents and code stay on this Mac.") {
          Button("Sign in to another account…") { account.signIn() }.pillButton(small: true)
        }
      case .signedOut:
        SettingsRow(
          "Signed out",
          description: (isCloudOnly ? "" : "The app shows this Mac’s sessions. ") + "Sign in to see every computer in your organizations."
        ) {
          Button("Sign In…") { account.signIn() }.pillButton(.accent, small: true)
        }
      case .waiting(let code, let url):
        SettingsRow("Code", description: "Approve the code in your browser to finish signing in.") {
          Text(code).font(.system(size: Scale.fsSmall, design: .monospaced)).foregroundStyle(Palette.title).textSelection(.enabled)
        }
        SettingsEmptyRow(note: "") {
          Button("Cancel") { account.cancel() }.pillButton(small: true)
          Button("Open Browser") { NSWorkspace.shared.open(url) }.pillButton(.accent, small: true)
        }
      case .signedIn(let email):
        SettingsRow("Signed in as", description: email.isEmpty ? "Bossanova Cloud" : email) {
          Button("Sign Out") { account.signOut() }.pillButton(small: true)
        }
      }
      if let e = account.error {
        SettingsEmptyRow(note: e)
      }
    }
  }
}
