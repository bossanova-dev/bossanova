import BossApp
import BossCore
import SwiftUI

/// Signing in to an agent without leaving the app, as the web's (services/web/src/features/
/// accounts/components/AgentSignInRows.tsx): its page opens in the browser, and the sheet follows
/// the sign-in to its end.
struct AgentSignInSection<Header: View>: View {
  let signer: AgentSigner
  let provider: String
  @ViewBuilder let header: Header
  @State var code = ""
  @Environment(\.openURL) var openURL

  var name: String { AgentChoice.agentLabel(provider) }

  var body: some View {
    SettingsSection("Account") {
      header
      if let signIn = signer.signIn {
        steps(signIn)
      } else if signer.isBusy {
        waiting("Getting \(name)’s sign-in page")
      } else {
        SettingsRow("Sign in to \(name)", description: "Opens \(name)’s own sign-in page. Bossanova never sees your password.")
      }
    }
    // Its page opens by itself once; the button opens it again.
    .onChange(of: signer.page) { _, page in if let page { openURL(page) } }
  }

  @ViewBuilder func steps(_ signIn: AgentSignIn) -> some View {
    switch signIn.state {
    case .checking: waiting("Checking your \(name) account")
    case .waiting where signer.isPageHidden:
      SettingsRow(
        "This Mac can’t show the sign-in page yet",
        description: "Approve this Mac from one of your other devices, then start the sign-in again.")
    case .waiting:
      SettingsRow("1. Sign in on \(name)’s page", description: "It opened in your browser. Come back here afterwards.") {
        Button("Open again") { if let page = signer.page { openURL(page) } }.pillButton()
      }
      if signIn.isCodeWanted {
        SettingsRow("2. Paste the code it shows", description: "\(name) shows it at the end.") {
          TextField("Code", text: $code, prompt: Text("Code")).labelsHidden().accessibilityLabel("Code").settingsField().onSubmit(submit)
          Button("Continue", action: submit).pillButton(.accent).disabled(signer.isBusy || code.isEmpty)
        }
      } else {
        if !signIn.code.isEmpty {
          SettingsRow("2. Enter this code there", description: codeHelp) {
            Text(signIn.code).font(Typography.mono).textSelection(.enabled)
            SignInCopyButton(text: signIn.code)
          }
        }
        waiting("Waiting for you to finish there")
      }
    default: waiting("Getting \(name)’s sign-in page")
    }
  }

  var codeHelp: String {
    provider == "codex"
      ? "If ChatGPT refuses it, turn on device code sign-in in ChatGPT’s security settings." : "Only enter it on the page that just opened."
  }

  func waiting(_ words: String) -> some View {
    SettingsRow(words) { ProgressView().controlSize(.small) }
  }

  func submit() {
    let typed = code
    code = ""
    Task { await signer.submit(typed) }
  }
}

/// Copies a sign-in code, and says so for a moment.
private struct SignInCopyButton: View {
  let text: String
  @State var isCopied = false

  var body: some View {
    Button(isCopied ? "Copied" : "Copy") {
      NSPasteboard.general.clearContents()
      NSPasteboard.general.setString(text, forType: .string)
      isCopied = true
      Task {
        try? await Task.sleep(for: .seconds(1.5))
        isCopied = false
      }
    }
    .pillButton(small: true)
    .accessibilityLabel("Copy the code")
  }
}

/// Signing in again to an account whose sign-in ran out.
struct SignInAgainSheet: View {
  let model: AppModel
  let row: AccountRow
  let done: () -> Void
  @State var signer: AgentSigner?
  @Environment(\.dismiss) var dismiss

  var body: some View {
    AccountFormSheet {
      if let signer {
        AgentSignInSection(signer: signer, provider: row.account.provider) {
          SettingsRow("Account", description: "On \(row.machineName.isEmpty ? row.machineID : row.machineName)") {
            SettingsValue(text: row.account.label)
          }
        }
        SettingsFormButtons(error: signer.error) {
          Button("Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
          if signer.signIn == nil, !signer.isBusy {
            Button("Try again") { start(signer) }.pillButton(.accent).keyboardShortcut(.defaultAction)
          }
        }
      }
    }
    .onAppear {
      guard signer == nil else { return }
      let made = AgentSigner(backend: { model.router.current }) { _ in
        dismiss()
        done()
      }
      signer = made
      start(made)
    }
    .onDisappear { signer?.stop() }
  }

  func start(_ signer: AgentSigner) {
    Task { await signer.start(machineID: row.machineID, provider: row.account.provider, accountID: row.account.id) }
  }
}
