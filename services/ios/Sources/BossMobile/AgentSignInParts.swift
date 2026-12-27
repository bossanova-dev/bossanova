import BossApp
import BossCore
import SwiftUI
import UniformTypeIdentifiers

/// Signing in to an agent on the phone, as the web's sheet does (services/web/src/features/accounts/
/// components/AgentSignInRows.tsx): the provider's page opens over the form with its code above it,
/// and the form follows the computer until the account is in.
struct AgentSignInSection: View {
  let signer: AgentSigner
  let provider: String
  @Binding var isPageShown: Bool
  let start: () -> Void
  @State private var code = ""

  private var name: String { AgentChoice.agentLabel(provider) }

  var body: some View {
    Section {
      if let signIn = signer.signIn {
        steps(signIn)
      } else if signer.isBusy {
        waiting("Getting \(name)’s sign-in page…")
      } else {
        RowButton(signer.error == nil ? "Sign in to \(name)" : "Try again", action: start)
      }
    } footer: {
      if let error = signer.error { ErrorNote(error) } else { FootNote(help) }
    }
  }

  @ViewBuilder private func steps(_ signIn: AgentSignIn) -> some View {
    switch signIn.state {
    case .waiting where signer.isPageHidden:
      RowWords(
        title: "This iPhone can’t show the sign-in page yet",
        detail: "Approve this iPhone from one of your other devices, then start the sign-in again.")
    case .waiting:
      if !signIn.code.isEmpty {
        SetRow("Code") { SignInCode(code: signIn.code) }
      }
      RowButton("Open \(name)’s page again") { isPageShown = true }
      if signIn.isCodeWanted {
        FieldRow(title: "Code from \(name)’s page", text: $code, isMono: true)
        if code.isEmpty { SignInPaste(signer: signer) } else { RowButton("Continue", action: submit).disabled(signer.isBusy) }
      } else {
        waiting("Waiting for you to finish there…")
      }
    case .checking: waiting("Checking your \(name) account…")
    default: waiting("Getting \(name)’s sign-in page…")
    }
  }

  private var help: String {
    switch signer.signIn?.state {
    case nil: "Opens \(name)’s own sign-in page. Bossanova never sees your password."
    case .waiting? where !signer.isPageHidden && signer.signIn?.isCodeWanted == true: "\(name)’s page shows a code at the end. Copy it, then paste it here."
    case .waiting? where !signer.isPageHidden && provider == "codex": "If ChatGPT refuses the code, turn on device code sign-in in ChatGPT’s security settings."
    default: ""
    }
  }

  private func waiting(_ words: String) -> some View {
    SetRow(words) { Spinner(size: Scale.fs18, color: Palette.secondary) }
  }

  private func submit() {
    let typed = code
    code = ""
    Task { await signer.submit(typed) }
  }
}

/// The code to type on the provider's page, copied with a tap.
private struct SignInCode: View {
  let code: String
  @State private var isCopied = false

  var body: some View {
    HStack(spacing: Scale.sp10) {
      Text(code).font(.system(.body, design: .monospaced).weight(.semibold)).foregroundStyle(Palette.title).fixedSize().textSelection(.enabled)
      Button(isCopied ? "Copied" : "Copy") {
        UIPasteboard.general.string = code
        isCopied = true
        Task {
          try? await Task.sleep(for: .seconds(1.5))
          isCopied = false
        }
      }
      .buttonStyle(.pill)
      .accessibilityLabel(isCopied ? "Copied" : "Copy the code")
    }
    .sensoryFeedback(.success, trigger: isCopied) { _, now in now }
  }
}

/// The system's paste button, which reads the clipboard without asking, and sends the code on.
private struct SignInPaste: View {
  let signer: AgentSigner

  var body: some View {
    PasteButton(payloadType: String.self) { pasted in
      guard let code = pasted.first else { return }
      Task { @MainActor in await signer.submit(code) }
    }
    .buttonBorderShape(.capsule)
    .tint(Token.accent)
    .disabled(signer.isBusy)
  }
}

extension View {
  /// The provider's page over a form that signs in: opened once it is known, and closed when the
  /// computer needs nothing more from it.
  func agentSignInPage(_ signer: AgentSigner?, isShown: Binding<Bool>) -> some View {
    onChange(of: signer?.page) { _, page in isShown.wrappedValue = page != nil }
      .fullScreenCover(isPresented: isShown) {
        if let signer, let signIn = signer.signIn, let url = signer.page {
          VStack(spacing: 0) {
            HStack(spacing: Scale.sp12) {
              Text(signIn.isCodeWanted ? "Copy the code it shows at the end, then" : signIn.code.isEmpty ? "Sign in, then come back" : "Enter this code there")
                .font(Face.small).foregroundStyle(Palette.secondary)
              Spacer(minLength: 0)
              if signIn.isCodeWanted { SignInPaste(signer: signer) } else if !signIn.code.isEmpty { SignInCode(code: signIn.code) }
            }
            .padding(.horizontal, Scale.sp16)
            .padding(.vertical, Scale.sp10)
            SafariPage(url: url, button: .close) { isShown.wrappedValue = false }.ignoresSafeArea(edges: .bottom)
          }
          .background(Palette.content.ignoresSafeArea())
        }
      }
  }
}

/// Signing in again to an account whose sign-in ran out.
struct SignInAgainSheet: View {
  let model: AppModel
  let row: AccountRow
  let done: () -> Void
  @State private var signer: AgentSigner?
  @State private var isPageShown = false
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SheetFrame(title: "Sign in again") {
      TokenForm {
        Section {
          SetRow(row.account.label.isEmpty ? AgentChoice.agentLabel(row.account.provider) : row.account.label, "On \(row.machineName.isEmpty ? row.machineID : row.machineName)") {
            SetValue(text: AgentChoice.agentLabel(row.account.provider))
          }
        }
        if let signer { AgentSignInSection(signer: signer, provider: row.account.provider, isPageShown: $isPageShown) { start(signer) } }
      }
    }
    .agentSignInPage(signer, isShown: $isPageShown)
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

  private func start(_ signer: AgentSigner) {
    Task { await signer.start(machineID: row.machineID, provider: row.account.provider, accountID: row.account.id) }
  }
}
