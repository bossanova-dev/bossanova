import AppIntents

/// "Reply in Bossanova", from Siri, the Action button or a Shortcut: opens already listening.
struct ReplyIntent: AppIntent {
  static let title: LocalizedStringResource = "Reply"
  static let description = IntentDescription("Answers the first thing that needs you, by voice.")
  static let openAppWhenRun = true

  @MainActor func perform() async throws -> some IntentResult {
    WatchModel.shared.replyWhenReady()
    return .result()
  }
}

struct WhatNeedsMeIntent: AppIntent {
  static let title: LocalizedStringResource = "What Needs Me"
  static let description = IntentDescription("Says how many sessions need you, and what the first one asks.")

  @MainActor func perform() async throws -> some IntentResult & ProvidesDialog {
    await WatchModel.shared.refresh()
    guard let state = WatchModel.shared.state, let first = state.needs.first else { return .result(dialog: "Nothing needs you.") }
    let count = state.needsCount == 1 ? "One session needs you." : "\(state.needsCount) sessions need you."
    return .result(dialog: "\(count) \(first.session): \(first.line)")
  }
}

struct WatchShortcuts: AppShortcutsProvider {
  static let shortcutTileColor = ShortcutTileColor.blue

  static var appShortcuts: [AppShortcut] {
    AppShortcut(intent: ReplyIntent(), phrases: ["Reply in \(.applicationName)", "Answer \(.applicationName)"], shortTitle: "Reply", systemImageName: "mic.fill")
    AppShortcut(intent: WhatNeedsMeIntent(), phrases: ["What needs me in \(.applicationName)"], shortTitle: "What needs me", systemImageName: "questionmark.circle")
  }
}
