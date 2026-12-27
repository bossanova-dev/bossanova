import BossCore
import BossNotice
import UserNotifications

/// Puts a session's own title in a push notification before iOS shows it, and its question with the
/// answers behind a long press. The server can read neither, so it sends the session's id, what the
/// session needs, and the question still encrypted.
final class NotificationService: UNNotificationServiceExtension {
  override func didReceive(
    _ request: UNNotificationRequest, withContentHandler show: @escaping (UNNotificationContent) -> Void
  ) {
    let info = request.content.userInfo
    guard let id = info["session_id"] as? String, let need = (info["need"] as? String).flatMap(SessionNeed.init),
      let titles = SessionTitles.shared, let title = titles.title(of: id), !title.isEmpty,
      let content = request.content.mutableCopy() as? UNMutableNotificationContent
    else { return show(request.content) }
    content.title = title
    content.body = need.notice
    // The app leaves no keys while "Answer from the notification" is off.
    guard need == .answer, let payload = info["question"] as? String,
      let asked = SealedQuestion(payload: payload, sessionID: id, keys: SharedContentKeys().load())
    else { return show(content) }
    let notice = QuestionNotice(asked.question, agent: titles.agent(of: id) ?? "The agent")
    if !notice.body.isEmpty { content.body = notice.body }
    content.userInfo = ["session_id": id, "need": need.rawValue, "chat_id": asked.chatID, "question_id": asked.question.id]
    guard let category = UNNotificationCategory(notice, questionID: asked.question.id) else { return show(content) }
    content.categoryIdentifier = category.identifier
    // iOS takes the reply from any thread, and nothing here touches either again.
    nonisolated(unsafe) let (reply, ready, answers) = (show, content, category)
    Task {
      await answers.register()
      reply(ready)
    }
  }
}
