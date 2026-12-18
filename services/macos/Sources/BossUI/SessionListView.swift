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
  /// Whether the board or the list has the keyboard, which Enter in Find in view hands it.
  @FocusState var isListFocused: Bool
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @SharedReader(.organizations) var organizations
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews

  public init(model: AppModel) {
    self.model = model
  }

  var visible: [Session] { model.visible(list.sessions, repositories: repositories) }
  /// The sessions on the page: the visible ones, idle ones included.
  var onPage: [Session] { SessionGrouping.unfiltered(visible, showIdle: true) }
  var isBoard: Bool { model.shownLayout == .board }
  var groups: [ListGroup] {
    SessionGrouping.boardGroups(
      visible: onPage, unfiltered: SessionGrouping.unfiltered(list.sessions, showIdle: true),
      grouping: model.grouping, ordering: model.ordering, layout: model.shownLayout, repositories: repositories)
  }
  var columns: BoardColumns {
    SessionGrouping.boardColumns(groups, filtered: isBoard && model.isFiltered, shownAgain: shownAgain)
  }
  /// What is drawn: the board's shown columns, or the list's groups.
  var drawn: [ListGroup] { isBoard ? columns.shown : groups }

  /// Rows in display order.
  var ordered: [Session] { drawn.flatMap(\.sessions) }
  /// What the keys move through: the board's drawn columns, or the list as one column.
  var grid: [[String]] { isBoard ? drawn.map { $0.sessions.map(\.id) } : [ordered.map(\.id)] }

  /// Sessions the filters and Find leave off the page, which Clear filters brings back.
  var hiddenCount: Int {
    model.isFiltered ? SessionGrouping.hiddenCount(list.sessions, visible: visible, showIdle: true) : 0
  }
  var snoozed: [Session] { list.sessions.filter(\.snoozedUntilChange) }

  public var body: some View {
    VStack(spacing: 0) {
      SessionsHeader(model: model, sessions: SessionGrouping.listed(list.sessions), names: names, crumb: crumb)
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
      .navigationTitle(model.title(repositories: repositories, machines: machines, organizations: organizations))
      .toolbar(removing: .title)
      // Narrow minimums let the window shrink past the web's breakpoints: rows drop their chips
      // and reference first, and the board scrolls sideways through its columns.
      .navigationSplitViewColumnWidth(
        min: model.shownLayout == .board ? Metrics.boardColumnWidth + Metrics.listInset * 2 : Metrics.listMinWidth,
        ideal: model.shownLayout == .board ? 860 : Metrics.listWidth, max: model.shownLayout == .board ? 1600 : 720)
      // The web's list keys: the arrows and j and k move the highlight, Enter opens it. On the
      // board ← and → change column; in the list → opens, as Enter does.
      .onKeyPress(keys: [.upArrow, .downArrow, .leftArrow, .rightArrow, .return, .escape]) { press in
        // After v the keys walk the view tabs until Esc, ↓ or Enter hands them back.
        if model.focusedViewTab != nil {
          return model.handleViewTabKey(press.key, saved: savedViews) ? .handled : .ignored
        }
        switch (press.key, isBoard) {
        case (.escape, _): return .ignored
        case (.upArrow, _): model.moveSelection(.up, in: grid)
        case (.downArrow, _): model.moveSelection(.down, in: grid)
        case (.leftArrow, true): model.moveSelection(.left, in: grid)
        case (.rightArrow, true): model.moveSelection(.right, in: grid)
        case (.leftArrow, false): return .ignored
        default: return model.openHighlighted(in: ordered) ? .handled : .ignored
        }
        return .handled
      }
      .onKeyPress(characters: .alphanumerics.union(CharacterSet(charactersIn: "?")), phases: .down) { press in
        guard press.modifiers.isEmpty || press.modifiers == .shift else { return .ignored }
        return model.handleListKey(press.characters, columns: grid) ? .handled : .ignored
      }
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

  /// A group's band and, unless folded, its rows.
  func section(_ g: ListGroup) -> some View {
    Section {
      ForEach(folded.contains(g.id) ? [] : g.sessions) { s in row(s) }
    } header: {
      GroupHeader(
        label: g.label, glyph: g.glyph(model.grouping), count: SessionGrouping.groupCount(g, filtered: model.isFiltered),
        isFolded: folded.contains(g.id)) {
        if folded.contains(g.id) { folded.remove(g.id) } else { folded.insert(g.id) }
      }
      // The band is held over the rows scrolling under it, so it carries the pane's ground.
      .background(Palette.content)
    }
  }

  func row(_ s: Session) -> some View {
    SessionRow(session: s, model: model, isHighlighted: model.highlightedSessionID == s.id)
      // A click opens the session, as on the web; the keys only move the highlight.
      .onTapGesture { model.selectedSessionID = s.id }
      .accessibilityAction { model.selectedSessionID = s.id }
      .id(s.id)
      .contextMenu { SessionMenu(session: s, model: model) }
  }

  @ViewBuilder var content: some View {
    if list.sessions.isEmpty, $list.isLoading || (list.isAwaitingAnswer && $list.loadError == nil) {
      ProgressView().controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
    } else if list.sessions.isEmpty, let error = $list.loadError {
      LoadErrorState(error: error, model: model)
    } else if list.sessions.isEmpty {
      EmptyState(title: "No sessions are registered", message: "Start one with New session, or run `boss` in a repository.")
    } else if drawn.isEmpty, columns.hidden.isEmpty || model.isFiltered {
      // Filters that leave nothing say so, with the way back boxed under the title, as the web's
      // NoSessions; with nothing filtered, every session is snoozed or idle and hidden.
      if model.isFiltered {
        NoSessions(
          hidden: hiddenCount, snoozed: snoozed, clear: model.clearFilters, unsnooze: model.unsnooze,
          canUnsnooze: model.capabilities.contains([.sessionActions, .snooze]))
      } else {
        EmptyState(title: "No sessions")
      }
    } else if isBoard {
      SessionBoard(
        columns: columns, isFiltered: model.isFiltered, shownAgain: $shownAgain, isHiddenFolded: $isHiddenFolded,
        model: model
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
          ForEach(ordered) { s in AccessibilityRotorEntry(s.displayTitle, id: s.id) }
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
struct GroupHeader: View {
  let label: String
  let glyph: StatusGlyph.Kind?
  /// "3", or "3 / 5" while filtered.
  let count: String
  let isFolded: Bool
  let toggle: () -> Void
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
    }
    .font(.system(size: Scale.fsSmall))
    .padding(.horizontal, Scale.sp8)
    .frame(height: Scale.hCtlXl)
    .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.band))
    .padding(.horizontal, Scale.sp8)
    .padding(.vertical, Scale.sp2)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(.isHeader)
  }
}

/// A session in the list layout (SessionRow.tsx `.session-row`): the card's facts on one 44pt line,
/// led by the confidence icon, then the reference, the title, the chips, the status and the age.
/// As the window narrows the chips go first, then the reference.
struct SessionRow: View {
  let session: Session
  let model: AppModel
  /// The keys' highlight: the web's selected row, filled and ringed.
  var isHighlighted = false
  /// The menu bar panel's row: the web's row with its chips gone, as below 860pt, but keeping the
  /// full reference column, so the repository and PR number show on every row.
  var isCompact = false
  @Dependency(\.date.now) var now
  @State var isHovered = false

  var body: some View {
    HStack(spacing: Scale.sp10) {
      if model.properties.contains(.confidence) {
        // As the web's row: every row leads with the glyph, dashes before confidence is known.
        let mark = session.confidence.mark ?? (.none, "No confidence yet")
        ConfidenceIcon(glyph: mark.glyph).help(mark.label).accessibilityLabel(mark.label)
      }
      ViewThatFits(in: .horizontal) {
        if isCompact {
          line(reference: 136, chips: false)
        } else {
          line(reference: 136, chips: true)
          line(reference: 136, chips: false)
        }
        line(reference: nil, chips: false)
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
    .padding(.leading, Scale.sp12)
    .padding(.trailing, Scale.sp18)
    .frame(height: Scale.hRow)
    // The hover and selection layer, inset 8 from the pane with the control's corners.
    .background(
      RoundedRectangle(cornerRadius: Scale.rControl)
        .fill(isHighlighted || isHovered ? Token.bg4 : .clear)
        .overlay { if isHighlighted { RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.rowRing, lineWidth: 1) } })
    .contentShape(Rectangle())
    .onHover { isHovered = $0 }
    .padding(.horizontal, Scale.sp8)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(isHighlighted ? .isSelected : [])
    .accessibilityIdentifier("session-row-\(session.id)")
  }

  /// The row's middle: the reference in a column `reference` wide, when there is one, then the
  /// title and the chips.
  func line(reference: CGFloat?, chips showsChips: Bool) -> some View {
    HStack(spacing: Scale.sp10) {
      if let reference {
        Text(session.reference(showingRepository: model.properties.contains(.repository)))
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
          .truncationMode(.tail)
          .frame(width: reference, alignment: .leading)
      }
      // Compact, the title asks for only its minimum, so every row keeps its reference at one width
      // as the web's do, rather than a long title dropping its row's.
      title.frame(minWidth: 120, idealWidth: isCompact ? 120 : nil, maxWidth: .infinity, alignment: .leading)
      if showsChips { SessionChips(session: session, properties: model.properties).fixedSize() }
    }
  }

  @ViewBuilder var title: some View {
    if model.renamingSessionID == session.id {
      RenameField(initial: session.title) { title in
        model.rename(session, to: title)
        model.renamingSessionID = nil
      }
      .font(Typography.row)
    } else {
      Text(session.displayTitle)
        .fontWeight(.medium)
        .foregroundStyle(Token.text)
        .lineLimit(1)
        .truncationMode(.tail)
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

/// A list that could not load. When the cloud refuses the stored sign-in, it offers a fresh one in
/// place, and when it refuses this Mac as unapproved, the approval request, because the message
/// alone leaves nothing to click. The menu bar panel is too short for the request itself, so there
/// it sends the person to Security & access.
struct LoadErrorState: View {
  let error: any Error
  let model: AppModel
  var isCompact = false
  @Environment(\.openSettings) var openSettings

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
    } else {
      EmptyState(title: "No sessions could be loaded", message: error.localizedDescription, isDanger: true) {
        if let account = model.account, (error as? BackendError)?.kind == .unauthenticated {
          Button("Sign In Again") { account.signInAgain() }.pillButton(.accent, small: true)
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


