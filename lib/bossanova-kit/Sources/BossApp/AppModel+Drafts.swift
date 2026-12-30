import BossClient
import Foundation

/// Where words are typed besides a chat's reply box, whose draft goes by the chat's own id.
public enum DraftPlace: Sendable, Equatable {
  case newSession, newSessionName
  /// A new schedule's prompt and name.
  case newSchedule, newScheduleName
  /// A new chat's first message, and the note a session is sent back with, by session.
  case newChat(String), sendBack(String)
  /// The words typed under a question's choices.
  case answer(chatID: String, questionID: String)
  case reply(chatID: String)
  /// The person's own words for a task.
  case task(String)

  public var key: String {
    switch self {
    case .newSession: "new-session"
    case .newSessionName: "new-session-name"
    case .newSchedule: "new-schedule"
    case .newScheduleName: "new-schedule-name"
    case .newChat(let id): "new-chat:\(id)"
    case .sendBack(let id): "send-back:\(id)"
    case .answer(let chat, let question): "answer:\(chat):\(question)"
    case .reply(let chat): chat
    case .task(let id): "task:\(id)"
    }
  }
}

extension AppModel {
  /// The words typed at `place` and not sent. Setting it empty forgets them.
  public subscript(draft place: DraftPlace) -> String {
    get { replyDrafts[place.key, default: ""] }
    set { replyDrafts[place.key] = newValue.isEmpty ? nil : newValue }
  }

  /// Puts the drafts on disk under any typed since. A file that cannot be read now is left alone and
  /// tried again later.
  func readDraftStore() {
    guard !isDraftStoreRead, let saved = try? draftStore?.read() else { return }
    isDraftStoreRead = true
    replyDrafts = saved.merging(replyDrafts) { $1 }
  }

  /// Saves once typing pauses, so a key press writes no file.
  func saveDraftsSoon() {
    guard isDraftStoreRead, let draftStore else { return }
    draftSave?.cancel()
    draftSave = Task { [weak self] in
      try? await Task.sleep(for: .milliseconds(400))
      guard !Task.isCancelled, let self else { return }
      draftStore.save(self.replyDrafts)
    }
  }

  /// Forgets every draft and the files beside them, for a person who signs out.
  public func forgetDrafts() {
    isDraftStoreRead = true
    replyDrafts = [:]
    draftSave?.cancel()
    draftStore?.clear()
    forgetReplyFiles()
  }

  /// Opens a session that started but whose first message did not reach its agent. The words go
  /// back in the box to send again, in the chat if there is one.
  public func openUnsent(sessionID: String, message: String, on backend: any BossBackend, because error: any Error) async {
    var chats = backend.chats(sessionID: sessionID).makeAsyncIterator()
    let chat = (try? await chats.next())?.chats.last
    self[draft: chat.map { .reply(chatID: $0.id) } ?? .newChat(sessionID)] = message
    sidebarSelection = .view(.all)
    open(sessionID: sessionID, tab: .chats, chatID: chat?.id)
    banner = Banner(text: "Your first message didn’t get through, so it’s back in the box. \(UndeliveredReason.text(error.localizedDescription))", isError: true)
  }
}
