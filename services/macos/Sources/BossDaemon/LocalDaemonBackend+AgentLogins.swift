import BossClient
import BossProto

extension LocalDaemonBackend: AgentLoginCheck {
  public func agentLogins() async throws -> [AgentLogin] {
    try call(await client.checkAgentLogins(request: .init(), headers: [:])).agents.map { login in
      let state: AgentLogin.State =
        switch login.status {
        // An account Bossanova holds stands in for the program's own sign-in.
        case _ where login.hasManagedAccount_p: .signedIn
        case .loggedIn: .signedIn
        case .loggedOut: .signedOut
        default: .unknown
        }
      return AgentLogin(agent: login.agentName, state: state)
    }
  }
}
