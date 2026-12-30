import AppKit
import BossCore

/// The web's bare keys, which only the Mac's windows take.
extension AppModel {
  /// Whether the keyboard is in something that takes typing (a text field's editor, a text view,
  /// the terminal, a web page), where a bare key is a character and never a shortcut.
  public static func isTextEntry(_ responder: NSResponder?) -> Bool {
    guard let responder else { return false }
    // Words selected on the page are in a text view too, which takes no typing.
    if let text = responder as? NSText { return text.isEditable }
    // SwiftUI's own views take input too, for the shortcuts themselves; only another view's
    // text input counts.
    return responder is NSTextInputClient && !String(describing: type(of: responder)).contains("Hosting")
  }

  /// Whether a key being pressed is going into text: in the menu panel it is being delivered to,
  /// else in the key window.
  static var isTypingText: Bool {
    isTextEntry((MenuPanelWindow.delivering ?? NSApp?.keyWindow)?.firstResponder)
  }

  /// The web's bare keys on the sessions list (shared/lib/shortcuts.ts `sessions`): n or c for a
  /// new session, f to add a filter, j and k to move through `columns` (the board's drawn columns,
  /// or the list as one), v for the view tabs, ? for the shortcuts. Returns whether the key did
  /// anything.
  public func handleListKey(_ key: String, columns: [[String]], standIns: [String: String] = [:]) -> Bool {
    guard !Self.isTypingText else { return false }
    if focusedViewTab != nil, let handled = handleViewTabLetter(key) { return handled }
    switch key {
    case "j": moveSelection(.down, in: columns, standIns: standIns)
    case "k": moveSelection(.up, in: columns, standIns: standIns)
    case "n", "c":
      guard capabilities.contains(.machineContent) else { return false }
      isNewSessionShown = true
    case "f": isFilterMenuShown = true
    case Self.viewTabsKey: focusViewTabs()
    case "?": isShortcutsShown = true
    default: return false
    }
    return true
  }

  /// Runs an action from the Mac's own controls, saying what a copy left nowhere to see.
  func act(_ action: SessionAction, on s: Session, chat: Chat? = nil) {
    LookedAt.shared.did(s.id)
    if action == .archive { return archive(s) }
    perform(action, on: s, chat: chat)
    if action == .copy, s.prLink != nil { banner = Banner(text: "Link copied", isError: false) }
  }

  /// Archives at once, with Undo, and leaves the session's page if it is the open one.
  func archive(_ s: Session) {
    if selectedSessionID == s.id { selectedSessionID = nil }
    archiveWithUndo(s)
  }

  /// Deletes a chat at once, with Undo. One whose agent is working asks first, as its … says.
  func deleteChat(_ s: Session, _ chat: Chat) {
    if chat.status != .working, selectedChatID == chat.id { selectedChatID = nil }
    deleteChatWithUndo(s, chat)
  }

  func deleteChatTitle(_ chat: Chat) -> String { chat.status == .working ? "Delete chat…" : "Delete chat" }

  /// The sessions, but for those archived that Undo can still bring back.
  func staying(_ sessions: [Session]) -> [Session] {
    leaving.isEmpty ? sessions : sessions.filter { !leaving.contains($0.id) }
  }

  func staying(_ list: ChatList) -> ChatList {
    guard !leaving.isEmpty else { return list }
    var list = list
    list.chats.removeAll { leaving.contains($0.id) }
    return list
  }

  /// A header button's tooltip: what it does and its key. While a chat or a terminal shows, letters
  /// are typed into it, so no key is named.
  func tip(_ action: SessionAction, on s: Session) -> String {
    let label = action.label(for: s)
    return action.key.isEmpty || detailTab != .proof ? label : "\(label) (\(action.key))"
  }

  /// ⋯'s Verify again, on a session with a pull request. It is the Mac's alone, so not a
  /// SessionAction the web shares.
  public static let verifyAgainKey = "v"

  /// The web's bare keys on an open session (`sessionRows`): each session action's own key where
  /// the action applies, v to verify again, n for a new chat in it and c for a new session.
  public func handleSessionKey(_ key: String, session s: Session) -> Bool {
    guard !Self.isTypingText else { return false }
    if let action = SessionAction(key: key) {
      guard applies(action, to: s) else { return false }
      act(action, on: s)
      return true
    }
    switch key {
    case Self.verifyAgainKey:
      guard capabilities.contains(.machineContent), s.prNumber != nil else { return false }
      verifyAgain(s)
    case "n":
      guard capabilities.contains(.machineContent) else { return false }
      newChatSessionID = s.id
    case "c":
      guard capabilities.contains(.machineContent) else { return false }
      isNewSessionShown = true
    case "?": isShortcutsShown = true
    default: return false
    }
    return true
  }
}
