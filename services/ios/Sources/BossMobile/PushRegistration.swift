import BossApp
import BossClient
import BossCore
import BossCrypto
import BossNotice
import Foundation
import Observation
import UIKit
import UserNotifications

/// Has this iPhone notified when a session starts needing the person: asks iOS for permission,
/// gives the cloud the token Apple issues, opens the session a tapped notification names, and sends
/// an answer picked on the notification itself.
@MainActor @Observable
public final class PushRegistration: NSObject {
  /// The parts of iOS a test stands in for.
  struct System {
    var status: @MainActor () async -> UNAuthorizationStatus
    var ask: @MainActor () async -> Void
    /// Allowed before the app asked for a number on its icon. Asking again then adds it, without a prompt.
    var lacksBadge: @MainActor () async -> Bool = { false }
    var register: @MainActor () -> Void
    var unregister: @MainActor () -> Void
    /// Leaves the notification extension the keys that open a question; none takes them back.
    var share: @MainActor ([KeyRef: Data]) -> Void = { _ in }
    /// Tells the person an answer did not go, as a notification of its own.
    var warn: @MainActor (_ title: String, _ body: String, _ sessionID: String, _ chatID: String) -> Void = { _, _, _, _ in }

    var badge: @MainActor (Int) -> Void = { _ in }

    static let live = System(
      status: { await UNUserNotificationCenter.current().notificationSettings().authorizationStatus },
      ask: { _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]) },
      lacksBadge: { await UNUserNotificationCenter.current().notificationSettings().badgeSetting == .notSupported },
      register: { UIApplication.shared.registerForRemoteNotifications() },
      unregister: { UIApplication.shared.unregisterForRemoteNotifications() },
      share: { SharedContentKeys().save($0) },
      warn: { title, body, sessionID, chatID in
        let content = UNMutableNotificationContent()
        (content.title, content.body, content.sound) = (title, body, .default)
        content.userInfo = ["session_id": sessionID, "chat_id": chatID, "need": SessionNeed.answer.rawValue]
        UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "unanswered:\(sessionID)", content: content, trigger: nil))
      },
      badge: { UNUserNotificationCenter.current().setBadgeCount($0) })
  }

  /// iOS refuses this app's notifications, which only the person can change, in iOS Settings.
  private(set) var isRefused = false

  @ObservationIgnored private let model: AppModel
  @ObservationIgnored private let system: System
  @ObservationIgnored private let isSignedIn: @MainActor () -> Bool
  @ObservationIgnored private var token: String?
  /// What the app last counted as needing the person; nil until it could tell.
  @ObservationIgnored private var needs: Int?
  @ObservationIgnored let live: LiveStatus

  #if DEBUG
    private static let isSandbox = true
  #else
    private static let isSandbox = false
  #endif

  public convenience init(model: AppModel) {
    self.init(model: model, system: .live, isSignedIn: { model.account?.isSignedIn == true })
  }

  init(model: AppModel, system: System, cards: any LiveStatus.Cards = SystemCards(), isSignedIn: @escaping @MainActor () -> Bool) {
    self.model = model
    live = LiveStatus(
      model: model, cards: cards, isSandbox: Self.isSandbox, isWanted: { isSignedIn() && model.notifyWhenNeeded && model.showsLiveStatus })
    self.system = system
    self.isSignedIn = isSignedIn
  }

  /// Registers or withdraws this phone to match the account and the setting. Called at sign-in, when
  /// the setting changes and on each return to the app, as Apple may issue a new token at any time.
  func refresh() async {
    guard isSignedIn() else {
      system.unregister()
      system.share([:])
      clearBadge()
      return await live.stop()
    }
    guard model.notifyWhenNeeded else { return await withdraw() }
    let status = await system.status()
    if status == .notDetermined { await system.ask() } else if status != .denied, await system.lacksBadge() { await system.ask() }
    isRefused = await system.status() == .denied
    if let needs { system.badge(needs) }
    if !isRefused { system.register() }
    await live.opened(isOn: !isRefused && model.showsLiveStatus)
    await shareKeys()
  }

  /// The app's list changed. Nil when it cannot tell what needs the person. The server counts the
  /// same while the app is closed (services/bosso/internal/pushnotify/live.go).
  func changed(_ card: LiveCard?) async {
    if let card, isSignedIn(), model.notifyWhenNeeded {
      needs = card.needs
      system.badge(card.needs)
    }
    await live.changed(card)
  }

  /// With no notifications, nothing would keep the number right once the app is closed.
  private func clearBadge() {
    needs = nil
    system.badge(0)
  }

  private func shareKeys() async {
    guard !isRefused, model.answersFromNotification else { return system.share([:]) }
    // An error leaves the keys from last time: the phone may only be offline.
    if let keys = try? await model.router.current.contentKeys(), isSignedIn(), model.answersFromNotification { system.share(keys) }
  }

  /// Apple's answer to registering. A failed send is made again on the next return to the app.
  public func received(_ deviceToken: Data) async {
    let token = deviceToken.hex
    guard isSignedIn(), model.notifyWhenNeeded else { return }
    self.token = token
    try? await model.router.current.registerPushDevice(token: token, isSandbox: Self.isSandbox, purpose: .notification)
  }

  /// Stops notifications to this phone. Unregistering with iOS also kills the token, so an account
  /// that could not be reached still stops.
  func withdraw() async {
    system.unregister()
    clearBadge()
    system.share([:])
    let (backend, token) = (model.router.current, token)
    self.token = nil
    let send = Task {
      await live.stop()
      if let token { try? await backend.unregisterPushDevice(token: token) }
    }
    let limit = Task {
      try? await Task.sleep(for: .seconds(3))
      send.cancel()
    }
    _ = await send.value
    limit.cancel()
  }

  /// Sends the answer picked on a notification. The app may be running only for this, so what goes
  /// wrong is said in another notification.
  func answer(_ answer: QuestionAnswer, sessionID: String, chatID: String, questionID: String) async {
    do {
      try await model.router.current.answerQuestion(sessionID: sessionID, chatID: chatID, questionID: questionID, answer: answer)
    } catch { warn(sessionID: sessionID, chatID: chatID) }
  }

  /// Sends the answer to a task a chat registered, which it takes as words: one of `options`, or the
  /// person's own.
  func answer(_ answer: QuestionAnswer, to task: HumanTask, sessionID: String) async {
    guard let words = answer.words(from: task.options) else { return warn(sessionID: sessionID, chatID: task.chatID) }
    do {
      guard try await model.router.current.closeTask(task, sessionID: sessionID, answer: words) else {
        return warn(sessionID: sessionID, chatID: task.chatID, "That was already answered or dismissed, so your answer wasn’t sent.")
      }
    } catch { warn(sessionID: sessionID, chatID: task.chatID) }
  }

  func warn(sessionID: String, chatID: String, _ why: String = "Your answer didn’t go through. Tap to answer in Bossanova.") {
    system.warn(SessionTitles.shared?.title(of: sessionID) ?? "Bossanova", why, sessionID, chatID)
  }

  /// In a push that shows nothing: the `alert` of a notification to remove, as what it asked is over.
  public static let goneKey = "gone"

  /// Removes that notification from the Lock Screen, which takes it off an Apple Watch too.
  public static func takeBack(_ alert: String, then done: @escaping @MainActor () -> Void) {
    let center = UNUserNotificationCenter.current()
    center.getDeliveredNotifications { shown in
      let ids = shown.filter { $0.request.content.userInfo["alert"] as? String == alert }.map(\.request.identifier)
      center.removeDeliveredNotifications(withIdentifiers: ids)
      Task { @MainActor in done() }
    }
  }

  /// The push that takes the number off the app's icon.
  public static func saysNothingNeedsYou(_ info: [AnyHashable: Any]) -> Bool { (info["aps"] as? [String: Any])?["badge"] as? Int == 0 }

  public func endCard() async { await live.nothingNeedsYou() }

  /// Opens what a notification is about: the devices for one that was let in, a question on the chat that asked it, anything else where
  /// its session opens.
  func open(_ userInfo: [AnyHashable: Any]) {
    if userInfo["screen"] as? String == "devices" { return model.requestedSettingsPage = .devices }
    guard let id = userInfo["session_id"] as? String, !id.isEmpty else { return }
    guard userInfo["need"] as? String == SessionNeed.answer.rawValue else { return model.open(sessionID: id) }
    model.openQuestion(in: id, chatID: userInfo["chat_id"] as? String ?? "")
  }
}

// With completion handlers, because the async forms call back off the main thread, where iOS ends the
// app the moment a notification is tapped.
extension PushRegistration: @MainActor UNUserNotificationCenterDelegate {
  public func userNotificationCenter(
    _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler done: @escaping () -> Void
  ) {
    let info = response.notification.request.content.userInfo
    let id = info["session_id"] as? String ?? ""
    let words = (response as? UNTextInputNotificationResponse)?.userText
    let (question, taskID) = (info["question_id"] as? String, info["task_id"] as? String)
    if let chat = info["chat_id"] as? String, let asked = taskID ?? question {
      let picked = QuestionNotice.read(actionID: response.actionIdentifier, about: asked)
      if let answer = QuestionNotice.answer(actionID: picked.action, reply: words) {
        let task = taskID.map { HumanTask(id: $0, chatID: chat, title: "", options: info["answers"] as? [String] ?? []) }
        Task {
          if !picked.isCurrent {
            warn(sessionID: id, chatID: chat)
          } else if let task {
            await self.answer(answer, to: task, sessionID: id)
          } else {
            await self.answer(answer, sessionID: id, chatID: chat, questionID: asked)
          }
          done()
        }
        return
      }
    }
    open(info)
    done()
  }

  public func userNotificationCenter(
    _ center: UNUserNotificationCenter, willPresent notification: UNNotification,
    withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void
  ) { done(presentation(about: notification.request.content.userInfo["session_id"] as? String)) }

  /// Shown over the app too, except about the session already on screen. A session's title is the
  /// cloud's word, so while a fingerprint is compared the notice only joins the list.
  func presentation(about sessionID: String?) -> UNNotificationPresentationOptions {
    if sessionID != nil, sessionID == model.selectedSessionID { return [] }
    return model.comparisons.isEmpty ? [.banner, .list, .sound] : [.list]
  }
}
