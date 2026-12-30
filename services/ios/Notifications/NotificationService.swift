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
    var about: [String: Any] = ["session_id": id, "need": need.rawValue]
    about["chat_id"] = info["chat_id"]
    about["alert"] = info["alert"]
    content.userInfo = about.merging([WatchItem.noticeKey: item.noticeValue]) { $1 }
    content.categoryIdentifier = NoticeSlots.need
    guard !title.isEmpty else { return show(content) }
    content.title = title
    content.body = need.notice
    // The app leaves no keys while "Answer from the notification" is off.
    let asked = need == .answer ? Self.asked(info, sessionID: id, title: title, agent: agent) : nil
    guard let asked else { return show(content) }
    if !asked.notice.body.isEmpty { content.body = asked.notice.body }
    content.userInfo = about.merging(asked.info) { $1 }.merging([WatchItem.noticeKey: asked.item.noticeValue]) { $1 }
    guard let slot = NoticeSlots.shared?.borrow(for: asked.id),
      let category = UNNotificationCategory(asked.notice, questionID: asked.id, slot: slot)
    else { return show(content) }
    content.categoryIdentifier = category.identifier
    // iOS takes the reply from any thread, and nothing here touches either again.
    nonisolated(unsafe) let (reply, ready, answers) = (show, content, category)
    Task {
      await answers.register()
      reply(ready)
    }
  }

  private struct Asked {
    let id: String
    let notice: QuestionNotice
    let item: WatchItem
    /// What the app needs to send an answer.
    let info: [String: Any]
  }

  private static func asked(_ info: [AnyHashable: Any], sessionID id: String, title: String, agent: String) -> Asked? {
    let keys = SharedContentKeys().load()
    if let payload = info["task"] as? String, let sealed = SealedTask(payload: payload, sessionID: id, keys: keys) {
      let task = sealed.task
      return Asked(
        id: task.id, notice: QuestionNotice(task, isCut: sealed.isCut),
        item: WatchItem(task, sessionID: id, session: title, agent: agent, isCut: sealed.isCut),
        info: ["chat_id": task.chatID, "task_id": task.id, "answers": task.options])
    }
    guard let payload = info["question"] as? String, let sealed = SealedQuestion(payload: payload, sessionID: id, keys: keys) else { return nil }
    return Asked(
      id: sealed.question.id, notice: QuestionNotice(sealed.question, agent: agent),
      item: WatchItem(sealed.question, sessionID: id, chatID: sealed.chatID, session: title, agent: agent, since: Date()),
      info: ["chat_id": sealed.chatID, "question_id": sealed.question.id])
  }
}
