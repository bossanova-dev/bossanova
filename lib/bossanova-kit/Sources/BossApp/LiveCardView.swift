#if os(iOS)
import ActivityKit
import BossCore
import SwiftUI

/// The Lock Screen card's identity to iOS, which the app and its widget extension must share by name.
/// The card's words come from `LiveCard`, which the server may send too.
public struct LiveCardAttributes: ActivityAttributes {
  public typealias ContentState = LiveCard
  public let startedAt: Date

  public init(startedAt: Date) { self.startedAt = startedAt }
}

/// The Lock Screen card: how many sessions need the person, and the first few by name. Tapping a session opens it.
public struct LiveCardView: View {
  let card: LiveCard
  let isStale: Bool
  let title: (String) -> String?

  /// `title` finds a session's name on this phone, as the server sends only its id.
  public init(card: LiveCard, isStale: Bool = false, title: @escaping (String) -> String?) {
    (self.card, self.isStale, self.title) = (card, isStale, title)
  }

  public var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      HStack(spacing: Scale.sp8) {
        BrandMark().frame(width: 22, height: 22).clipShape(.rect(cornerRadius: Scale.rSm)).accessibilityHidden(true)
        Text(card.needsWords).font(Font.subheadline.weight(.semibold)).foregroundStyle(Palette.title)
        Spacer(minLength: Scale.sp8)
        if isStale { Text("May be out of date").font(Font.footnote).foregroundStyle(Palette.secondary) }
      }
      ForEach(card.rows) { row in
        if let link = LiveCard.link(to: row.id) { Link(destination: link) { LiveCardRow(row: row, title: title(row.id)) } }
      }
    }
    .padding(Scale.sp16)
  }
}

struct LiveCardRow: View {
  let row: LiveCard.Row
  let title: String?

  var body: some View {
    HStack(spacing: Scale.sp8) {
      StatusGlyph(kind: row.sessionNeed?.glyph ?? .answer)
      Text(title ?? "A session").font(Font.footnote).foregroundStyle(Palette.body).lineLimit(1)
      Spacer(minLength: Scale.sp8)
      Text(row.label).font(Font.caption).foregroundStyle(Palette.secondary)
    }
    .accessibilityElement(children: .combine)
  }
}

/// How many sessions need the person, in the Dynamic Island: the sign on one side of the camera and
/// the number on the other, or both together where there is only one place.
public struct LiveCardCount: View {
  public enum Part { case sign, number, both }
  let card: LiveCard
  let part: Part

  public init(_ card: LiveCard, _ part: Part) { (self.card, self.part) = (card, part) }

  public var body: some View {
    HStack(spacing: Scale.sp4) {
      if part != .number { StatusGlyph(kind: .answer) }
      if part != .sign { Text("\(card.needs)").font(Font.subheadline.weight(.semibold)).monospacedDigit().foregroundStyle(Palette.title) }
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(card.needsWords)
    .accessibilityHidden(part == .sign)
  }
}
#endif
