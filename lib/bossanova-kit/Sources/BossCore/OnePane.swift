import Foundation

// A one-pane window shows one thing at a time under the session's header and its row of round
// buttons: the review page, Details, the terminal, the chat list, or one chat, as the web's phone
// does (services/web/src/features/sessions/lib/phoneScreen.ts). Back goes up one level.

/// Where the open session is, as the web's address names it.
public enum SessionPlace: Sendable, Equatable {
  /// Opened on its chats with none named: the chat the session opens on.
  case chats
  case chat(String)
  case proof
  /// A chat's terminal; with no chat named, the session's default chat.
  case terminal(chatID: String?)
  /// Details on a screen of its own; a wider window shows the panel beside the view.
  case details
  /// The chat list on a screen of its own; a wider window opens the default chat.
  case chatList
}

/// What a one-pane window shows of the open session.
public enum OnePaneScreen: Sendable, Equatable {
  case proof
  /// A chat's conversation; nil while the session has no chats.
  case chat(String?)
  case terminal(chatID: String?)
  case details
  case chatList

  /// The screen a place shows. The review page shows only where it applies; a session opened on
  /// its chats opens on their list when there are several and none is asking, and otherwise on the
  /// chat it opens on.
  public init(_ place: SessionPlace, proofApplies: Bool, chats: [Chat]) {
    let opening = ChatList(chats: chats).defaultChat?.id
    switch place {
    case .details: self = .details
    case .chatList: self = .chatList
    case .chat(let id): self = .chat(id)
    case .terminal(let id): self = .terminal(chatID: id ?? opening)
    case .proof: self = proofApplies ? .proof : .chat(opening)
    case .chats:
      let isAsking = chats.contains { $0.status == .question }
      self = chats.count != 1 && !isAsking ? .chatList : .chat(opening)
    }
  }

  /// Where the back arrow goes: up one level. A chat goes to the chat list when there is a list
  /// to choose from; everything else goes to the sessions, which nil names.
  public func back(chatCount: Int) -> SessionPlace? {
    if case .chat = self, chatCount > 1 { return .chatList }
    return nil
  }

  /// The round button that reads as pressed: Chats for the list and any chat in it.
  public var tab: OnePaneTab? {
    switch self {
    case .chat, .chatList: .chats
    case .proof: .proof
    case .details: .details
    case .terminal: nil
    }
  }

  /// Where More's Chats goes: from a terminal, the chat it shows; otherwise the list when there is
  /// a choice, else the one chat, else the list with its New chat row.
  public func chats(_ chats: [Chat]) -> SessionPlace {
    if let shown = terminalChat { return .chat(shown) }
    return chats.count == 1 ? .chat(chats[0].id) : .chatList
  }

  /// Where the Chats button goes: from a terminal, the chat it shows; else the list.
  public var chatsButton: SessionPlace {
    terminalChat.map { .chat($0) } ?? .chatList
  }

  private var terminalChat: String? {
    if case .terminal(let id) = self { return id }
    return nil
  }
}

/// The round buttons under a one-pane session's header that can read as pressed.
public enum OnePaneTab: Sendable, Equatable {
  case proof, chats, details
}
