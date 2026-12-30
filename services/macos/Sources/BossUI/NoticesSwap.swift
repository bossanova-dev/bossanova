import BossApp
import SwiftUI

/// Tells the model when the shown chat changes by itself, as when another chat asks: a reply being
/// typed must not go on in the new chat's box. Both layouts of a session's chats use it.
struct NoticesSwap: ViewModifier {
  let model: AppModel
  /// What the person picked the chat by. When that changed, they opened the new one.
  let picked: [String?]
  let chatID: String?
  var isShown = true

  private struct Shown: Equatable {
    var picked: [String?]
    var chatID: String?
  }

  func body(content: Content) -> some View {
    content.onChange(of: Shown(picked: picked, chatID: chatID)) { old, new in
      guard isShown, old.picked == new.picked, old.chatID != nil, new.chatID != old.chatID else { return }
      guard let id = new.chatID else {
        // Its place went to the chat list, where letters are shortcuts.
        if !model.hasLeftReply { model.dropStrayTyping() }
        return
      }
      // The picked chat arriving in the list is no swap.
      if id != model.selectedChatID { model.chatSwapped(to: id) }
    }
  }
}
