import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The list: a large title, then Needs you, Working and Idle groups of dense single-line rows.
public struct SessionListView: View {
  @Bindable var model: AppModel
  @SharedReader(.sessions) var list
  /// The groups folded to their bands, as the web's fold caret folds them.
  @State var folded: Set<String> = []
  /// Columns the filters emptied that the operator showed again; each can be hidden again.
  @State var shownAgain: Set<String> = []
  /// Whether the board's Hidden columns rail is folded to its heading.
  @State var isHiddenFolded = false
  /// The list row two fingers are moving.
  @State var swipe = RowSwipe()
  /// Whether the board or the list has the keyboard, which Enter in Find in view hands it.
  @FocusState var isListFocused: Bool
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @SharedReader(.organizations) var organizations
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews
  @SharedReader(.offlineMachines) var offlineMachines

  public init(model: AppModel) {
    self.model = model
  }

  var visible: [Session] { visible(leaving: model.leaving) }
  /// `leaving` are the sessions archived that Undo can still bring back.
  func visible(leaving: Set<String>) -> [Session] {
    model.visible(leaving.isEmpty ? list.sessions : list.sessions.filter { !leaving.contains($0.id) }, repositories: repositories)
  }
  /// The sessions on the page: the visible ones, idle ones included.
  var onPage: [Session] { SessionGrouping.unfiltered(visible, showIdle: true) }
  var isBoard: Bool { model.shownLayout == .board }
  var grouping: ListGrouping { model.shownGrouping(savedViews) }
  var subSessions: SubSessions { model.shownSubSessions(savedViews) }
  var groups: [ListGroup] { groups(onPage) }
  func groups(_ onPage: [Session]) -> [ListGroup] {
    // Families are of every session, snoozed and filtered ones too, so a rollup does not change
    // with the filter.
    SessionGrouping.boardGroups(
      visible: onPage, unfiltered: SessionGrouping.unfiltered(list.sessions, showIdle: true),
      grouping: grouping, ordering: model.ordering, layout: model.shownLayout, repositories: repositories,
      machines: machines, families: SessionFamilies(list.sessions), subSessions: subSessions)
  }
  func columns(of groups: [ListGroup]) -> BoardColumns {
    SessionGrouping.boardColumns(groups, filtered: isBoard && model.isFiltered, shownAgain: shownAgain)
  }
  /// What is drawn: the board's shown columns, or the list's groups.
  var drawn: [ListGroup] {
    let groups = self.groups
    return isBoard ? columns(of: groups).shown : groups
  }

  /// What a group draws, given what is folded; the board folds no column.
  func items(of g: ListGroup) -> [ListItem] {
    SessionGrouping.drawnItems(g, isFolded: !isBoard && !g.isBare && folded.contains(g.id), subSessions: subSessions)
  }
  var rows: [ListItem] { drawn.flatMap(items(of:)) }

  /// The sessions with a row on screen, in display order.
  var ordered: [Session] { sessions(in: rows) }
  func sessions(in rows: [ListItem]) -> [Session] {
    SessionGrouping.lines(rows, isOpen: model.isFamilyOpen).compactMap(\.session)
  }
  /// What the keys move through: the board's drawn columns, or the list as one column.
  var grid: [[String]] {
    isBoard
      ? drawn.map { SessionGrouping.rowIDs(items(of: $0), isOpen: model.isFamilyOpen) }
      : [SessionGrouping.rowIDs(rows, isOpen: model.isFamilyOpen, includesParentNames: true)]
  }
  var standIns: [String: String] {
    SessionGrouping.standIns(rows, isOpen: model.isFamilyOpen, includesParentNames: !isBoard)
  }

  /// Archiving the highlighted session leaves the highlight on the row that takes its place, so the
  /// keys go on from there.
  func moveHighlight(off leaving: Set<String>, before: Set<String>) {
    guard let id = model.highlightedSessionID, leaving.contains(id), !before.contains(id) else { return }
    let groups = groups(SessionGrouping.unfiltered(visible(leaving: before), showIdle: true))
    let order = sessions(in: (isBoard ? columns(of: groups).shown : groups).flatMap(items(of:))).map(\.id)
    guard let at = order.firstIndex(of: id) else { return }
    model.highlightedSessionID = (order[(at + 1)...] + order[..<at].reversed()).first { !leaving.contains($0) }
  }

  /// Sessions the filters and Find leave off the page, which Clear filters brings back.
  var hiddenCount: Int {
    model.isFiltered ? SessionGrouping.hiddenCount(model.staying(list.sessions), visible: visible, showIdle: true) : 0
  }
  var snoozed: [Session] { model.staying(list.sessions).filter(\.snoozedUntilChange) }

  public var body: some View {
    VStack(spacing: 0) {
      SessionsHeader(model: model, sessions: SessionGrouping.listed(model.staying(list.sessions)), names: names, crumb: crumb)
      if let account = model.account, let cloud = account.expiredSignIn { SignInExpiredLine(account: account, cloud: cloud) }
      // Only over rows: with none, the list says why it could not load.
      if !list.sessions.isEmpty {
        ReadNoticeBar(model: model)
        OfflineLine(model: model, offline: offlineMachines.beside(list.sessions))
      }
      SessionOffers(model: model)
      // Fills the pane, so an empty state centres below the header instead of pulling it down.
      content.frame(maxWidth: .infinity, maxHeight: .infinity)
      // Under the board or the list; filters that leave nothing box it in the empty state instead.
      if !list.sessions.isEmpty, !(model.isFiltered && onPage.isEmpty) {
        SessionsFoot(
          hidden: hiddenCount, snoozed: snoozed, clear: model.clearFilters, unsnooze: model.unsnooze,
          canUnsnooze: model.capabilities.contains([.sessionActions, .snooze]))
      }
    }
      .background(Palette.content)
      .onAppear { model.startFollowingSessionsRead() }
      .navigationTitle(model.title(repositories: repositories, machines: machines, organizations: organizations))
      .toolbar(removing: .title)
      // Narrow minimums let the window shrink past the web's breakpoints: rows drop their chips
      // and reference first, and the board scrolls sideways through its columns.
      .navigationSplitViewColumnWidth(
        min: model.shownLayout == .board ? Metrics.boardColumnWidth + Metrics.listInset * 2 : Metrics.listMinWidth,
        ideal: model.shownLayout == .board ? 860 : Metrics.listWidth, max: model.shownLayout == .board ? 1600 : 720)
      // The web's list keys: the arrows and j and k move the highlight, Enter opens it. On the
      // board ← and → change column; in the list ← folds a parent, and → unfolds a folded one, else
      // opens, as Enter does.
      .onKeyPress(keys: [.upArrow, .downArrow, .leftArrow, .rightArrow, .return, .escape]) { press in
        // After v the keys walk the view tabs until Esc, ↓ or Enter hands them back.
        if model.focusedViewTab != nil {
          return model.handleViewTabKey(press.key, isMoving: press.modifiers.contains(.option), saved: savedViews) ? .handled : .ignored
        }
        switch (press.key, isBoard) {
        case (.escape, _): return .ignored
        case (.upArrow, _): model.moveSelection(.up, in: grid, standIns: standIns)
        case (.downArrow, _): model.moveSelection(.down, in: grid, standIns: standIns)
        case (.leftArrow, true): model.moveSelection(.left, in: grid, standIns: standIns)
        case (.rightArrow, true): model.moveSelection(.right, in: grid, standIns: standIns)
        case (.leftArrow, false): return model.foldHighlighted(open: false, in: rows) ? .handled : .ignored
        case (.rightArrow, false):
          if model.foldHighlighted(open: true, in: rows) { return .handled }
          return model.openHighlighted(in: ordered) ? .handled : .ignored
        default:
          if !isBoard, model.toggleHighlightedParentName(in: rows) { return .handled }
          return model.openHighlighted(in: ordered) ? .handled : .ignored
        }
        return .handled
      }
      .onKeyPress(characters: .alphanumerics.union(CharacterSet(charactersIn: "?")), phases: .down) { press in
        guard press.modifiers.isEmpty || press.modifiers == .shift else { return .ignored }
        return model.handleListKey(press.characters, columns: grid, standIns: standIns) ? .handled : .ignored
      }
      .onChange(of: model.leaving) { before, leaving in moveHighlight(off: leaving, before: before) }
      // Enter in Find in view: the first session Find left, with the keyboard, so the arrows walk
      // the results. With nothing found the keyboard stays in the box.
      .onChange(of: model.listFocusRequest) {
        if model.highlightFirst(in: grid) { isListFocused = true }
      }
      // Arriving here, at launch or back from a session, the keys walk the sessions at once rather
      // than after a click; an open Find in view keeps the keyboard. Focus set on appear is lost,
      // so it waits a turn.
      .task {
        await Task.yield()
        if !model.isFindShown { isListFocused = true }
      }
      // The view tabs borrow the list's keys, so the ring goes when the list loses them.
      .onChange(of: isListFocused) { _, focused in
        if !focused { model.focusedViewTab = nil }
      }
  }

  func isNeedsYou(_ g: ListGroup) -> Bool { grouping == .status && g.id == SessionGroup.needs.rawValue }

  /// A group's band and its rows: folded, none, or a parent group's that need the person.
  func section(_ g: ListGroup) -> some View {
    Section {
      if isNeedsYou(g), !folded.contains(g.id) {
        MergeOrderLine(sessions: g.sessions, model: model).padding(.horizontal, Scale.sp20).padding(.vertical, Scale.sp6)
      }
      ForEach(SessionGrouping.lines(items(of: g), isOpen: model.isFamilyOpen)) { line in self.line(line) }
    } header: {
      if !g.isBare {
        GroupHeader(
          label: g.label, glyph: g.glyph(grouping),
          count: SessionGrouping.groupCount(g, filtered: model.isFiltered),
          rollup: g.family?.rollup.text, isFolded: folded.contains(g.id)) {
          if folded.contains(g.id) { folded.remove(g.id) } else { folded.insert(g.id) }
        } trailing: {
          if isNeedsYou(g) {
            CatchUpButton(sessions: g.sessions, model: model)
          }
        }
        // The band is held over the rows scrolling under it, so it carries the pane's ground.
        .background(Palette.content)
      }
    }
  }

  @ViewBuilder func line(_ line: ListLine) -> some View {
    switch line {
    case .row(let r, let isIndented):
      row(r.session, crumb: r.crumb).padding(.leading, isIndented ? Scale.sp20 : 0)
    case .parent(let item):
      let isOpen = model.isFamilyOpen(item.family.key)
      ParentListRow(
        item: item, isOpen: isOpen, isHighlighted: model.highlightedSessionID == item.rowID,
        showsTicketChip: model.properties.contains(.ticket), toggle: { model.setFamily(item, open: !isOpen) }
      ) {
        if let s = item.header { row(s, disclosure: item.canFold ? isOpen : nil) }
      }
      .id(item.rowID)
    case .note(let text, _):
      FamilyText(text: text)
        .padding(.leading, Scale.sp20 * 2)
        .padding(.bottom, Scale.sp6)
    }
  }

  func row(_ s: Session, crumb: SessionFamily? = nil, disclosure: Bool? = nil) -> some View {
    VStack(alignment: .leading, spacing: 0) {
      drawn(s, crumb: crumb, disclosure: disclosure)
      SessionNotices(session: s, model: model, place: .row)
    }
    .id(s.id)
  }

  func drawn(_ s: Session, crumb: SessionFamily?, disclosure: Bool?) -> some View {
    SessionRow(
      session: s, model: model, isHighlighted: model.highlightedSessionID == s.id, crumb: crumb,
      disclosure: disclosure)
      // A click opens the session, as on the web; the keys only move the highlight.
      .pressable { model.openRow(s) }
      .contextMenu { SessionMenu(session: s, model: model) }
      .modifier(SwipeableRow(session: s, swipe: swipe))
  }

  @ViewBuilder var content: some View {
    // Grouping a long list takes a few milliseconds, so one pass over the page does it once. The
    // key handlers group again when a key is pressed.
    let groups = self.groups
    let columns = columns(of: groups)
    let drawn = isBoard ? columns.shown : groups
    if list.sessions.isEmpty, $list.isLoading || (list.isAwaitingAnswer && $list.loadError == nil) {
      ProgressView().controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
    } else if list.sessions.isEmpty, let error = $list.loadError {
      LoadErrorState(error: error, model: model)
    } else if list.sessions.isEmpty {
      NoSessionsListed(offline: offlineMachines.beside(list.sessions), isFiltered: model.isFiltered) {
        Button("New session") { model.isNewSessionShown = true }
          .primaryButton()
          .disabled(!model.capabilities.contains(.machineContent))
      }
    } else if drawn.isEmpty, columns.hidden.isEmpty || model.isFiltered {
      // Filters that leave nothing say so, with the way back boxed under the title, as the web's
      // NoSessions; with nothing filtered, every session is snoozed or idle and hidden.
      if model.showsPlainNeedsYou {
        NothingNeedsYou(sessions: list.sessions)
      } else if model.isFiltered {
        NoSessions(
          search: model.search, hidden: hiddenCount, snoozed: snoozed, clear: model.clearFilters, unsnooze: model.unsnooze,
          canUnsnooze: model.capabilities.contains([.sessionActions, .snooze]))
      } else {
        EmptyState(title: "No sessions")
      }
    } else if isBoard {
      SessionBoard(
        columns: columns, grouping: grouping, subSessions: subSessions, isFiltered: model.isFiltered,
        shownAgain: $shownAgain, isHiddenFolded: $isHiddenFolded, model: model
      )
      .focused($isListFocused)
    } else {
      // Plain rows, as the web draws its list: no system separators or selection, the group bands
      // held at the top while their rows scroll under them.
      ScrollViewReader { proxy in
        ScrollView {
          LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
            ForEach(groups) { g in section(g) }
          }
          .padding(.bottom, Scale.sp12)
        }
        .scrollIndicators(.automatic)
        .modifier(HearsSwipes(swipe: swipe, model: model, sessions: list.sessions))
        // Takes focus so the list's keys reach it, as the board does; the highlight shows where.
        .focusable()
        .focusEffectDisabled()
        .focused($isListFocused)
        // VoiceOver's rotor jumps straight between the sessions of each group.
        .accessibilityRotor("Sessions that need you") {
          ForEach(groups.filter { $0.id == SessionGroup.needs.rawValue }.flatMap(\.sessions)) { s in
            AccessibilityRotorEntry(s.displayTitle, id: s.id)
          }
        }
        .accessibilityRotor("All sessions") {
          ForEach(sessions(in: drawn.flatMap(items(of:)))) { s in AccessibilityRotorEntry(s.displayTitle, id: s.id) }
        }
        .onChange(of: model.highlightedSessionID) {
          if let id = model.highlightedSessionID { withAnimation(.snappy(duration: 0.12)) { proxy.scrollTo(id) } }
        }
        .onAppear { if let id = model.highlightedSessionID { proxy.scrollTo(id, anchor: .center) } }
      }
    }
  }

  /// What the breadcrumb names after Sessions: the view, saved view or picks; nil on All sessions.
  var crumb: String? {
    model.savedViewID == nil && model.quick.isEmpty && model.view == .all
      ? nil : model.title(repositories: repositories, machines: machines, organizations: organizations)
  }

  var names: [String: String] {
    model.facetNames(repositories: repositories, machines: machines, organizations: organizations)
  }
}

/// A group's band in the list (SessionsGroupList.css `.sessions-group-band`): 36pt, inset 8 and
/// rounded on the band fill, a fold caret, the group's status glyph, its name and its count.
struct GroupHeader<Trailing: View>: View {
  let label: String
  let glyph: StatusGlyph.Kind?
  /// "3", or "3 / 5" while filtered.
  let count: String
  /// Grouped by parent: the parent's rollup.
  var rollup: String?
  let isFolded: Bool
  let toggle: () -> Void
  @ViewBuilder var trailing: Trailing
  @State var isCaretHovered = false

  var body: some View {
    HStack(spacing: Scale.sp8) {
      Button(action: toggle) {
        Image(web: isFolded ? .caretR : .caret, size: Scale.iconLg)
          .foregroundStyle(isCaretHovered ? Palette.secondary : Token.caretDim)
          .frame(width: 20, height: 20)
          .contentShape(Circle())
      }
      .buttonStyle(.plain)
      .onHover { isCaretHovered = $0 }
      .padding(.trailing, -Scale.sp2)
      .accessibilityLabel(isFolded ? "Expand group" : "Collapse group")
      .accessibilityValue(isFolded ? "Collapsed" : "Expanded")
      Group { if let glyph { StatusGlyph(kind: glyph) } }.frame(width: Scale.iconLg)
      Text(label).fontWeight(.medium).foregroundStyle(Palette.body)
      Text(count).monospacedDigit().foregroundStyle(Palette.secondary)
      Spacer(minLength: 0)
      if let rollup, !rollup.isEmpty { FamilyText(text: rollup).lineLimit(1) }
      trailing
    }
    .font(.system(size: Scale.fsSmall))
    .padding(.horizontal, Scale.sp8)
    .frame(height: Scale.hCtlXl)
    .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.band))
    .padding(.horizontal, Scale.sp8)
    .padding(.vertical, Scale.sp2)
    .accessibilityElement(children: .contain)
    .accessibilityAddTraits(.isHeader)
  }
}

/// A session in the list layout (SessionRow.tsx `.session-row`): the card's facts on one 44pt line,
/// led by the confidence icon, then the reference, the title, the chips, the status and the age.
/// As the window narrows the chips go first, then the reference. One that needs the operator says
/// its kind and why, keeps its repository and PR at every width, and offers its one action.
struct SessionRow: View {
  let session: Session
  let model: AppModel
  /// The keys' highlight: the web's selected row, filled and ringed.
  var isHighlighted = false
  /// The menu bar panel's row: the web's row with its chips gone, as below 860pt, but keeping the
  /// full reference column, so the repository and PR number show on every row.
  var isCompact = false
  /// The parent to name on a sub-session drawn away from its parent's row.
  var crumb: SessionFamily?
  /// On a parent's own row that folds: whether it is open.
  var disclosure: Bool?
  /// Brings forward the window a row's action shows in; the menu bar panel passes the way to it.
  var present: @MainActor () -> Void = {}
  @Dependency(\.date.now) var now
  @State var isHovered = false

  /// The row under the keys or the pointer, a step past the groups' headings in both themes.
  static let highlight = Token.active

  var body: some View {
    let ask = session.ask
    HStack(spacing: Scale.sp10) {
      if model.properties.contains(.confidence) {
        // As the web's row: every row leads with the glyph, dashes before confidence is known.
        let mark = session.confidence.mark ?? (.none, "No confidence yet")
        ConfidenceIcon(glyph: mark.glyph).help(mark.label).accessibilityLabel(mark.label)
      }
      if let ask {
        asking(ask)
      } else {
        quiet
      }
    }
    .padding(.leading, Scale.sp12)
    .padding(.trailing, Scale.sp18)
    .padding(.vertical, ask == nil ? 0 : Scale.sp6)
    .frame(minHeight: Scale.hRow)
    // The hover and selection layer, inset 8 from the pane with the control's corners.
    .background(
      RoundedRectangle(cornerRadius: Scale.rControl)
        .fill(isHighlighted || isHovered ? Self.highlight : .clear)
        .overlay { if isHighlighted { RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.rowRing, lineWidth: 1) } })
    .environment(\.isOnHighlight, isHighlighted || isHovered)
    .contentShape(Rectangle())
    .onHover { isHovered = $0 }
    .padding(.horizontal, Scale.sp8)
    // A row with buttons keeps them reachable on their own.
    .accessibilityElement(children: ask == nil ? .combine : .contain)
    .accessibilityValue(disclosure.map { $0 ? "Expanded" : "Collapsed" } ?? "")
    .accessibilityAddTraits(isHighlighted ? .isSelected : [])
    .accessibilityIdentifier("session-row-\(session.id)")
  }

  /// The rest of a row that asks nothing.
  @ViewBuilder var quiet: some View {
    if isCompact {
      // The panel has one width, so every row keeps its reference and a wide status takes its
      // room from the title.
      line(reference: 136, chips: false)
    } else {
      ViewThatFits(in: .horizontal) {
        line(reference: 136, chips: true)
        line(reference: 136, chips: false)
        line(reference: nil, chips: false)
      }
    }
    StatusPill(status: session.status).fixedSize()
    if model.properties.contains(.updated) {
      Text(RelativeTime.rowAge(session.updatedAt, now: now))
        .font(.system(size: Scale.fsMini))
        .monospacedDigit()
        .foregroundStyle(Palette.secondary)
        .frame(width: 52, alignment: .trailing)
    }
  }

  /// The rest of a row that needs the operator: its kind, the title over why and where, and the
  /// one action. Too narrow for one line of these, the kind and the action take their own.
  func asking(_ ask: RowAsk) -> some View {
    let tag = AskTag(kind: ask.kind, isBusy: session.hasActiveChat)
    let actions = AskActions(session: session, ask: ask, model: model, answersHere: !isCompact, present: present)
    return ViewThatFits(in: .horizontal) {
      HStack(spacing: Scale.sp10) {
        tag.frame(width: Metrics.askKindWidth, alignment: .leading)
        askText.frame(minWidth: 180, idealWidth: 180, maxWidth: .infinity, alignment: .leading)
        if !isCompact { SessionChips(session: session, properties: model.properties).fixedSize() }
        actions
      }
      VStack(alignment: .leading, spacing: Scale.sp4) {
        HStack(spacing: Scale.sp8) {
          tag
          Spacer(minLength: 0)
          actions
        }
        askText.frame(maxWidth: .infinity, alignment: .leading)
      }
    }
  }

  var askText: some View {
    let reason = session.needLine(now: now)
    let age = model.properties.contains(.updated) ? RelativeTime.rowAge(session.updatedAt, now: now) : ""
    let place = [session.reference(showingRepository: model.properties.contains(.repository)), age]
      .filter { !$0.isEmpty }.joined(separator: " · ")
    return VStack(alignment: .leading, spacing: 0) {
      title
      HStack(spacing: Scale.sp6) {
        if let crumb {
          ParentCrumb(family: crumb)
          Text("·").foregroundStyle(Palette.secondary)
        }
        if !reason.isEmpty {
          Text(reason).foregroundStyle(Palette.body).lineLimit(1).truncationMode(.tail).help(reason)
        }
        Text(reason.isEmpty ? place : "· \(place)")
          .foregroundStyle(Palette.secondary).lineLimit(1).layoutPriority(1)
      }
      .font(.system(size: Scale.fsMini))
    }
  }

  /// The row's middle: the reference in a column `reference` wide, when there is one, then the
  /// title and the chips.
  func line(reference: CGFloat?, chips showsChips: Bool) -> some View {
    HStack(spacing: Scale.sp10) {
      if let reference {
        SessionReference(session: session, showsRepository: model.properties.contains(.repository))
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
          .truncationMode(.tail)
          .frame(width: reference, alignment: .leading)
      }
      if let crumb { ParentCrumb(family: crumb) }
      title.frame(minWidth: isCompact ? 0 : 120, maxWidth: .infinity, alignment: .leading)
      if showsChips { SessionChips(session: session, properties: model.properties).fixedSize() }
    }
  }

  @ViewBuilder var title: some View {
    if model.renamingSessionID == session.id {
      RenameField(initial: session.title) { title in
        LookedAt.shared.did(session.id)
        model.rename(session, to: title)
        model.renamingSessionID = nil
      }
      .font(Typography.row)
    } else {
      HStack(spacing: Scale.sp6) {
        if session.isNameLoading {
          LoadingName(seed: session.id)
        } else {
          Text(session.displayTitle)
            .fontWeight(.medium)
            .foregroundStyle(Token.text)
            .lineLimit(1)
            .truncationMode(.tail)
        }
        NewMark(session: session)
      }
    }
  }
}

/// An empty, not-found or failed page as the web's (shared/ui/EmptyState.tsx `.ui-empty`): a title
/// and a line, centred in the room the page leaves, with no box or icon, and the actions under them.
struct EmptyState<Actions: View>: View {
  let title: String
  var message = ""
  /// A failure: the title in red.
  var isDanger = false
  @ViewBuilder var actions: Actions

  var body: some View {
    VStack(spacing: Scale.sp8) {
      Text(title).fontWeight(.medium).foregroundStyle(isDanger ? Token.red : Palette.body)
      if !message.isEmpty { Text(message).foregroundStyle(Palette.secondary).textSelection(.enabled) }
      HStack(spacing: Scale.sp8) { actions }
    }
    .font(.system(size: Scale.fsSmall))
    .multilineTextAlignment(.center)
    .padding(Scale.sp24)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .accessibilityElement(children: .contain)
  }
}

/// In place of a list with no session: the offline machines its sessions are on, or first run when
/// the account's machines are known not to be offline. `actions` are offered while another machine
/// is connected.
struct NoSessionsListed<Actions: View>: View {
  let offline: OfflineMachines
  var isFiltered = false
  @ViewBuilder var actions: Actions
  @Dependency(\.date.now) var now

  var body: some View {
    switch offline.empty {
    case .offline:
      // Reworded as the time passes.
      TimelineView(.periodic(from: .now, by: 30)) { _ in
        EmptyState(title: offline.title, message: offline.detail(isFiltered: isFiltered, now: now)) {
          if offline.isAnyConnected { actions }
        }
      }
    case .loading: ProgressView().controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
    case .noSessions: EmptyState(title: "No sessions")
    case .firstRun:
      EmptyState(title: "No sessions yet", message: "Start one, and an agent works on it in its own copy of your project.") { actions }
    }
  }
}

/// A list that could not load. When the cloud refuses the stored sign-in, it offers a fresh one in
/// place, and when it refuses this Mac as unapproved, the approval request, because the message
/// alone leaves nothing to click. The menu bar panel is too short for the request itself, so there
/// it sends the person to Security & access.
struct LoadErrorState: View {
  let error: any Error
  let model: AppModel
  var isCompact = false
  @Environment(\.openSettings) var openSettings

  /// This Mac's bossd is not up yet, as on a first launch, so nothing is wrong. `runBoss` tells the
  /// moment before the first check from an app that never makes one.
  var isStarting: Bool {
    guard !model.router.current.crossesNetwork else { return false }
    return model.daemon?.phase == .starting || (model.daemon == nil && model.runBoss != nil)
  }

  var title: String {
    model.isCloudOnly && model.account?.isSignedIn != true ? "Sign in to see your sessions" : "Your sessions couldn’t be loaded"
  }

  enum Remedy { case signInAgain, signIn, tryAgain }

  /// What gets the list back, so that no failure leaves the page without a button.
  var remedy: Remedy {
    if model.account != nil, (error as? BackendError)?.kind == .unauthenticated { return .signInAgain }
    return model.isCloudOnly && model.account?.isSignedIn != true ? .signIn : .tryAgain
  }

  var body: some View {
    if (error as? BackendError) == .deviceNotApproved, let account = model.account, account.isSignedIn,
      let cloud = model.router.current as? CloudBackend
    {
      if isCompact {
        EmptyState(title: "This Mac is not approved yet", message: error.localizedDescription) {
          Button("Approve this Mac…") {
            model.requestDeviceApproval(cloud: cloud)
            model.requestedSettingsPage = .security
            openSettings()
            NSApp.activate()
          }
          .pillButton(.accent, small: true)
        }
      } else {
        DeviceApprovalPane(model: model, account: account, cloud: cloud)
      }
    } else if isStarting {
      VStack(spacing: Scale.sp12) {
        ProgressView().controlSize(.small)
        Text("Getting Bossanova ready…").font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
    } else if !model.router.current.crossesNetwork, let start = model.startDaemon, case .stopped(let why) = model.daemon?.phase {
      EmptyState(title: "Bossanova couldn’t start on this Mac", message: why) {
        Button("Try Again", action: start).pillButton(.accent, small: true)
      }
    } else {
      EmptyState(title: title, message: error.localizedDescription) {
        switch remedy {
        case .signInAgain: Button("Sign In Again") { model.account?.signInAgain() }.pillButton(.accent, small: true)
        // The first run's account step shows the code to approve.
        case .signIn: Button("Sign In…") { model.hasCompletedFirstRun = false }.pillButton(.accent, small: true)
        case .tryAgain: Button("Try Again") { model.router.readAgain() }.pillButton(small: true)
        }
      }
    }
  }
}

/// The request Settings shows, started as the pane appears, for an account that shows sessions only
/// to approved devices. Once another device approves this Mac, the backend swaps and the list reads
/// again by itself.
struct DeviceApprovalPane: View {
  let model: AppModel
  let account: AccountModel
  let cloud: CloudBackend

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp16) {
        VStack(alignment: .leading, spacing: Scale.sp6) {
          Text("Approve this Mac")
            .font(.system(size: Scale.fsLarge, weight: .semibold))
            .foregroundStyle(Palette.title)
          Text("Your account shows sessions only on approved devices. Approve this Mac from one of your other devices, using the steps below.")
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, Scale.sp16)
        CloudDeviceEnrolSection(model: model, account: account, cloud: cloud)
          .id(CloudDeviceEnrolSection.Identity(account: account, cloud: cloud))
      }
      .frame(maxWidth: SettingsMetrics.column, alignment: .leading)
      .padding(Scale.sp24)
      .frame(maxWidth: .infinity)
    }
    .defaultScrollAnchor(.center, for: .alignment)
    .onAppear { model.requestDeviceApproval(cloud: cloud) }
  }
}

extension EmptyState where Actions == EmptyView {
  init(title: String, message: String = "", isDanger: Bool = false) {
    self.init(title: title, message: message, isDanger: isDanger) { EmptyView() }
  }
}

extension Color {
  init?(hex: String) {
    guard let c = RGBHex(hex) else { return nil }
    self.init(red: c.0, green: c.1, blue: c.2)
  }
}

func RGBHex(_ s: String) -> (Double, Double, Double)? {
  var h = s
  if h.hasPrefix("#") { h.removeFirst() }
  guard h.count == 6, let v = UInt32(h, radix: 16) else { return nil }
  return (Double((v >> 16) & 0xff) / 255, Double((v >> 8) & 0xff) / 255, Double(v & 0xff) / 255)
}


