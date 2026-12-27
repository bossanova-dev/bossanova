import BossCore
import SwiftUI
import WidgetKit

/// What needs the person, on the watch face and in the Smart Stack. A tap opens the first of them,
/// ready to answer.
@main
struct NeedsYouWidget: Widget {
  static let kind = "needs-you"

  var body: some WidgetConfiguration {
    StaticConfiguration(kind: Self.kind, provider: Provider()) { FaceView(state: $0.state) }
      .configurationDisplayName("Needs you")
      .description("How many sessions need you, and what the first one asks.")
      .supportedFamilies([.accessoryRectangular, .accessoryCircular, .accessoryCorner, .accessoryInline])
  }
}

struct FaceEntry: TimelineEntry {
  let date: Date
  let state: WatchState?
  /// Brings the widget up in the Smart Stack while something waits.
  var relevance: TimelineEntryRelevance? { TimelineEntryRelevance(score: state?.needs.isEmpty == false ? 90 : 0) }
}

struct Provider: TimelineProvider {
  func placeholder(in context: Context) -> FaceEntry { FaceEntry(date: Date(), state: Self.sample) }

  func getSnapshot(in context: Context, completion: @escaping (FaceEntry) -> Void) {
    completion(FaceEntry(date: Date(), state: context.isPreview ? Self.sample : WatchMemory().load()))
  }

  /// The watch app redraws it whenever the state changes, so nothing here runs on a clock.
  func getTimeline(in context: Context, completion: @escaping (Timeline<FaceEntry>) -> Void) {
    completion(Timeline(entries: [FaceEntry(date: Date(), state: WatchMemory().load())], policy: .never))
  }

  /// For the gallery, where the person's own questions have no place.
  private static let sample = WatchState(
    needs: [WatchItem(ChatQuestion(id: "q", text: "Which region should the bucket use?"), sessionID: "s", chatID: "c", session: "Image uploads", agent: "Claude", since: Date())],
    needsCount: 3, asOf: Date())
}

struct FaceView: View {
  let state: WatchState?
  @Environment(\.widgetFamily) private var family

  var body: some View { FaceShape(state: state, family: family) }
}

struct FaceShape: View {
  let state: WatchState?
  let family: WidgetFamily

  private var first: WatchItem? { state?.needs.first }
  private var count: Int { state?.needsCount ?? 0 }
  /// Signed out, or never heard from the iPhone, so there is nothing to count.
  private var isUnknown: Bool { state?.isSignedIn != true }
  private var words: String {
    if isUnknown { return state == nil ? "Open Bossanova" : "Sign in on your iPhone" }
    return count == 0 ? "Nothing needs you" : count == 1 ? "1 needs you" : "\(count) need you"
  }
  private var restSymbol: String { isUnknown ? "iphone" : "checkmark" }
  private var restColor: Color { isUnknown ? Ink.dim : Ink.green }

  var body: some View {
    Group {
      switch family {
      case .accessoryRectangular: rectangle
      case .accessoryInline: Label(words, systemImage: first?.kind.symbol ?? restSymbol)
      case .accessoryCorner: corner
      default: circle
      }
    }
    .containerBackground(for: .widget) { if let first { first.kind.color.opacity(0.25) } }
    .widgetURL(first?.link)
  }

  private var circle: some View {
    ZStack {
      AccessoryWidgetBackground()
      if let first {
        VStack(spacing: -1) {
          Image(systemName: first.kind.symbol).font(.system(size: 13, weight: .semibold)).foregroundStyle(first.kind.color).widgetAccentable()
          Text("\(count)").font(.system(size: 20, weight: .bold, design: .rounded)).minimumScaleFactor(0.6)
        }
      } else {
        Image(systemName: restSymbol).font(.system(size: 19, weight: .bold)).foregroundStyle(restColor).widgetAccentable()
      }
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(words)
  }

  private var corner: some View {
    Text(count > 0 ? "\(count)" : isUnknown ? "–" : "✓")
      .font(.system(size: 26, weight: .bold, design: .rounded))
      .foregroundStyle(first?.kind.color ?? restColor)
      .widgetAccentable()
      .widgetLabel(first?.session ?? words)
      .accessibilityLabel(words)
  }

  @ViewBuilder private var rectangle: some View {
    if let first {
      VStack(alignment: .leading, spacing: 1) {
        HStack(spacing: 4) {
          Image(systemName: first.kind.symbol).foregroundStyle(first.kind.color).accessibilityLabel(first.kind.label)
          Text(first.session).lineLimit(1)
          Spacer(minLength: 2)
          if count > 1 { Text("+\(count - 1)").monospacedDigit().accessibilityLabel("\(count - 1) more") }
        }
        .font(.footnote.weight(.semibold))
        .widgetAccentable()
        Text(first.line).font(.headline.weight(.medium)).lineLimit(2).minimumScaleFactor(0.85).privacySensitive()
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
      .accessibilityElement(children: .combine)
    } else {
      HStack(spacing: 7) {
        Image(systemName: isUnknown ? "iphone" : "checkmark.circle.fill").font(.title3).foregroundStyle(restColor).widgetAccentable()
        VStack(alignment: .leading, spacing: 0) {
          Text(words).font(.headline)
          if let working = state?.workingCount, working > 0 { Text("\(working) working").font(.footnote).foregroundStyle(.secondary) }
        }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
    }
  }
}
