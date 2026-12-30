import BossClient
import BossCore
import Sharing

/// Another agent goes on with a chat.
extension AppModel {
  /// Whether another agent can be chosen from here.
  public var canContinueChats: Bool { capabilities.contains([.sessionActions, .machineContent]) }

  /// Lets the agent named go on with the chat, asking first where the present one is working. The
  /// present agent's own name lets it go on by itself once its limit ends.
  public func continueChat(_ s: Session, _ chat: Chat, from present: String, with agentName: String) {
    guard chat.status == .working, agentName != present else { return startContinuing(s, chat, with: agentName, force: false) }
    let (from, to) = (AgentChoice.agentLabel(present), AgentChoice.agentLabel(agentName))
    confirm = Confirmation(
      title: "Stop \(from) and continue with \(to)?", message: "\(from) is still working. It stops where it is, and \(to) carries on from there.",
      actionTitle: "Continue with \(to)", isDestructive: false
    ) { [weak self] in self?.startContinuing(s, chat, with: agentName, force: true) }
  }

  private func startContinuing(_ s: Session, _ chat: Chat, with agentName: String, force: Bool) {
    guard continuing[chat.id] == nil else { return }
    continuing[chat.id] = agentName
    let backend = router.current
    Task {
      do {
        try await backend.continueChat(sessionID: s.id, chatID: chat.id, with: agentName, force: force)
        try? await SharedReader(.transcript(s.id, chat.id)).load()
      } catch {
        banner = Banner(text: PlainErrors.words(error.localizedDescription), isError: true)
      }
      continuing[chat.id] = nil
    }
  }
}
