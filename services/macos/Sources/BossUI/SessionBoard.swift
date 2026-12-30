import BossClient
import BossCore
import Dependencies
import SwiftUI

/// The board (services/web/src/features/sessions/components/SessionsBoard.css): 348pt columns,
/// 300pt in a narrower window, each a band fading from `--col-head` down its body, headed by the
/// group's glyph, name and count. The same groups, ordering, filters and selection as the list.
/// While filtered, the columns the filters emptied fold into a Hidden columns rail at the right.
struct SessionBoard: View {
  let columns: BoardColumns
  let grouping: ListGrouping
  let subSessions: SubSessions
  let isFiltered: Bool
  @Binding var shownAgain: Set<String>
  @Binding var isHiddenFolded: Bool
  @Bindable var model: AppModel

  var body: some View {
    GeometryReader { g in
      // The web narrows its columns below 1180 pixels of window.
      let width: CGFloat = g.size.width + Metrics.sidebarWidth < 1180 ? 300 : 348
      ScrollViewReader { proxy in
        ScrollView(.horizontal) {
          HStack(alignment: .top, spacing: 0) {
            ForEach(columns.shown) { group in column(group).frame(width: width).id(group.id) }
            if !columns.hidden.isEmpty {
              Spacer(minLength: 0)
              HiddenColumns(
                columns: columns.hidden, grouping: grouping, model: model, isFolded: $isHiddenFolded) { shownAgain.insert($0) }
            }
          }
          .padding(.horizontal, Scale.sp4)
          .frame(minWidth: g.size.width, minHeight: g.size.height, maxHeight: g.size.height, alignment: .topLeading)
        }
        // ← and → can take the highlight to a column out of sight; it scrolls into view.
        .onChange(of: model.highlightedSessionID) {
          guard let id = model.highlightedSessionID,
            let group = columns.shown.first(where: { rowIDs($0).contains(id) })
          else { return }
          withAnimation(.snappy(duration: 0.12)) { proxy.scrollTo(group.id) }
        }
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
        Text(SessionGrouping.groupCount(group, filtered: isFiltered)).foregroundStyle(Palette.secondary)
        Spacer(minLength: 0)
        if grouping == .status, group.id == SessionGroup.needs.rawValue {
          CatchUpButton(sessions: group.sessions, model: model)
        }
        if isFiltered, shownAgain.contains(group.id), group.items.isEmpty {
          Button { shownAgain.remove(group.id) } label: { Label("Hide this column", web: .x, size: Scale.iconMd) }
            .labelStyle(.iconOnly)
            .buttonStyle(AddFilterStyle())
            .help("Hide this column")
        }
      }
      .font(.system(size: Scale.fsSmall))
      .padding(.top, Scale.sp4)
      .padding(.leading, Scale.sp18)
      .padding(.trailing, Scale.sp12)
      .frame(height: 50)
      if grouping == .status, group.id == SessionGroup.needs.rawValue {
        MergeOrderLine(sessions: group.sessions, model: model).padding(.horizontal, 13)
      }
      if let rollup = group.family?.rollup.text, !rollup.isEmpty {
        FamilyText(text: rollup).padding(.leading, Scale.sp18).padding(.top, -Scale.sp8)
      }
      ScrollViewReader { proxy in
      ScrollView(.vertical) {
        LazyVStack(spacing: Scale.sp8) {
          ForEach(lines(group)) { line in self.line(line) }
        }
        .padding(.top, 9)
        .padding(.horizontal, 13)
        .padding(.bottom, Scale.sp8)
      }
      .scrollIndicators(.never)
      // The keys' highlight stays in sight, as the web scrolls it to the nearest edge.
      .onChange(of: model.highlightedSessionID) {
        if let id = model.highlightedSessionID, rowIDs(group).contains(id) { proxy.scrollTo(id) }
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

  func glyph(_ group: ListGroup) -> StatusGlyph.Kind? { group.glyph(grouping) }

  func items(_ group: ListGroup) -> [ListItem] {
    SessionGrouping.drawnItems(group, isFolded: false, subSessions: subSessions)
  }

  func lines(_ group: ListGroup) -> [ListLine] { SessionGrouping.lines(items(group), isOpen: model.isFamilyOpen) }

  func rowIDs(_ group: ListGroup) -> [String] { SessionGrouping.rowIDs(items(group), isOpen: model.isFamilyOpen) }

  @ViewBuilder func line(_ line: ListLine) -> some View {
    switch line {
    case .row(let r, let isIndented):
      card(r.session, crumb: r.crumb).padding(.leading, isIndented ? Scale.sp20 : 0)
    case .parent(let item):
      let isOpen = model.isFamilyOpen(item.family.key)
      ParentCard(
        item: item, isOpen: isOpen, isSelected: item.header.map { model.highlightedSessionID == $0.id } ?? false,
        showsTicketChip: model.properties.contains(.ticket), toggle: { model.setFamily(item, open: !isOpen) }
      ) {
        if let s = item.header { card(s, isSurfaced: false, disclosure: item.canFold ? isOpen : nil) }
      }
      .id(item.rowID)
    case .note(let text, _):
      FamilyText(text: text)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.leading, Scale.sp20 + Scale.sp12)
    }
  }

  func card(_ s: Session, crumb: SessionFamily? = nil, isSurfaced: Bool = true, disclosure: Bool? = nil) -> some View {
    SessionCard(
      session: s, model: model, isSelected: model.highlightedSessionID == s.id, crumb: crumb, isSurfaced: isSurfaced,
      disclosure: disclosure
    )
    .id(s.id)
    .pressable { model.openRow(s) }
    .contextMenu { SessionMenu(session: s, model: model) }
  }
}

/// The board's Hidden columns rail (SessionsBoard.css `.sessions-hidden-cols`): a folding heading,
/// then a tile per column the filters emptied, with its glyph, name and `0 / total`. A tile shows
/// its column again.
struct HiddenColumns: View {
  let columns: [ListGroup]
  let grouping: ListGrouping
  let model: AppModel
  @Binding var isFolded: Bool
  let show: (String) -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Button { isFolded.toggle() } label: {
        HStack(spacing: Scale.sp4) {
          Image(web: isFolded ? .caretR : .caret, size: Scale.sp18).foregroundStyle(Palette.secondary)
          Text("Hidden columns")
        }
        .font(.system(size: Scale.fsMini, weight: .medium))
        .foregroundStyle(Palette.body)
        .padding(.leading, Scale.sp4)
        .padding(.trailing, Scale.sp8)
        .frame(height: Scale.hCtlSm)
        .contentShape(Capsule())
      }
      .buttonStyle(.plain)
      .accessibilityValue(isFolded ? "Collapsed" : "Expanded")
      .padding(.leading, Scale.sp5)
      .padding(.bottom, Scale.sp12 + Scale.sp1)
      if !isFolded {
        ForEach(columns) { group in tile(group) }
      }
    }
    .padding(.top, Scale.sp12 + Scale.sp1)
    .padding(.horizontal, Scale.sp6)
    .frame(width: Scale.panelWMd, alignment: .leading)
  }

  func tile(_ group: ListGroup) -> some View {
    Button { show(group.id) } label: {
      HStack(spacing: Scale.sp14) {
        if let glyph = group.glyph(grouping) { StatusGlyph(kind: glyph) }
        Text(group.label).fontWeight(.medium).foregroundStyle(Token.text)
        Spacer(minLength: 0)
        Text("0 / \(group.total)").foregroundStyle(Palette.secondary)
      }
      .font(.system(size: Scale.fsSmall))
      .padding(.horizontal, Scale.sp12)
      .frame(height: Scale.sp20 * 2 + 1)
      .background(
        RoundedRectangle(cornerRadius: Scale.rControl).fill(Palette.card)
          .shadow(color: Palette.cardShadow, radius: 1, y: 0.5)
          .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.tileBorder, lineWidth: Scale.strokeHair)))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .help("Show this column")
    .padding(.bottom, Scale.sp10)
  }
}

extension ListGroup {
  /// The status glyph a group leads with on the board and in the list; none by repository.
  func glyph(_ grouping: ListGrouping) -> StatusGlyph.Kind? {
    switch grouping {
    case .status: SessionGroup(rawValue: id)?.glyph
    case .needs: SessionNeed(rawValue: id)?.glyph ?? .idle
    case .repository, .machine, .parent, .ungrouped: nil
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
  /// The parent to name on a sub-session drawn away from its parent's row.
  var crumb: SessionFamily?
  /// False on a parent's card, which draws the ground for it and its rollup together.
  var isSurfaced = true
  /// On a parent's own card that folds: whether it is open.
  var disclosure: Bool?
  @Dependency(\.date.now) var now
  @State var isHovered = false

  var properties: [RowProperty] { model.properties }

  var body: some View {
    let ask = session.ask
    VStack(alignment: .leading, spacing: 0) {
      HStack(spacing: Scale.sp8) {
        if let ask { AskTag(kind: ask.kind, isBusy: session.hasActiveChat) }
        SessionReference(session: session, showsRepository: properties.contains(.repository))
          .font(.system(size: Scale.fsMini))
          .tracking(Scale.fsMini * -0.02)
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
        Spacer(minLength: 0)
        // In the row, so a long repository name is cut short before it; taller than the row, it hangs below.
        HStack(spacing: Scale.sp8) {
          NewMark(session: session, word: true)
          if ask == nil { StatusPill(status: session.status) }
        }
        .fixedSize()
        .frame(height: 14.5, alignment: .top)
      }
      .frame(height: 14.5, alignment: .leading)
      .padding(.leading, Scale.sp4)
      if let crumb {
        ParentCrumb(family: crumb)
          .padding(.top, Scale.sp6)
          .padding(.leading, Scale.sp4)
          .padding(.trailing, ask == nil ? 34 : 0)
      }
      Group {
        if session.isNameLoading {
          LoadingName(seed: session.id).padding(.vertical, Scale.sp2)
        } else {
          Text(session.displayTitle)
            .font(.system(size: Scale.fsSmall, weight: .medium))
            .foregroundStyle(Palette.title)
            .lineLimit(2)
            .fixedSize(horizontal: false, vertical: true)
        }
      }
        .padding(.top, Scale.sp6)
        .padding(.leading, Scale.sp4)
        .padding(.trailing, ask == nil ? 34 : 0)
      let reason = session.needLine(now: now)
      if !reason.isEmpty {
        Text(reason)
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.body)
          .lineLimit(3)
          .fixedSize(horizontal: false, vertical: true)
          .padding(.top, Scale.sp2)
          .padding(.leading, Scale.sp4)
          .help(reason)
      }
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
      if let ask {
        AskActions(session: session, ask: ask, model: model)
          .frame(maxWidth: .infinity, alignment: .trailing)
          .padding(.top, Scale.sp6)
      }
      SessionNotices(session: session, model: model, place: .card).padding(.top, Scale.sp8)
    }
    .padding(Scale.sp8)
    .frame(maxWidth: .infinity, alignment: .leading)
    .modifier(CardGround(isSurfaced: isSurfaced, isHovered: isHovered, isSelected: isSelected))
    .contentShape(Rectangle())
    .onHover { isHovered = $0 }
    // A card with buttons keeps them reachable on their own.
    .accessibilityElement(children: ask == nil && !session.hasNotice(now: now) ? .combine : .contain)
    .accessibilityValue(disclosure.map { $0 ? "Expanded" : "Collapsed" } ?? "")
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

/// A card's own ground, or none inside a parent's card.
private struct CardGround: ViewModifier {
  let isSurfaced: Bool
  let isHovered: Bool
  let isSelected: Bool

  func body(content: Content) -> some View {
    if isSurfaced { content.cardSurface(isHovered: isHovered, isSelected: isSelected) } else { content }
  }
}
