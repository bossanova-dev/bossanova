import BossCore
import SwiftUI

// A parent row and its sub-sessions (services/web/src/features/sessions/components/GroupItems.css):
// the parent's own row or its name over one muted line of rollup, then the sub-sessions indented one
// level. Nothing frames or tints them; the indent is the grouping.

/// Folds or unfolds a parent.
struct FoldButton: View {
  let name: String
  let isOpen: Bool
  let toggle: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: toggle) {
      Image(web: isOpen ? .caret : .caretR, size: Scale.iconLg)
        .foregroundStyle(isHovered ? Palette.secondary : Token.caretDim)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .accessibilityLabel("Sub-sessions of \(name)")
    .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
  }
}

/// "in <parent>", on a sub-session drawn away from its parent's row. A name cut at the edge shows
/// in full on hover.
struct ParentCrumb: View {
  let family: SessionFamily

  var isLoading: Bool { family.parent?.isNameLoading == true }

  var body: some View {
    HStack(spacing: Scale.sp4) {
      Text("in")
      if isLoading {
        LoadingName(seed: family.key, height: Scale.sp10)
      } else {
        Text(family.name)
          .lineLimit(1)
          .truncationMode(.tail)
      }
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.secondary)
    .help(isLoading ? "" : family.name)
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(isLoading ? "Loading" : "in \(family.name)")
  }
}

/// A rollup, or why an open parent draws fewer rows than it counts.
struct FamilyText: View {
  let text: String

  var body: some View {
    Text(text)
      .font(.system(size: Scale.fsMini))
      .monospacedDigit()
      .foregroundStyle(Palette.secondary)
      .fixedSize(horizontal: false, vertical: true)
  }
}

/// A parent in the list: `header`, its own session row, or its name, with the fold caret in the
/// margin the row's content leaves, and the rollup under it.
struct ParentListRow<Header: View>: View {
  let item: FamilyItem
  let isOpen: Bool
  let isHighlighted: Bool
  let showsTicketChip: Bool
  let toggle: () -> Void
  @ViewBuilder let header: Header

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      ZStack(alignment: .topLeading) {
        if item.header != nil { header } else { name }
        if item.canFold {
          // Nudged in so the caret sits inside the highlight's ring.
          FoldButton(name: item.family.name, isOpen: isOpen, toggle: toggle)
            .frame(width: Scale.sp20, height: Scale.hRow)
            .offset(x: Scale.sp4)
        }
      }
      FamilyText(text: item.rollupLine(ticketShown: showsTicketChip))
        .padding(.leading, Scale.sp20)
        .padding(.trailing, Scale.sp18)
        // Drawn up to the row it belongs to, short of crossing its highlight's ring.
        .padding(.top, -Scale.sp2)
        .padding(.bottom, Scale.sp6)
    }
  }

  /// A parent ticket with no session of its own.
  var name: some View {
    Text(item.family.name)
      .fontWeight(.medium)
      .foregroundStyle(Token.text)
      .lineLimit(1)
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.leading, Scale.sp12)
      .padding(.trailing, Scale.sp18)
      .frame(minHeight: Scale.hRow)
      .background(
        RoundedRectangle(cornerRadius: Scale.rControl)
          .fill(isHighlighted ? SessionRow.highlight : .clear)
          .overlay { if isHighlighted { RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.rowRing, lineWidth: 1) } })
      .padding(.horizontal, Scale.sp8)
      .accessibilityElement(children: .combine)
      .accessibilityValue(item.canFold ? (isOpen ? "Expanded" : "Collapsed") : "")
      .accessibilityAddTraits(isHighlighted ? .isSelected : [])
  }
}

/// A parent on the board: one card, as wide as any other, holding `header`, its own session card,
/// or its name, then the fold caret and the rollup.
struct ParentCard<Header: View>: View {
  let item: FamilyItem
  let isOpen: Bool
  let isSelected: Bool
  let showsTicketChip: Bool
  let toggle: () -> Void
  @ViewBuilder let header: Header
  @State var isHovered = false

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      if item.header != nil {
        header
      } else {
        Text(item.family.name)
          .font(.system(size: Scale.fsSmall, weight: .medium))
          .foregroundStyle(Palette.title)
          .lineLimit(2)
          .padding(.horizontal, Scale.sp12)
          .padding(.top, Scale.sp8)
          .padding(.bottom, Scale.sp4)
      }
      // The caret stays by the rollup's first line when the line wraps.
      HStack(alignment: .top, spacing: Scale.sp4) {
        if item.canFold {
          FoldButton(name: item.family.name, isOpen: isOpen, toggle: toggle)
            .frame(width: Scale.hCtlSm, height: Scale.sp16)
        }
        FamilyText(text: item.rollupLine(ticketShown: showsTicketChip))
      }
      .padding(.horizontal, item.canFold ? Scale.sp8 : Scale.sp12)
      .padding(.bottom, Scale.sp8)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .cardSurface(isHovered: isHovered, isSelected: isSelected)
    .onHover { isHovered = $0 }
  }
}

extension View {
  /// A board card's ground, shadow and ring (SessionCard.css).
  func cardSurface(isHovered: Bool, isSelected: Bool) -> some View {
    background(
      RoundedRectangle(cornerRadius: Scale.rControl)
        .fill(isHovered ? Palette.cardHover : Palette.card)
        .shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
    .overlay(
      RoundedRectangle(cornerRadius: Scale.rControl)
        .strokeBorder(isSelected ? Palette.focusRing : Palette.cardRing, lineWidth: isSelected ? 1 : 0.5))
  }
}
