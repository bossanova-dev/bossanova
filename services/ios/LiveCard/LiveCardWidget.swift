import ActivityKit
import BossApp
import BossCore
import SwiftUI
import WidgetKit

/// Draws the live card on the Lock Screen and in the Dynamic Island.
@main
struct LiveCardWidget: Widget {
  var body: some WidgetConfiguration {
    ActivityConfiguration(for: LiveCardAttributes.self) { context in
      LiveCardView(card: context.state, isStale: context.isStale, title: Self.title)
        .environment(\.colorScheme, .dark)
        .activityBackgroundTint(Palette.liveCard)
    } dynamicIsland: { context in
      let card = context.state
      return DynamicIsland {
        DynamicIslandExpandedRegion(.bottom) {
          // The island is black in either theme.
          LiveCardView(card: card, isStale: context.isStale, title: Self.title).environment(\.colorScheme, .dark)
        }
      } compactLeading: {
        LiveCardCount.needs(card).environment(\.colorScheme, .dark)
      } compactTrailing: {
        LiveCardCount.working(card).environment(\.colorScheme, .dark)
      } minimal: {
        (card.needs > 0 ? LiveCardCount.needs(card) : .working(card)).environment(\.colorScheme, .dark)
      }
    }
  }

  static func title(_ sessionID: String) -> String? { SessionTitles.shared?.title(of: sessionID) }
}
