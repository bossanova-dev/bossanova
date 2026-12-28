import BossApp
import BossCore
import SwiftUI

/// Under an agent's word that it is signed out: the way to sign in, after which the message it
/// could not answer goes again by itself.
struct SignedOutRow: View {
  let model: AppModel
  let session: Session
  let chatID: String
  let message: String
  @State var isOpen = false

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Button("Sign in to Claude") { isOpen = true }.pillButton(.accent)
      Text("Your message goes again once you’re in.").font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
    }
    .padding(.bottom, Scale.sp24)
    .tokenSheet(isPresented: $isOpen) { SignedOutSheet(model: model, session: session, chatID: chatID, message: message) }
  }
}

struct SignedOutSheet: View {
  let model: AppModel
  let session: Session
  let chatID: String
  let message: String
  @State var signer: AgentSigner?
  @Environment(\.dismiss) var dismiss

  var body: some View {
    AccountFormSheet {
      if let signer {
        AgentSignInSection(signer: signer, provider: SignedOutAgent.provider) {}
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
      let made = model.signerForSignedOut(session, chatID: chatID, message: message) { dismiss() }
      signer = made
      start(made)
    }
    .onDisappear { signer?.stop() }
  }

  func start(_ signer: AgentSigner) { Task { await model.start(signer, forSignedOut: session) } }
}
