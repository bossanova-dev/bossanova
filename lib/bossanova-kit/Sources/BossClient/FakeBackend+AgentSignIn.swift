import BossCore
import Foundation

/// Signing in to an agent in the preview world: Claude and Antigravity show a code to bring back,
/// and the others ask for one.
extension FakeBackend {
  public func startAgentSignIn(machineID: String, provider: String, accountID: String) async throws -> AgentSignIn {
    record("startSignIn \(machineID) \(provider) \(accountID)")
    let isCodeWanted = ["claude", "antigravity"].contains(provider)
    let signIn = AgentSignIn(
      id: "sign-in-\(provider)", provider: provider, state: .waiting, link: URL(string: "https://example.com/\(provider)"),
      code: isCodeWanted ? "" : "DEMO-CODE", isCodeWanted: isCodeWanted)
    update { $0.agentSignIns[signIn.id] = signIn }
    return signIn
  }

  public func agentSignIn(machineID: String, id: String) async throws -> AgentSignIn {
    try mutate { w in
      guard var signIn = w.agentSignIns[id] else { throw BackendError(.notFound, "No such sign-in.") }
      if signIn.state == .checking || (signIn.state == .waiting && !signIn.isCodeWanted) { (signIn.state, signIn.accountID) = (.done, "account-\(signIn.provider)") }
      w.agentSignIns[id] = signIn
      return signIn
    }
  }

  public func submitAgentSignInCode(machineID: String, id: String, code: String) async throws -> AgentSignIn {
    record("submitSignInCode \(machineID) \(id) \(code)")
    return try mutate { w in
      guard w.agentSignIns[id] != nil else { throw BackendError(.notFound, "No such sign-in.") }
      w.agentSignIns[id]?.state = code == "wrong" ? .failed("That code was refused. Start again to get a new one.") : .checking
      return w.agentSignIns[id]!
    }
  }

  public func switchAccount(sessionID: String, chatID: String, accountID: String) async throws {
    record("switchAccount \(sessionID) \(chatID) \(accountID)")
  }

  public func cancelAgentSignIn(machineID: String, id: String) async throws {
    record("cancelSignIn \(machineID) \(id)")
    update { $0.agentSignIns[id] = nil }
  }
}
