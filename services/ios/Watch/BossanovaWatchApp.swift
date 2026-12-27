import BossCore
import SwiftUI
import UserNotifications
import WatchKit

@main
struct BossanovaWatchApp: App {
  @WKApplicationDelegateAdaptor private var delegate: WatchDelegate

  var body: some Scene {
    WindowGroup { WatchRoot(model: .shared) }
      .backgroundTask(.appRefresh(WatchDelegate.refresh)) {
        await WatchModel.shared.refresh()
        await WatchDelegate.refreshLater()
      }
    AlertScenes()
  }
}

@MainActor
final class WatchDelegate: NSObject, WKApplicationDelegate {
  static let refresh = "refresh"

  func applicationDidFinishLaunching() {
    UNUserNotificationCenter.current().delegate = self
    _ = WatchModel.shared
    PhoneLink.shared.start()
    Self.refreshLater()
    #if DEBUG
      // A watch without its iPhone has no other way to be allowed alerts.
      if WatchDemo.screen == "alerts" { UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { _, _ in } }
      if let parts = WatchDemo.screen?.split(separator: "/"), let last = parts.last.map(String.init), let item = WatchModel.shared.state?.item(last) {
        WatchModel.shared.open(last)
        switch parts.first {
        case "reply", "type": WatchModel.shared.reply(to: item)
        case "merge" where parts.count > 1: WatchModel.shared.askMerge(item)
        case "send": WatchModel.shared.send(item.choices.first.map { .choice($0.index) } ?? .words("Go on"), to: item)
        default: break
        }
      }
    #endif
  }

  /// Keeps the watch face right on a day without a notification. watchOS decides when.
  static func refreshLater() {
    WKApplication.shared().scheduleBackgroundRefresh(withPreferredDate: Date(timeIntervalSinceNow: 30 * 60), userInfo: refresh as NSString) { _ in }
  }
}

extension WatchDelegate: @MainActor UNUserNotificationCenterDelegate {
  /// A tap on an alert opens what it is about, unless its own button already has. With a completion
  /// handler, because the async form calls back off the main thread, where watchOS ends the app.
  func userNotificationCenter(
    _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler done: @escaping () -> Void
  ) {
    if let item = WatchItem(notice: response.notification.request.content.userInfo), WatchModel.shared.exchange == nil {
      WatchModel.shared.heard(of: item)
      let isVague = item.chatID.isEmpty
      WatchModel.shared.open(isVague ? WatchModel.shared.state?.newest(in: item.sessionID)?.id ?? item.id : item.id)
    }
    done()
  }

  /// Already in the app, so a tap on the wrist is enough: the page is there.
  func userNotificationCenter(
    _ center: UNUserNotificationCenter, willPresent notification: UNNotification,
    withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void
  ) { done([.banner, .list, .sound]) }
}
