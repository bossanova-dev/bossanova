import AppKit
import BossClient
import BossCore
import BossNotice
import Foundation
import UserNotifications

/// What a notification about a session says, and what can be done from it without opening the app.
struct NeedsYouNotice: Equatable {
  enum Offer: Equatable {
    case nothing
    case answers(QuestionNotice, chatID: String, questionID: String)
    /// Merge… opens the session and asks there; Not now needs no window.
    case merge
  }

  static let mergeAction = "merge"
  static let notNowAction = "not-now"
  static let mergeCategory = "merge"

  let sessionID: String
  let title: String
  let body: String
  var offer: Offer = .nothing
  /// Set when it is about one task of the session, which can have several notices at once.
  var taskID = ""

  static func identifier(_ needID: String) -> String { "needs-\(needID)" }
  private var identifier: String { Self.identifier(taskID.isEmpty ? sessionID : Need.id(sessionID, task: taskID)) }

  var userInfo: [String: String] {
    guard case .answers(_, let chat, let question) = offer else { return ["sessionID": sessionID] }
    return ["sessionID": sessionID, "chatID": chat, "questionID": question]
  }

  var category: UNNotificationCategory? {
    switch offer {
    case .nothing: nil
    case .answers(let notice, _, let questionID): UNNotificationCategory(notice, questionID: questionID)
    case .merge:
      UNNotificationCategory(
        identifier: Self.mergeCategory,
        actions: [
          UNNotificationAction(identifier: Self.mergeAction, title: "Merge…", options: .foreground),
          UNNotificationAction(identifier: Self.notNowAction, title: "Not now"),
        ], intentIdentifiers: [])
    }
  }

  func post() async {
    let content = UNMutableNotificationContent()
    (content.title, content.body, content.userInfo) = (title, body, userInfo)
    content.threadIdentifier = sessionID
    content.sound = .default
    if let category {
      await category.register()
      content.categoryIdentifier = category.identifier
    }
    await NotificationPermission.asked()
    try? await UNUserNotificationCenter.current().add(
      UNNotificationRequest(identifier: identifier, content: content, trigger: nil))
  }
}

extension NeedsYouNotice {
  /// A task is answered in the app, where its details can be read.
  init(_ task: HumanTask, of s: Session) {
    self.init(sessionID: s.id, title: "\(SessionNeed.answer.label): \(s.displayTitle)", body: task.title, taskID: task.id)
  }
}

extension NeedsYouNotifier {
  /// A command longer than a banner shows is approved in the app, where all of it can be read.
  static let readableCommand = 120

  func notice(about s: Session) async -> NeedsYouNotice {
    let title = s.need.map { "\($0.label): \(s.displayTitle)" } ?? s.displayTitle
    var notice = NeedsYouNotice(sessionID: s.id, title: title, body: s.attention.sentence.isEmpty ? s.reference : s.attention.sentence)
    switch s.ask.map({ $0.primary }) {
    case .merge where model.canPerform(.merge, on: s): notice.offer = .merge
    case .answer where s.attention.humanTaskID.isEmpty && model.answersFromNotification && model.capabilities.isSuperset(of: [.machineContent, .answerQuestions]):
      guard let asked = await question(of: s) else { break }
      let words = QuestionNotice(asked, agent: AgentChoice.agentLabel(s.agentName))
      notice = NeedsYouNotice(sessionID: s.id, title: title, body: words.body)
      if !asked.isPermission || (words.body.count <= Self.readableCommand && !words.body.contains("\n")) {
        notice.offer = .answers(words, chatID: s.attention.targetChatID, questionID: asked.id)
      }
    default: break
    }
    return notice
  }

  /// The question the session waits on. The list can say there is one just before its chat does.
  private func question(of s: Session) async -> ChatQuestion? {
    let (backend, chat) = (router.current, s.attention.targetChatID)
    guard !chat.isEmpty else { return nil }
    let read = Task { () -> ChatQuestion? in
      while !Task.isCancelled {
        let last = try? await backend.transcript(sessionID: s.id, chatID: chat, limit: 5).messages.last?.question
        if let last { return last }
        try? await Task.sleep(for: .seconds(1))
      }
      return nil
    }
    let limit = Task {
      try await Task.sleep(for: questionWait)
      read.cancel()
    }
    defer { limit.cancel() }
    return await read.value
  }

  /// Does what the person picked on a notification. A click on the notification itself opens the session.
  func act(_ action: String, reply: String?, info: [String: String]) async {
    guard let id = info["sessionID"] else { return }
    if let chat = info["chatID"], let question = info["questionID"], let answer = QuestionNotice.answer(actionID: action, reply: reply) {
      await send(id, .answered, orSay: "Your answer didn’t go through. Click to answer in Bossanova.") {
        try await $0.answerQuestion(sessionID: id, chatID: chat, questionID: question, answer: answer)
      }
    } else if action == NeedsYouNotice.notNowAction {
      await send(id, .later, orSay: "It couldn’t be put aside. Click to open it in Bossanova.") { try await $0.snoozeSession(id: id) }
    } else {
      showMain()
      model.sidebarSelection = .view(.all)
      model.open(sessionID: id)
      NSApp?.activate()
      if action == NeedsYouNotice.mergeAction, let s = list.sessions.first(where: { $0.id == id }), model.canPerform(.merge, on: s) {
        model.askMerge(s)
      }
    }
  }

  /// Nothing is on screen to say what went wrong, so another notification does.
  private func send(
    _ id: String, _ outcome: CatchUp.Outcome, orSay failure: String, _ body: (any BossBackend) async throws -> Void
  ) async {
    do {
      try await body(router.current)
      LookedAt.shared.did(id)
      if outcome == .later { model.catchUp?.putAside(id) } else { model.catchUp?.finish(id, outcome) }
    } catch {
      let title = list.sessions.first { $0.id == id }?.displayTitle ?? "Bossanova"
      post(NeedsYouNotice(sessionID: id, title: title, body: failure))
    }
  }
}
