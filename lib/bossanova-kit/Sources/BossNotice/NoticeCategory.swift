#if os(iOS) || os(macOS)
import BossCore
import UserNotifications

// The system looks up a notification's answers by the name of a category the app registered, so each
// question gets a category of its own, registered just before its notification shows.
extension UNNotificationCategory {
  private static let prefix = "question:"
  /// How many questions keep their answers. Older notifications still open the app.
  private static let kept = 20

  #if os(iOS)
  private static var unlockIcon: UNNotificationActionIcon? { UNNotificationActionIcon(systemImageName: "faceid") }
  #else
  private static var unlockIcon: UNNotificationActionIcon? { nil }
  #endif

  /// Nil when the question can only be answered in the app.
  public convenience init?(_ notice: QuestionNotice, questionID: String) {
    guard !notice.actions.isEmpty else { return nil }
    let actions = notice.actions.map { action -> UNNotificationAction in
      switch action.kind {
      case .reply:
        UNTextInputNotificationAction(
          identifier: action.id, title: action.title, options: [], textInputButtonTitle: "Send", textInputPlaceholder: "Your answer")
      case .open: UNNotificationAction(identifier: action.id, title: action.title, options: .foreground)
      case .option:
        UNNotificationAction(
          identifier: action.id, title: action.title, options: action.needsUnlock ? .authenticationRequired : [],
          icon: action.needsUnlock ? Self.unlockIcon : nil)
      }
    }
    // The time leads the name, so sorting finds the oldest.
    let stamp = String(format: "%012.0f", Date().timeIntervalSince1970)
    self.init(identifier: "\(Self.prefix)\(stamp):\(questionID)", actions: actions, intentIdentifiers: [])
  }

  public func register() async {
    let center = UNUserNotificationCenter.current()
    let others = await center.notificationCategories()
    let questions = others.filter { $0.identifier.hasPrefix(Self.prefix) }.sorted { $0.identifier > $1.identifier }
    center.setNotificationCategories(
      others.filter { !$0.identifier.hasPrefix(Self.prefix) }.union(questions.prefix(Self.kept - 1)).union([self]))
    // Setting returns before the system has stored them; reading back waits for it.
    _ = await center.notificationCategories()
  }
}
#endif
