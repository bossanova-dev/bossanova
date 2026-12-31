import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The sessions, as the web lists them on a phone: the view tabs and any filter chips under the
/// title, the groups in their bands, and what the filters and snoozes hide at the foot. Find and
/// New session sit on glass at the bottom, under the thumb.
struct SessionsScreen: View {
  @Bindable var model: AppModel
  @SharedReader(.sessions) var list
  @SharedReader(.machines) var machines
  @SharedReader(.repositories) var repositories
  @SharedReader(.organizations) var organizations
  @SharedReader(.savedViews) var savedViews
  @SharedReader(.offlineMachines) var offlineMachines
  @State private var folded: Set<String> = []
  /// The rows have been on screen long enough to be laid out. Rows built under an open session, as
  /// when the app launches on one, are laid out off the page's end and stay there.
  @State private var isLaidOut = false
  @State private var tabDrag = ViewTabDrag()
  @Dependency(\.date.now) var now

  var names: [String: String] { model.facetNames(repositories: repositories, machines: machines, organizations: organizations) }
  /// Without those a swipe is archiving.
  var sessions: [Session] { model.leaving.isEmpty ? list.sessions : list.sessions.filter { !model.leaving.contains($0.id) } }
  var visible: [Session] { model.visible(sessions, repositories: repositories) }
  var listed: [Session] { SessionGrouping.listed(sessions) }
  var snoozed: [Session] { sessions.filter(\.snoozedUntilChange) }

  var grouping: ListGrouping { model.shownGrouping(savedViews) }
  var subSessions: SubSessions { model.shownSubSessions(savedViews) }

  var groups: [ListGroup] {
    // Families are of every session, snoozed and filtered ones too, so a rollup does not change
    // with the filter.
    SessionGrouping.boardGroups(
      visible: SessionGrouping.unfiltered(visible, showIdle: true), unfiltered: SessionGrouping.unfiltered(sessions, showIdle: true),
      grouping: grouping, ordering: model.ordering, layout: .list, repositories: repositories, machines: machines,
      families: SessionFamilies(sessions), subSessions: subSessions)
  }

  /// A group's lines, given what is folded.
  func lines(_ g: ListGroup) -> [ListLine] {
    SessionGrouping.lines(
      SessionGrouping.drawnItems(g, isFolded: !g.isBare && folded.contains(g.id), subSessions: subSessions), isOpen: model.isFamilyOpen)
  }

  var hiddenCount: Int {
    model.isFiltered ? SessionGrouping.hiddenCount(sessions, visible: visible, showIdle: true) : 0
  }

  /// Also over an empty list: a computer that is left out publishes nothing, so it may be why. Not
  /// while this iPhone has no place, as the page then says that.
  var isLeftOutLineShown: Bool {
    (!list.sessions.isEmpty || !list.isAwaitingAnswer) && $list.loadError as? BackendError != .deviceNeedsPlace
  }

  var body: some View {
    content
      .background(Palette.content.ignoresSafeArea())
      .safeAreaBar(edge: .top, spacing: 0) { bar }
      .onDrop(of: [TabDragItem.type], delegate: TabDrop(model: model, drag: tabDrag, ids: model.viewTabs(savedViews).compactMap(\.viewTarget)))
      .onAppear { model.startFollowingSessionsRead() }
      .task(id: model.selectedSessionID == nil && !list.sessions.isEmpty) {
        guard model.selectedSessionID == nil, !list.sessions.isEmpty else { return }
        do { try await Task.sleep(for: .milliseconds(600)) } catch { return }
        isLaidOut = true
      }
      .navigationTitle(model.title(repositories: repositories, machines: machines, organizations: organizations))
      .toolbarTitleDisplayMode(.inline)
      .searchable(text: $model.search, isPresented: $model.isFindShown, prompt: "Search")
      .toolbar { toolbar }
      .phoneSheet(isPresented: $model.isFilterMenuShown, detents: [.large]) {
        FilterSheet(model: model, sessions: listed, names: names)
      }
  }

  @ToolbarContentBuilder var toolbar: some ToolbarContent {
    SidebarButton(model: model)
    ToolbarItemGroup(placement: .topBarTrailing) {
      Button { model.isFilterMenuShown = true } label: { Image(web: .filter, size: Scale.iconXl) }
        .accessibilityLabel(model.filter.isEmpty ? "Filter" : "Filter, on")
        .tint(model.filter.isEmpty ? Palette.body : Token.accent)
      DisplayMenu(model: model)
    }
    DefaultToolbarItem(kind: .search, placement: .bottomBar)
    ToolbarSpacer(.flexible, placement: .bottomBar)
    if model.capabilities.contains(.machineContent) {
      ToolbarItem(placement: .bottomBar) {
        Button { model.isNewSessionShown = true } label: { Image(web: .plus, size: Scale.iconXl).foregroundStyle(Token.onAccent) }
          .buttonStyle(.glassProminent)
          .accessibilityLabel("New session")
      }
    }
  }

  /// The view tabs, then one chip per filter in use.
  var bar: some View {
    VStack(spacing: Scale.sp8) {
      ViewTabs(model: model, needsCount: SessionGrouping.needsYouCount(sessions), drag: tabDrag)
      if model.isFilterBarShown { FilterChips(model: model, sessions: listed, names: names) }
      // Only over rows: with none, the list says why it could not load.
      if !list.sessions.isEmpty {
        ReadNoticeLine(model: model)
        OfflineLine(model: model, offline: offlineMachines.beside(list.sessions))
      }
      if isLeftOutLineShown { ComputersLeftOutLine(model: model) }
    }
    // The tabs take touches four points above and below what they draw.
    .padding(.top, Scale.sp2)
    .padding(.bottom, Scale.sp6)
  }

  @ViewBuilder var content: some View {
    // Grouping a long list takes a few milliseconds, so one pass over the page does it once.
    let groups = self.groups
    // Over rows too: what is listed can no longer be opened.
    if $list.loadError as? BackendError == .deviceNeedsPlace {
      NeedsPlaceForm(model: model)
    } else if !isLaidOut, model.selectedSessionID != nil {
      ListCover()
    } else if list.sessions.isEmpty, $list.isLoading || (list.isAwaitingAnswer && $list.loadError == nil) {
      ListCover()
    } else if list.sessions.isEmpty, let error = $list.loadError {
      LoadFailure(error: error, model: model)
    } else if list.sessions.isEmpty {
      VStack(spacing: 0) {
        SessionOffers(model: model)
        NoSessionsListed(model: model, offline: offlineMachines.beside(list.sessions))
      }
    } else if groups.isEmpty {
      ScrollView {
        VStack(spacing: 0) {
          nothing
          foot
        }
        .padding(.top, Scale.sp48)
        .frame(maxWidth: .infinity)
      }
      .refreshable { try? await $list.load() }
    } else {
      rows(groups)
    }
  }

  /// Why the list is empty, in the words of whatever emptied it.
  @ViewBuilder var nothing: some View {
    let words = model.search.trimmingCharacters(in: .whitespaces)
    if !words.isEmpty {
      EmptyNote(title: "No sessions match “\(words)”", message: "Find looks at titles, branches, pull requests and tickets.", icon: .search) {
        Button("Clear search") { model.search = "" }.buttonStyle(.pill)
      }
    } else if model.isFilterEdited || !model.quick.isEmpty {
      EmptyNote(title: "No sessions match the selected filters", icon: .filter)
    } else if model.view == .working {
      EmptyNote(title: "Nothing is running", message: "Sessions show here while an agent works on them.", icon: .sparkle)
    } else {
      EmptyNote(title: "Nothing needs you", message: "You’re all caught up. Questions, reviews and merges show up here.", icon: .check)
    }
  }

  func rows(_ groups: [ListGroup]) -> some View {
    // Catch up starts from the first heading over a session that needs the person: Needs you,
    // where the list groups by status.
    let asking = groups.first { !$0.isBare && $0.sessions.contains { $0.ask != nil } }?.id
    return List {
      SessionOffers(model: model)
      ForEach(groups) { g in
        if !g.isBare {
          // A row rather than a section header, which a plain list pads and pins over the first card.
          GroupHeader(
            group: g, glyph: g.phoneGlyph(grouping),
            isFiltered: model.isFiltered, isFolded: folded.contains(g.id),
            catchUp: g.id == asking ? { model.beginCatchUp(CatchUp(groups).ids) } : nil
          ) {
            moving { if folded.remove(g.id) == nil { folded.insert(g.id) } }
          }
          .listLine(top: Scale.sp6, bottom: Scale.sp6)
          let ready = MergePlace.readyCount(in: g.sessions)
          if g.id == asking, model.canChangeStacks, ready > 0, !folded.contains(g.id) {
            MergeOrderLine(count: ready) { model.isMergeOrderShown = true }.listLine(bottom: Scale.sp6)
          }
        }
        ForEach(lines(g)) { line($0) }
      }
      foot.listRowSeparator(.hidden).listRowBackground(Color.clear)
    }
    .listStyle(.plain)
    .environment(\.defaultMinListRowHeight, 0)
    .tokenGround()
    .refreshable { try? await $list.load() }
    .moves(value: groups)
  }

  @ViewBuilder func line(_ line: ListLine) -> some View {
    switch line {
    case .row(let r, let isIndented): row(r.session, crumb: r.crumb, isIndented: isIndented)
    case .parent(let item):
      // The parent's own row and its rollup are a list row each, so a swipe takes the session alone.
      if let s = item.header {
        row(s)
      } else {
        Text(item.family.name).font(Face.bodyMedium).foregroundStyle(Palette.title).lineLimit(2)
          .padding(.horizontal, Scale.sp16)
          .frame(maxWidth: .infinity, minHeight: Phone.target, alignment: .leading)
          .listLine()
      }
      let isOpen = model.isFamilyOpen(item.family.key)
      FamilyRollup(item: item, isOpen: isOpen) { moving { model.setFamily(item, open: !isOpen) } }
        .listLine()
    case .note(let text, _):
      Text(text).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary)
        .frame(maxWidth: .infinity, alignment: .leading)
        .listLine(top: Scale.sp4, bottom: Scale.sp8, indent: Scale.sp20 + Scale.sp16)
    }
  }

  /// A session, and under it in a row of its own what there is to say about its code or its move.
  @ViewBuilder func row(_ s: Session, crumb: SessionFamily? = nil, isIndented: Bool = false) -> some View {
    sessionRow(s, crumb: crumb, isIndented: isIndented)
    if s.hasNotice(now: now) {
      SessionNotices(session: s, model: model).listLine(top: Scale.sp2, bottom: Scale.sp6, indent: isIndented ? Scale.sp20 : 0)
    }
  }

  func sessionRow(_ s: Session, crumb: SessionFamily?, isIndented: Bool) -> some View {
    let gap = s.ask == nil ? 0 : Scale.sp4
    return SessionRow(session: s, model: model, crumb: crumb)
      .modifier(PressableRow { model.openRow(s) })
      .accessibilityAddTraits(.isButton)
      .accessibilityAction { model.openRow(s) }
      .contentShape(.contextMenuPreview, .rect(cornerRadius: Phone.card, style: .continuous))
      .contextMenu { SessionMenu(session: s, model: model).plainMenu() }
      .swipeActions(edge: .leading, allowsFullSwipe: true) {
        if model.applies(.snooze, to: s) {
          Button { model.snooze(s) } label: { Label(menu: "Not now", .belloff) }.tint(Token.violet)
        }
      }
      .swipeActions(edge: .trailing, allowsFullSwipe: true) {
        if model.applies(.archive, to: s), !s.archivePending {
          Button(role: .destructive) { model.archiveWithUndo(s) } label: { Label(menu: "Archive", .archive) }.tint(Token.redFill)
        }
        if model.applies(.merge, to: s) {
          Button { model.askMerge(s) } label: { Label(menu: "Merge", .merge) }.tint(Token.green)
        }
      }
      .listLine(top: gap, bottom: gap, indent: isIndented ? Scale.sp20 : 0)
  }

  /// What the search or the filters hide, with the way to clear them, and what is snoozed, with
  /// Show them. A search with no match has already said so, over its own Clear search.
  @ViewBuilder var foot: some View {
    VStack(spacing: Scale.sp4) {
      if hiddenCount > 0, model.filter.isEmpty, !model.isFilterEdited {
        if !visible.isEmpty {
          note("\(hiddenCount) more \(hiddenCount == 1 ? "doesn’t" : "don’t") match", action: "Clear search") { model.search = "" }
        }
      } else if hiddenCount > 0 {
        note("\(hiddenCount) \(hiddenCount == 1 ? "session" : "sessions") hidden by filters", action: "Clear filters") { model.clearFilters() }
      }
      if !snoozed.isEmpty {
        note("\(snoozed.count) snoozed\(SnoozeTerm.summary(snoozed, now: now))", action: snoozed.count == 1 ? "Show it" : "Show them") {
          Task { await model.unsnooze(snoozed) }
        }
        .disabled(!model.capabilities.contains([.sessionActions, .snooze]))
      }
    }
    .frame(maxWidth: .infinity)
    .padding(.vertical, Scale.sp12)
  }

  func note(_ text: String, action: String, _ run: @escaping () -> Void) -> some View {
    HStack(spacing: Scale.sp8) {
      Text(text).foregroundStyle(Palette.secondary)
      Button(action, action: run).fontWeight(.semibold).foregroundStyle(Token.link).buttonStyle(.plain).frame(minHeight: Phone.target)
    }
    .font(Face.small)
  }
}

extension View {
  /// A line of the sessions list: from gutter to gutter, `indent` in from the left, on the page's
  /// own ground.
  func listLine(top: CGFloat = 0, bottom: CGFloat = 0, indent: CGFloat = 0) -> some View {
    listRowInsets(EdgeInsets(top: top, leading: Phone.gutter + indent, bottom: bottom, trailing: Phone.gutter))
      .listRowSeparator(.hidden)
      .listRowBackground(Color.clear)
  }
}

/// The line under a parent: how its sub-sessions stand, and a tap to fold or unfold them.
struct FamilyRollup: View {
  let item: FamilyItem
  let isOpen: Bool
  let toggle: () -> Void

  var body: some View {
    if item.canFold {
      Button(action: toggle) { words.frame(minHeight: Phone.target).contentShape(Rectangle()) }
        .buttonStyle(.row)
        .accessibilityLabel("Sub-sessions of \(item.family.name)")
        .accessibilityValue("\(item.rollupLine(ticketShown: false)), \(isOpen ? "expanded" : "collapsed")")
    } else {
      words.padding(.bottom, Scale.sp8)
    }
  }

  var words: some View {
    HStack(spacing: Scale.sp6) {
      if item.canFold {
        Image(web: .caret, size: Scale.iconLg).rotationEffect(.degrees(isOpen ? 0 : -90))
      }
      Text(item.rollupLine(ticketShown: false)).monospacedDigit().multilineTextAlignment(.leading)
      Spacer(minLength: 0)
    }
    .font(Face.mini)
    .foregroundStyle(Palette.secondary)
    .padding(.horizontal, Scale.sp16)
  }
}

/// The list's shape while the first read is on its way.
struct ListCover: View {
  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      ForEach(0..<4, id: \.self) { i in
        VStack(alignment: .leading, spacing: Scale.sp12) {
          SkeletonBar(width: 90, height: 10)
          SkeletonBar(width: [230, 180, 250, 200][i], height: 14)
          SkeletonBar(width: [150, 210, 120, 170][i], height: 10)
        }
        .padding(Scale.sp16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .card()
      }
      Spacer()
    }
    .padding(.horizontal, Phone.gutter)
    .padding(.top, Scale.sp8)
    .pulsing("Loading your sessions")
  }
}

/// "in <parent>", on a sub-session drawn away from its parent's row.
struct ParentCrumb: View {
  let family: SessionFamily

  var body: some View {
    HStack(spacing: Scale.sp4) {
      Text("in")
      Text(family.name).lineLimit(1)
    }
    .font(Face.mini)
    .foregroundStyle(Palette.secondary)
    .accessibilityElement(children: .ignore)
    .accessibilityLabel("in \(family.name)")
  }
}

extension ListGroup {
  /// The glyph a group's band draws: its status, or what it needs.
  func phoneGlyph(_ grouping: ListGrouping) -> StatusGlyph.Kind? {
    SessionGroup(rawValue: id)?.glyph ?? SessionNeed(rawValue: id)?.glyph
  }
}

/// The built-in and saved views as glass tabs that scroll sideways.
struct ViewTabs: View {
  let model: AppModel
  let needsCount: Int
  let drag: ViewTabDrag
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews

  var body: some View {
    ScrollView(.horizontal, showsIndicators: false) {
      GlassEffectContainer(spacing: Scale.sp4) {
        HStack(spacing: Scale.sp8) {
          ForEach(model.viewTabs(savedViews), id: \.self) { item in
            let target = item.viewTarget ?? ""
            tab(item)
              .slides(target, in: drag)
              // Under the finger the system draws the tab itself; its place in the row stays open.
              .opacity(drag.dragged == target ? 0.25 : 1)
              .accessibilityAction(named: "Move left") { model.moveViewTab(target, by: -1, saved: savedViews) }
              .accessibilityAction(named: "Move right") { model.moveViewTab(target, by: 1, saved: savedViews) }
          }
        }
        .padding(.horizontal, Phone.gutter)
        .coordinateSpace(.named(ViewTabDrag.content))
      }
    }
    .scrollsUnder(drag, current: model.currentViewTab)
    .keepsShadows()
    .sensoryFeedback(.selection, trigger: drag.passed) { _, now in drag.dragged != nil }
  }

  @ViewBuilder func tab(_ item: SidebarItem) -> some View {
    if case .view(let v) = item {
      tab(v.label, count: v == .needs ? needsCount : 0, isOn: model.savedViewID == nil && model.quick.isEmpty && model.view == v) { model.show(item) }
        .onDrag { lift(v.target) }
    } else if case .saved(let id) = item, let v = savedViews.first(where: { $0.id == id }) {
      tab(v.name, count: 0, isOn: model.savedViewID == id && model.quick.isEmpty) { model.open(v) }
        .onDrag { lift(v.target) }
        .contextMenu { menu(v).plainMenu() }
    }
  }

  func tab(_ title: String, count: Int, isOn: Bool, _ action: @escaping () -> Void) -> some View {
    Button(action: action) {
      HStack(spacing: Scale.sp6) {
        Text(title)
        if count > 0 { Text("\(count)").monospacedDigit().contentTransition(.numericText()).foregroundStyle(isOn ? Token.onAccent.opacity(0.75) : Palette.secondary) }
      }
      .font(Face.smallMedium)
      .foregroundStyle(isOn ? Token.onAccent : Palette.body)
      .padding(.horizontal, Scale.sp14)
      .frame(height: 36)
      .glassEffect(isOn ? .regular.tint(Token.accent).interactive() : .regular.interactive(), in: .capsule)
      .frame(height: Phone.target)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }

  /// Hands the tab to the system to drag. One let go where nothing takes a drop still lands.
  func lift(_ id: String) -> NSItemProvider {
    let lift = UUID()
    drag.held = (id, lift)
    return TabDragItem(id) { [model, drag] in if drag.held?.lift == lift { model.drop(drag) } }
  }

  @ViewBuilder func menu(_ v: SavedView) -> some View {
    let starred = favorites.contains(v.target)
    Button {
      model.run { [target = v.target] in
        if starred { try await $0.removeFavorite(target) } else { try await $0.setFavorite(target) }
      }
      Task { try? await $favorites.load() }
    } label: { Label(menu: starred ? "Unfavorite" : "Favorite", .star) }
    Button(role: .destructive) {
      let id = v.id
      model.confirm = AppModel.Confirmation(
        title: "Delete the view “\(v.name)”?", message: "Its filter is removed; no sessions change.", actionTitle: "Delete", isDestructive: true
      ) {
        if model.savedViewID == id { model.show(.view(.all)) }
        try? await model.router.current.deleteSavedView(id: id)
        try? await $savedViews.load()
      }
    } label: { Label(menu: "Delete…", .trash) }.tint(Token.red)
  }
}

/// A group's band: its glyph, its name and its count, and a caret that folds it. It scrolls with its
/// rows, so it is a flat band of the page and not glass, which is kept for what floats.
struct GroupHeader: View {
  let group: ListGroup
  let glyph: StatusGlyph.Kind?
  let isFiltered: Bool
  let isFolded: Bool
  /// Starts Catch up, on the one heading that offers it.
  var catchUp: (() -> Void)?
  let toggle: () -> Void

  var body: some View {
    HStack(spacing: Scale.sp8) {
      name
      if let catchUp {
        Button(action: catchUp) {
          Text("Catch up")
            .font(Face.miniMedium.weight(.semibold))
            .foregroundStyle(Token.onAccent)
            .padding(.horizontal, Scale.sp12)
            .frame(height: Scale.sp28)
            .background(Capsule().fill(Token.accent))
            .reach(8, 4)
        }
          .buttonStyle(.plain)
          .fixedSize()
          .accessibilityHint("Goes through everything that needs you, one at a time")
      }
      Button(action: toggle) {
        Image(web: .caret, size: Scale.iconLg).foregroundStyle(Palette.secondary).rotationEffect(.degrees(isFolded ? -90 : 0))
          .padding(.trailing, Scale.sp16)
          .frame(minHeight: 38)
          .reach(3)
      }
      .buttonStyle(.plain)
      .accessibilityHidden(true)
    }
    .background(Capsule().fill(Palette.chipFill))
    .sensoryFeedback(.selection, trigger: isFolded)
  }

  var name: some View {
    Button(action: toggle) {
      HStack(spacing: Scale.sp8) {
        if let glyph { StatusGlyph(kind: glyph) }
        Text(group.label).fontWeight(.semibold).foregroundStyle(Palette.title).lineLimit(1)
        Text(SessionGrouping.groupCount(group, filtered: isFiltered)).monospacedDigit().foregroundStyle(Palette.secondary).contentTransition(.numericText()).fixedSize()
        Spacer(minLength: 0)
        if let rollup = group.family?.rollup.text, !rollup.isEmpty {
          Text(rollup).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary).lineLimit(1)
        }
      }
      .font(Face.small)
      .padding(.leading, Scale.sp16)
      .frame(minHeight: 38)
      .reach(3)
    }
    .buttonStyle(.plain)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(.isHeader)
    .accessibilityValue(isFolded ? "Collapsed" : "Expanded")
  }
}

/// Over what needs the person, once a repository has more than one pull request to merge: how many
/// are ready, and the way to their order.
struct MergeOrderLine: View {
  let count: Int
  let open: () -> Void

  var body: some View {
    Button(action: open) {
      HStack(spacing: Scale.sp8) {
        StatusGlyph(kind: .merge)
        Text("\(count) ready to merge").foregroundStyle(Palette.body)
        Spacer(minLength: Scale.sp8)
        Text("Merge order").fontWeight(.medium).foregroundStyle(Palette.title)
        Image(web: .caretR, size: Scale.iconMd).foregroundStyle(Palette.secondary)
      }
      .font(Face.small)
      .padding(.horizontal, Scale.sp16)
      .frame(minHeight: Phone.target)
      .contentShape(Rectangle())
    }
    .buttonStyle(.row)
    .overlay(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).strokeBorder(Token.border2))
  }
}

/// The chat that wrote a pull request.
struct BuilderChip: View {
  let name: String

  var body: some View {
    HStack(spacing: Scale.sp4) {
      Image(web: .chat, size: Scale.iconMd)
      Text(name).lineLimit(1)
    }
    .font(Face.mini)
    .foregroundStyle(Palette.secondary)
    .padding(.horizontal, Scale.sp8)
    .padding(.vertical, Scale.sp2)
    .overlay(Capsule().strokeBorder(Token.border2))
    .accessibilityLabel("Built in \(name)")
  }
}

/// A session in the list. One that asks nothing is a single line: its confidence where shown, its
/// title, its status and its age. One that needs the person is a card saying its kind, its title,
/// why, where, and its one action (SessionRow.css under 640px).
struct SessionRow: View {
  let session: Session
  let model: AppModel
  /// The parent to name on a sub-session drawn away from its parent's row.
  var crumb: SessionFamily?
  @Dependency(\.date.now) var now

  var age: String { model.properties.contains(.updated) ? RelativeTime.rowAge(session.updatedAt, now: now) : "" }

  var body: some View {
    if let ask = session.ask { asking(ask) } else { quiet }
  }

  var quiet: some View {
    LineItem(title: session.displayTitle, pill: StatusPill(session.status), age: age) {
      confidence
    } detail: {
      if session.isBeingBuilt, let builder = session.prBuilder {
        Text("Being built in \(builder.chatName)").font(Face.mini).foregroundStyle(Palette.secondary).lineLimit(1)
      } else if session.hasActiveChat, !session.isFixingSoon {
        LastStepLine(sessionID: session.id, model: model)
      } else if !session.needLine.isEmpty {
        Text(session.needLine).font(Face.mini).foregroundStyle(Palette.secondary).lineLimit(2)
      }
      if let crumb { ParentCrumb(family: crumb) }
      waiting
    }
  }

  @ViewBuilder var waiting: some View {
    let count = model.held.count { $0.sessionID == session.id }
    if count > 0 {
      HStack(spacing: Scale.sp4) {
        Image(web: .clock, size: Scale.iconMd)
        Text(HeldMessage.waitingLine(count))
      }
      .font(Face.mini)
      .foregroundStyle(Token.link)
    }
  }

  @ViewBuilder var confidence: some View {
    if model.properties.contains(.confidence) {
      let mark = session.confidence.mark ?? (.none, "No confidence yet")
      ConfidenceIcon(glyph: mark.glyph).accessibilityLabel(mark.label)
    }
  }

  func asking(_ ask: RowAsk) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp6) {
      HStack(spacing: Scale.sp6) {
        StatusGlyph(kind: StatusGlyph.Kind(ask.kind))
        Text(ask.kind.label).font(Face.miniMedium).foregroundStyle(Palette.body)
        if session.hasActiveChat { Spinner().accessibilityLabel("Working") }
        Spacer(minLength: 0)
        confidence
        if !age.isEmpty { Text(age).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary) }
      }
      HStack(alignment: .top, spacing: Scale.sp12) {
        VStack(alignment: .leading, spacing: Scale.sp6) {
          Text(session.displayTitle).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title).lineLimit(2)
          let need = session.needLine(now: now, short: true)
          if !need.isEmpty { Text(need).font(Face.small).foregroundStyle(Palette.body).lineLimit(3) }
          if let builder = session.prBuilder, !builder.name.isEmpty { BuilderChip(name: builder.chatName) }
          if let crumb { ParentCrumb(family: crumb) }
          waiting
        }
        if ask.showsProof {
          Spacer(minLength: 0)
          ProofThumbnail(session: session, model: model)
        }
      }
      Across(gap: Scale.sp24) {
        HStack(spacing: Scale.sp6) {
          Text(session.reference(showingRepository: model.properties.contains(.repository)))
            .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
          if ask.showsProof, session.prAddedLines + session.prDeletedLines > 0 {
            ChangeSize(added: session.prAddedLines, deleted: session.prDeletedLines).fixedSize()
          }
        }
        .font(Face.mini)
      } trailing: {
        AskButtons(session: session, ask: ask, model: model).padding(.trailing, -Scale.sp6)
      }
    }
    .multilineTextAlignment(.leading)
    .padding(.horizontal, Scale.sp16)
    .padding(.top, Scale.sp12)
    .padding(.bottom, Scale.sp10)
    .card()
    .accessibilityElement(children: .contain)
  }
}

/// A card's one action, and the rest behind ⋯.
struct AskButtons: View {
  let session: Session
  let ask: RowAsk
  let model: AppModel

  var body: some View {
    HStack(spacing: Scale.sp2) {
      if !ask.secondary.isEmpty {
        MoreMenu("More actions") {
          ForEach(ask.secondary, id: \.self) { a in Button(a.label) { run(a) }.disabled(!model.canPerform(a, on: session)) }
        }
        .padding(.vertical, -Scale.sp4)
      }
      Button(ask.primary.label) { run(ask.primary) }
        .buttonStyle(ask.primary == .merge ? .pillPrimary : .pill)
        .disabled(!model.canPerform(ask.primary, on: session))
    }
    .fixedSize()
  }

  func run(_ action: AskAction) {
    if let url = session.page(for: action) { return model.openExternal(url) }
    switch action {
    // A task's words and answers are on its Catch up card, with all else the session needs.
    case .answer, .reply where !session.humanTasks.isEmpty: model.beginAnswer(session)
    // Over the list, where this phone can read the chat that asked.
    case .answer, .reply where model.capabilities.contains(.machineContent) && !session.attention.targetChatID.isEmpty:
      model.answeringSession = session
    default: model.perform(action, on: session)
    }
  }
}

/// Every action that applies to a session, held down on its row.
struct SessionMenu: View {
  let session: Session
  let model: AppModel

  var body: some View {
    let actions = SessionAction.allCases.filter { model.applies($0, to: session) && $0 != .details }
    Section {
      ForEach(actions.filter { $0.kind != .act }) { a in
        Button { open(a) } label: { Label(menu: a.label(for: session), a.webIcon(for: session)) }
      }
    }
    Section {
      ForEach(actions.filter { $0.kind == .act && $0 != .archive }) { a in
        Button { open(a) } label: { Label(menu: a.label(for: session), a.webIcon(for: session)) }
        if a == .snooze { SnoozeMenu(session: session, model: model) }
      }
      if model.capabilities.contains(.machineContent), session.prNumber != nil {
        Button { model.verifyAgain(session) } label: { Label(menu: "Verify again", .check) }
      }
    }
    if actions.contains(.archive) {
      Button(role: .destructive) { model.askArchive(session) } label: { Label(menu: "Archive session…", .archive) }.tint(Token.red)
        .disabled(session.archivePending)
    }
  }

  /// A view opens the session on it; anything else acts from the list.
  func open(_ a: SessionAction) {
    switch a {
    case .proof: model.open(sessionID: session.id, tab: .proof)
    case .chat: model.open(sessionID: session.id, tab: .chats)
    case .terminal: model.open(sessionID: session.id, tab: .terminal)
    default: model.performHere(a, on: session)
    }
  }
}

/// "Not now", with a day to come back.
struct SnoozeMenu: View {
  let session: Session
  let model: AppModel

  var body: some View {
    Menu {
      ForEach(SnoozePreset.allCases) { p in Button(p.label) { model.snooze(session, for: p) } }
    } label: { Label(menu: "Not now, until…", .clock) }
  }
}

/// Grouping, sub-sessions, ordering, and what each row shows. A phone always lists, as the web's does.
struct DisplayMenu: View {
  @Bindable var model: AppModel
  @SharedReader(.savedViews) var savedViews

  var grouping: Binding<ListGrouping> {
    Binding(get: { model.shownGrouping(savedViews) }, set: { model.choose(ViewDisplayOptions(grouping: $0), saved: savedViews) })
  }

  var subSessions: Binding<SubSessions> {
    Binding(get: { model.shownSubSessions(savedViews) }, set: { model.choose(ViewDisplayOptions(subSessions: $0), saved: savedViews) })
  }

  var body: some View {
    Menu {
      Picker(selection: grouping) { ForEach(ListGrouping.allCases, id: \.self) { Text($0.label) } } label: { Label(menu: "Grouping", .layers) }
        .pickerStyle(.menu)
      Picker(selection: subSessions) { ForEach(SubSessions.allCases, id: \.self) { Text($0.label) } } label: { Label(menu: "Sub-sessions", .branch) }
        .pickerStyle(.menu)
      Picker(selection: $model.ordering) { ForEach(SessionOrdering.allCases, id: \.self) { Text($0.label) } } label: { Label(menu: "Ordering", .filter) }
        .pickerStyle(.menu)
      Menu {
        ForEach(RowProperty.allCases) { p in
          Toggle(p.label, isOn: Binding(
            get: { model.properties.contains(p) }, set: { model.properties = RowProperty.toggle(model.properties, p, on: $0) }))
        }
      } label: { Label(menu: "Properties", .eye) }
      Section {
        Button { model.isNamingView = true } label: { Label(menu: "Save as a new view", .plus) }
      }
    } label: { Image(web: .display, size: Scale.iconXl) }
      .plainMenu()
      .accessibilityLabel("Display options")
  }
}

/// In place of a list with no session: the offline machines its sessions are on, or first run when
/// the account's machines are known not to be offline.
private struct NoSessionsListed: View {
  let model: AppModel
  let offline: OfflineMachines
  @Dependency(\.date.now) var now

  var body: some View {
    switch offline.empty {
    case .offline:
      // Reworded as the time passes.
      TimelineView(.periodic(from: .now, by: 30)) { _ in
        EmptyNote(title: offline.title, message: offline.detail(isFiltered: model.isFiltered, now: now), icon: .computer) {
          if offline.isAnyConnected, model.capabilities.contains(.machineContent) {
            Button("New session") { model.isNewSessionShown = true }.buttonStyle(.pillPrimary)
          }
        }
      }
    case .loading: ListCover()
    case .noSessions: EmptyNote(title: "No sessions", icon: .sessions)
    case .firstRun:
      EmptyNote(title: "No sessions yet", message: "Start one with New session.", icon: .sessions)
    }
  }
}

/// One quiet line above listed sessions, for machines that went offline within the past day.
private struct OfflineLine: View {
  let model: AppModel
  let offline: OfflineMachines
  @Dependency(\.date.now) var now

  /// The clock is read only when there is a machine to word.
  var line: String? {
    offline.machines.isEmpty
      ? nil
      : offline.line(isFiltered: model.isFiltered, isNoticeShown: model.sessionsNotice.stage != .hidden, now: now)
  }

  var body: some View {
    if line != nil {
      // Reworded as the time passes.
      TimelineView(.periodic(from: .now, by: 30)) { _ in
        Text(line ?? "")
          .font(Face.small)
          .foregroundStyle(Palette.secondary)
          .frame(maxWidth: .infinity, alignment: .leading)
          .padding(.horizontal, Phone.gutter)
      }
    }
  }
}

/// A list that could not load: a fresh sign-in when the cloud refuses the stored one, and this
/// phone's approval when the account shows sessions only to approved devices.
struct LoadFailure: View {
  var title = "No sessions could be loaded"
  let error: any Error
  let model: AppModel

  var kind: BackendError? { error as? BackendError }

  var body: some View {
    if kind == .deviceNotApproved, let account = model.account, let cloud = model.router.current as? CloudBackend {
      ApprovalForm(account: account, cloud: cloud, model: model)
      .onAppear { model.requestDeviceApproval(cloud: cloud) }
    } else {
      EmptyNote(title: title, message: error.localizedDescription, icon: .info, isDanger: true) {
        if kind?.kind == .unauthenticated, let account = model.account {
          Button("Sign in again") { account.signInAgain() }.buttonStyle(.pillPrimary)
        } else {
          Button("Try again") { model.router.readAgain() }.buttonStyle(.pillPrimary)
        }
      }
    }
  }
}

/// Asking for this iPhone's approval, in place of a list it may not read yet.
private struct ApprovalForm: View {
  let account: AccountModel
  let cloud: CloudBackend
  let model: AppModel
  @State private var enrol: DeviceEnrolModel?

  var body: some View {
    TokenForm {
      Section {} footer: {
        FootNote("Your account shows sessions only on approved devices. Approve this iPhone from one of your other devices.")
      }
      if let enrol { EnrolCard(enrol: enrol, model: model) }
    }
    .task(id: account.enrolment) {
      let current = model.deviceEnrolModel(account: account, cloud: cloud)
      enrol = current
      current.syncEnrolment(account.enrolment)
      await current.loadFingerprint()
    }
  }
}

/// The web's ConnectionNotice on the sessions page: while reads fail behind the rows on screen,
/// that the app is reconnecting, then Try again.
private struct ReadNoticeLine: View {
  let model: AppModel

  var body: some View {
    let notice = model.sessionsNotice
    if notice.stage != .hidden {
      let state = model.sessionsConnection
      HStack(spacing: Scale.sp8) {
        Circle().fill(state.tone == .bad ? Color.bossDanger : .bossWarning).frame(width: Scale.sp8, height: Scale.sp8)
          .accessibilityHidden(true)
        Text(notice.text(state)).font(Face.small).foregroundStyle(Palette.title)
          .frame(maxWidth: .infinity, alignment: .leading)
        if notice.stage == .retry {
          Button("Try again") { model.router.readAgain() }
            .font(Face.smallMedium)
            .foregroundStyle(Token.link)
            .frame(minHeight: Phone.target)
        }
      }
      // The button's height from the start, so the rows below do not move when it appears.
      .frame(minHeight: Phone.target)
      .padding(.horizontal, Phone.gutter)
    }
  }
}
