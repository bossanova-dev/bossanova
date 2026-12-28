import BossCore

/// Whether an agent on this Mac has an account to work with.
public struct AgentLogin: Sendable, Equatable {
  public enum State: Sendable, Equatable {
    case signedIn, signedOut
    /// The agent's program can't say, or didn't answer.
    case unknown
  }

  public var agent: String
  public var state: State

  public init(agent: String, state: State) {
    self.agent = agent
    self.state = state
  }
}

/// Asking each agent on this Mac whether it is signed in, which only its own daemon can.
public protocol AgentLoginCheck: Sendable {
  func agentLogins() async throws -> [AgentLogin]
}

extension FakeBackend: AgentLoginCheck {
  public func agentLogins() async throws -> [AgentLogin] { try read(\.agentLogins) }
}
