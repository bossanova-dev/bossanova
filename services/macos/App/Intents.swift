import AppIntents
import BossClient
import BossCore

/// Shortcuts and Siri: how many sessions need you, from the last list the app saw.
struct NeedsYouCountIntent: AppIntent {
  static let title: LocalizedStringResource = "How Many Sessions Need Me"
  static let description = IntentDescription("Counts the Bossanova sessions waiting on you: a question, a fix, a review or a merge.")

  func perform() async throws -> some IntentResult & ReturnsValue<Int> & ProvidesDialog {
    let n = SessionGrouping.needsYouCount(SessionSnapshot.load()?.sessions ?? [])
    return .result(value: n, dialog: n == 1 ? "1 session needs you." : "\(n) sessions need you.")
  }
}

/// Opens the app on the sessions that need you.
struct OpenNeedsYouIntent: AppIntent {
  static let title: LocalizedStringResource = "Open Sessions That Need Me"
  static let openAppWhenRun = true

  @MainActor
  func perform() async throws -> some IntentResult {
    IntentRouter.shared.pending = .needsYou
    return .result()
  }
}

/// Opens the app's New session card.
struct NewSessionIntent: AppIntent {
  static let title: LocalizedStringResource = "Start a New Session"
  static let openAppWhenRun = true

  @MainActor
  func perform() async throws -> some IntentResult {
    IntentRouter.shared.pending = .newSession
    return .result()
  }
}

struct BossanovaShortcuts: AppShortcutsProvider {
  static var appShortcuts: [AppShortcut] {
    AppShortcut(
      intent: NeedsYouCountIntent(), phrases: ["How many sessions need me in \(.applicationName)"],
      shortTitle: "Sessions That Need Me", systemImageName: "exclamationmark.bubble")
    AppShortcut(
      intent: OpenNeedsYouIntent(), phrases: ["Open what needs me in \(.applicationName)"],
      shortTitle: "Open Needs You", systemImageName: "tray.full")
    AppShortcut(
      intent: NewSessionIntent(), phrases: ["Start a session in \(.applicationName)"],
      shortTitle: "New Session", systemImageName: "plus")
  }
}

/// Hands an intent's request to the window once the app is up.
@MainActor
@Observable
final class IntentRouter {
  static let shared = IntentRouter()
  enum Request { case needsYou, newSession }
  var pending: Request?
}
