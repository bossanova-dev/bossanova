import Foundation

/// One sign-in to an agent's provider, run by the provider's own program on a machine.
public struct AgentSignIn: Sendable, Equatable, Identifiable {
  public enum State: Sendable, Equatable {
    case starting
    /// Waiting for the person to open the page and approve.
    case waiting
    /// Approved; the machine stores the account and tries it.
    case checking
    case done
    case failed(String)
  }

  public var id: String
  public var provider: String
  public var state: State
  /// The provider's page to open, on any device.
  public var link: URL?
  /// What that page asks for; empty when it asks for nothing.
  public var code: String
  /// The page ends by showing a code to bring back.
  public var isCodeWanted: Bool
  /// The account it added or signed in to again, once done.
  public var accountID: String

  public init(id: String, provider: String, state: State, link: URL? = nil, code: String = "", isCodeWanted: Bool = false, accountID: String = "") {
    self.id = id
    self.provider = provider
    self.state = state
    self.link = link
    self.code = code
    self.isCodeWanted = isCodeWanted
    self.accountID = accountID
  }

  /// The machine still works on it.
  public var isOpen: Bool {
    switch state {
    case .starting, .waiting, .checking: true
    case .done, .failed: false
    }
  }

  /// The link as something safe to open: only a provider's own web page.
  public static func page(_ link: String) -> URL? {
    guard let url = URL(string: link), url.scheme?.lowercased() == "https", url.host?.isEmpty == false, url.user == nil else { return nil }
    return url
  }
}
