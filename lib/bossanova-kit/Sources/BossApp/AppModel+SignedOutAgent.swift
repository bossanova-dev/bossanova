import BossClient
import BossCore

extension AppModel {
  /// Signs in to the agent a chat found signed out, on its own computer. Once that is done the chat
  /// starts again under the account and gets `message`, which went unanswered, again.
  public func signerForSignedOut(_ s: Session, chatID: String, message: String, done: @escaping @MainActor () -> Void) -> AgentSigner {
    weak var signer: AgentSigner?
    let made = AgentSigner(backend: { [router] in router.current }) { [weak self] _ in
      let accountID = signer?.accountID ?? ""
      done()
      guard let self else { return }
      Task {
        do {
          if !accountID.isEmpty { try await self.router.current.switchAccount(sessionID: s.id, chatID: chatID, accountID: accountID) }
          await self.send(message, session: s, chatID: chatID)
        } catch {
          self.banner = Banner(text: PlainErrors.words(error.localizedDescription), isError: true)
        }
      }
    }
    signer = made
    return made
  }

  /// Opens the sign-in for `signer`: again to the account the chat runs on, or to one of its own.
  public func start(_ signer: AgentSigner, forSignedOut s: Session) async {
    let isClaudes = s.agentName.isEmpty || s.agentName == SignedOutAgent.provider
    await signer.start(machineID: s.daemonID, provider: SignedOutAgent.provider, accountID: isClaudes ? s.accountID : "")
  }
}
