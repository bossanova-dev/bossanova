import BossClient
import BossCore
import Dependencies
import SwiftUI

/// The board (services/web/src/features/sessions/components/SessionsBoard.css): 348pt columns,
/// 300pt in a narrower window, each a band fading from `--col-head` down its body, headed by the
/// group's glyph, name and count. The same groups, ordering, filters and selection as the list.
struct SessionBoard: View {
  let groups: [ListGroup]
  @Bindable var model: AppModel
  let icon: (ListGroup) -> WebIconName

  var body: some View {
    GeometryReader { g in
      // The web narrows its columns below 1180 pixels of window.
      let width: CGFloat = g.size.width + Metrics.sidebarWidth < 1180 ? 300 : 348
      ScrollView(.horizontal) {
        HStack(alignment: .top, spacing: 0) {
          ForEach(groups) { group in column(group).frame(width: width) }
        }
        .padding(.horizontal, Scale.sp4)
        .frame(height: g.size.height, alignment: .top)
      }
    }
    // Takes focus so the list's keys (arrows, j and k, and the single-key actions) work here too;
    // the selected card's ring shows where focus is.
    .focusable()
    .focusEffectDisabled()
  }

  func column(_ group: ListGroup) -> some View {
    VStack(alignment: .leading, spacing: 0) {
      HStack(spacing: Scale.sp8) {
        if let glyph = glyph(group) { StatusGlyph(kind: glyph) }
        Text(group.label).fontWeight(.medium).foregroundStyle(Palette.body).padding(.leading, Scale.sp2)
        Text("\(group.sessions.count)").foregroundStyle(Palette.secondary)
        Spacer(minLength: 0)
      }
      .font(.system(size: Scale.fsSmall))
      .padding(.top, Scale.sp4)
      .padding(.leading, Scale.sp18)
      .padding(.trailing, Scale.sp12)
      .frame(height: 50)
      ScrollViewReader { proxy in
      ScrollView(.vertical) {
        LazyVStack(spacing: Scale.sp8) {
          ForEach(group.sessions) { s in
            SessionCard(session: s, model: model, isSelected: model.highlightedSessionID == s.id)
              .id(s.id)
              .onTapGesture { model.selectedSessionID = s.id }
              // VoiceOver's press opens the card as a click does.
              .accessibilityAction { model.selectedSessionID = s.id }
              .contextMenu { SessionMenu(session: s, model: model) }
          }
        }
        .padding(.top, 9)
        .padding(.horizontal, 13)
        .padding(.bottom, Scale.sp8)
      }
      .scrollIndicators(.never)
      // The keys' highlight stays in sight, as the web scrolls it to the nearest edge.
      .onChange(of: model.highlightedSessionID) {
        if let id = model.highlightedSessionID, group.sessions.contains(where: { $0.id == id }) { proxy.scrollTo(id) }
      }
      }
    }
    .background(alignment: .top) {
      // The column's band: inset 4pt, its head 46pt of `--col-head` fading to `--col-foot`.
      UnevenRoundedRectangle(topLeadingRadius: Scale.rXs, topTrailingRadius: Scale.rXs)
        .fill(LinearGradient(
          stops: [.init(color: Palette.columnHead, location: 0), .init(color: Palette.columnHead, location: 0.05),
                  .init(color: Palette.columnFoot, location: 1)],
          startPoint: .top, endPoint: .bottom))
        .padding([.top, .horizontal], Scale.sp4)
    }
  }

  func glyph(_ group: ListGroup) -> StatusGlyph.Kind? { group.glyph(model.grouping) }
}

extension ListGroup {
  /// The status glyph a group leads with on the board and in the list; none by repository.
  func glyph(_ grouping: ListGrouping) -> StatusGlyph.Kind? {
    switch grouping {
    case .status: SessionGroup(rawValue: id)?.glyph
    case .needs: SessionNeed(rawValue: id)?.glyph ?? .idle
    case .repository: nil
    }
  }
}

/// A session on the board (services/web/src/features/sessions/components/SessionCard.css): the
/// repository and PR, the small status pill at the top right, the title over at most two lines,
/// the chips, and when it was last updated, on `--card`.
struct SessionCard: View {
  let session: Session
  let model: AppModel
  let isSelected: Bool
  @Dependency(\.date.now) var now
  @State var isHovered = false

  var properties: [RowProperty] { model.properties }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Text(session.reference(showingRepository: properties.contains(.repository)))
        .font(.system(size: Scale.fsMini))
        .tracking(Scale.fsMini * -0.02)
        .foregroundStyle(Palette.secondary)
        .lineLimit(1)
        .frame(height: 14.5, alignment: .leading)
        .padding(.leading, Scale.sp4)
        .padding(.trailing, 34)
      Text(session.displayTitle)
        .font(.system(size: Scale.fsSmall, weight: .medium))
        .foregroundStyle(Palette.title)
        .lineLimit(2)
        .fixedSize(horizontal: false, vertical: true)
        .padding(.top, Scale.sp6)
        .padding(.leading, Scale.sp4)
        .padding(.trailing, 34)
      if hasChips {
        FlowLayout(spacing: Scale.sp4) {
          if properties.contains(.confidence), let mark = session.confidence.mark {
            SessionChip { ConfidenceIcon(glyph: mark.glyph, size: Scale.iconMd) }
              .help(mark.label)
              .accessibilityLabel(mark.label)
          }
          SessionChips(session: session, properties: properties)
        }
        .padding(.top, Scale.sp10)
      }
      if properties.contains(.updated), let u = session.updatedAt {
        Text(RelativeTime.updated(u, now: now))
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.secondary)
          .frame(height: Scale.hCtlSm, alignment: .leading)
          .padding(.top, Scale.sp6)
          .padding(.leading, Scale.sp2)
      }
    }
    .padding(Scale.sp8)
    .frame(maxWidth: .infinity, alignment: .leading)
    .overlay(alignment: .topTrailing) {
      StatusPill(status: session.status)
        .padding(Scale.sp8)
    }
    .background(
      RoundedRectangle(cornerRadius: Scale.rControl)
        .fill(isHovered ? Palette.cardHover : Palette.card)
        .shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
    .overlay(
      RoundedRectangle(cornerRadius: Scale.rControl)
        .strokeBorder(isSelected ? Palette.focusRing : Palette.cardRing, lineWidth: isSelected ? 1 : 0.5))
    .contentShape(Rectangle())
    .onHover { isHovered = $0 }
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
    .accessibilityIdentifier("session-card-\(session.id)")
  }

  var hasChips: Bool {
    (properties.contains(.confidence) && session.confidence.mark != nil)
      || (properties.contains(.size) && session.prNumber != nil)
      || (properties.contains(.ticket) && session.trackerID != nil)
      || (properties.contains(.chats) && (session.chatCount ?? 0) >= 2)
      || (properties.contains(.labels) && !session.labels.isEmpty)
      || session.lacksProofPage
  }
}
