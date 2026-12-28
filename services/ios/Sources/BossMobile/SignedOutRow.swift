import BossApp
import BossCore
import SwiftUI

/// What the person said that a signed-out agent could not answer.
struct UnansweredMessage: Identifiable {
  let id = UUID()
  let text: String

  /// The last thing said, while the agent's only answer is that it is signed out. Not while a newer
  /// message is on its way or held, which would then go twice.
  static func text(in blocks: [TranscriptBlock], hasUnsent: Bool) -> String? { hasUnsent ? nil : SignedOutAgent.unanswered(blocks) }
}

/// Under an agent's word that it is signed out: the way to sign in, after which the message it
/// could not answer goes again by itself.
struct SignedOutRow: View {
  let signIn: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      Button("Sign in to \(AgentChoice.agentLabel(SignedOutAgent.provider))") {
        Keyboard.close()
        signIn()
      }
      .buttonStyle(PillButton(kind: .filled))
      FootNote("Your message goes again once you’re in.")
    }
    .padding(.bottom, Scale.sp18)
  }
}

/// Signs in on the session's computer. The page opens by itself, and the sheet closes once it is done.
struct SignedOutSheet: View {
  let model: AppModel
  let session: Session
  let chatID: String
  let message: String
  @State private var signer: AgentSigner?
  @State private var isPageShown = false
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SheetFrame(title: "Sign in to \(AgentChoice.agentLabel(SignedOutAgent.provider))") {
      TokenForm {
        if let signer { AgentSignInSection(signer: signer, provider: SignedOutAgent.provider, isPageShown: $isPageShown) { start(signer) } }
      }
    }
    .agentSignInPage(signer, isShown: $isPageShown)
    .onAppear {
      guard signer == nil else { return }
      let made = model.signerForSignedOut(session, chatID: chatID, message: message) { dismiss() }
      signer = made
      start(made)
    }
    .onDisappear { signer?.stop() }
  }

  private func start(_ signer: AgentSigner) { Task { await model.start(signer, forSignedOut: session) } }
}
