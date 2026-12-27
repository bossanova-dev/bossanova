import BossCore
import BossNotice
import UserNotifications

/// Puts a session's own title in a push notification before iOS shows it, and its question with the
/// answers behind a long press. The server can read neither, so it sends the session's id, what the
/// session needs, and the question still encrypted. An Apple Watch gets the same alert, with what its
/// app needs to draw the question and its answers.
final class NotificationService: UNNotificationServiceExtension {
  override func didReceive(
    _ request: UNNotificationRequest, withContentHandler show: @escaping (UNNotificationContent) -> Void
  ) {
    let info = request.content.userInfo
    guard let id = info["session_id"] as? String, let need = (info["need"] as? String).flatMap(SessionNeed.init),
      let content = request.content.mutableCopy() as? UNMutableNotificationContent
    else { return show(request.content) }
    let titles = SessionTitles.shared
    let title = titles?.title(of: id) ?? ""
    let agent = titles?.agent(of: id) ?? "The agent"
    let item = WatchItem(need, sessionID: id, session: title.isEmpty ? content.title : title, agent: agent)
    content.userInfo = ["session_id": id, "need": need.rawValue, WatchItem.noticeKey: item.noticeValue]
    content.categoryIdentifier = NoticeSlots.need
    guard !title.isEmpty else { return show(content) }
    content.title = title
    content.body = need.notice
    // The app leaves no keys while "Answer from the notification" is off.
    guard need == .answer, let payload = info["question"] as? String,
      let asked = SealedQuestion(payload: payload, sessionID: id, keys: SharedContentKeys().load())
    else { return show(content) }
    let notice = QuestionNotice(asked.question, agent: agent)
    let asking = WatchItem(asked.question, sessionID: id, chatID: asked.chatID, session: title, agent: agent, since: Date())
    if !notice.body.isEmpty { content.body = notice.body }
    content.userInfo = ["session_id": id, "need": need.rawValue, "chat_id": asked.chatID, "question_id": asked.question.id]
    content.userInfo[WatchItem.noticeKey] = asking.noticeValue
    guard let slot = NoticeSlots.shared?.borrow(for: asked.question.id),
      let category = UNNotificationCategory(notice, questionID: asked.question.id, slot: slot)
    else { return show(content) }
    content.categoryIdentifier = category.identifier
    // iOS takes the reply from any thread, and nothing here touches either again.
    nonisolated(unsafe) let (reply, ready, answers) = (show, content, category)
    Task {
      await answers.register()
      reply(ready)
    }
  }
}
