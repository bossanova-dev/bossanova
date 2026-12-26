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

  var names: [String: String] { model.facetNames(repositories: repositories, machines: machines, organizations: organizations) }
  var visible: [Session] { model.visible(list.sessions, repositories: repositories) }
  var listed: [Session] { SessionGrouping.listed(list.sessions) }
  var snoozed: [Session] { list.sessions.filter(\.snoozedUntilChange) }

  var grouping: ListGrouping { model.shownGrouping(savedViews) }
  var subSessions: SubSessions { model.shownSubSessions(savedViews) }

  var groups: [ListGroup] {
    // Families are of every session, snoozed and filtered ones too, so a rollup does not change
    // with the filter.
    SessionGrouping.boardGroups(
      visible: SessionGrouping.unfiltered(visible, showIdle: true), unfiltered: SessionGrouping.unfiltered(list.sessions, showIdle: true),
      grouping: grouping, ordering: model.ordering, layout: .list, repositories: repositories, machines: machines,
      families: SessionFamilies(list.sessions), subSessions: subSessions)
  }

  /// A group's lines, given what is folded.
  func lines(_ g: ListGroup) -> [ListLine] {
    SessionGrouping.lines(
      SessionGrouping.drawnItems(g, isFolded: !g.isBare && folded.contains(g.id), subSessions: subSessions), isOpen: model.isFamilyOpen)
  }

  var hiddenCount: Int {
    model.isFiltered ? SessionGrouping.hiddenCount(list.sessions, visible: visible, showIdle: true) : 0
  }

  var body: some View {
    content
      .background(Palette.content.ignoresSafeArea())
      .safeAreaBar(edge: .top, spacing: 0) { bar }
      .onAppear { model.startFollowingSessionsRead() }
      .navigationTitle(model.title(repositories: repositories, machines: machines, organizations: organizations))
      .toolbarTitleDisplayMode(.inline)
      .searchable(text: $model.search, isPresented: $model.isFindShown, prompt: "Find in view")
      .toolbar { toolbar }
      .phoneSheet(isPresented: $model.isFilterMenuShown, detents: [.large]) {
        FilterSheet(model: model, sessions: listed, names: names)
      }
  }

  @ToolbarContentBuilder var toolbar: some ToolbarContent {
    ToolbarItem(placement: .topBarLeading) {
      Button { model.isSidebarPopoverShown = true } label: { Image(web: .menu, size: Scale.iconXl) }
        .accessibilityLabel("Show sidebar")
    }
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
      ViewTabs(model: model, needsCount: SessionGrouping.needsYouCount(list.sessions), saved: savedViews.sortedByName(\.name))
      if model.isFilterBarShown { FilterChips(model: model, sessions: listed, names: names) }
      // Only over rows: with none, the list says why it could not load.
      if !list.sessions.isEmpty {
        ReadNoticeLine(model: model)
        OfflineLine(model: model, offline: offlineMachines.beside(list.sessions))
      }
    }
    .padding(.top, Scale.sp4)
    .padding(.bottom, Scale.sp8)
  }

  @ViewBuilder var content: some View {
    // Grouping a long list takes a few milliseconds, so one pass over the page does it once.
    let groups = self.groups
    if list.sessions.isEmpty, $list.isLoading || (list.isAwaitingAnswer && $list.loadError == nil) {
      ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
    } else if list.sessions.isEmpty, let error = $list.loadError {
      LoadFailure(error: error, model: model)
    } else if list.sessions.isEmpty {
      NoSessionsListed(model: model, offline: offlineMachines.beside(list.sessions))
    } else if groups.isEmpty {
      ScrollView {
        VStack(spacing: Scale.sp20) {
          Text(model.isFiltered ? "No sessions match the selected filters" : "Nothing needs you").font(Face.heading).foregroundStyle(Palette.secondary)
          foot
        }
        .padding(.top, 120)
        .frame(maxWidth: .infinity)
      }
      .refreshable { try? await $list.load() }
    } else {
      rows(groups)
    }
  }

  func rows(_ groups: [ListGroup]) -> some View {
    List {
      ForEach(groups) { g in
        if !g.isBare {
          // A row rather than a section header, which a plain list pads and pins over the first card.
          GroupHeader(
            group: g, glyph: g.phoneGlyph(grouping), mark: model.repoMark(of: g, grouping: grouping, repositories: repositories),
            isFiltered: model.isFiltered, isFolded: folded.contains(g.id)
          ) {
            withAnimation(.snappy) { if folded.remove(g.id) == nil { folded.insert(g.id) } }
          }
          .listLine(top: Scale.sp6, bottom: Scale.sp6)
        }
        ForEach(lines(g)) { line($0) }
      }
      foot.listRowSeparator(.hidden).listRowBackground(Color.clear)
    }
    .listStyle(.plain)
    .environment(\.defaultMinListRowHeight, 0)
    .tokenGround()
    .refreshable { try? await $list.load() }
    .animation(.snappy, value: groups)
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
          .padding(.horizontal, Scale.sp4)
          .frame(maxWidth: .infinity, minHeight: Phone.target, alignment: .leading)
          .listLine()
      }
      let isOpen = model.isFamilyOpen(item.family.key)
      FamilyRollup(item: item, isOpen: isOpen) { withAnimation(.snappy) { model.setFamily(item, open: !isOpen) } }
        .listLine()
    case .note(let text, _):
      Text(text).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary)
        .frame(maxWidth: .infinity, alignment: .leading)
        .listLine(top: Scale.sp4, bottom: Scale.sp8, indent: Scale.sp20 + Scale.sp4)
    }
  }

  func row(_ s: Session, crumb: SessionFamily? = nil, isIndented: Bool = false) -> some View {
    let gap = s.ask == nil ? 0 : Scale.sp4
    return SessionRow(session: s, model: model, crumb: crumb)
      .contentShape(Rectangle())
      .onTapGesture { model.selectedSessionID = s.id }
      .accessibilityAddTraits(.isButton)
      .accessibilityAction { model.selectedSessionID = s.id }
      .contextMenu { SessionMenu(session: s, model: model) }
      .swipeActions(edge: .leading, allowsFullSwipe: true) {
        if model.applies(.snooze, to: s) {
          Button { model.snooze(s) } label: { Label(menu: "Not now", .belloff) }.tint(Token.violet)
        }
      }
      .swipeActions(edge: .trailing, allowsFullSwipe: false) {
        if model.applies(.archive, to: s) {
          Button { model.askArchive(s) } label: { Label(menu: "Archive", .archive) }.tint(Token.redFill)
        }
        if model.applies(.merge, to: s) {
          Button { model.askMerge(s) } label: { Label(menu: "Merge", .merge) }.tint(Token.green)
        }
      }
      .listLine(top: gap, bottom: gap, indent: isIndented ? Scale.sp20 : 0)
  }

  /// What the filters hide, with Clear filters, and what is snoozed, with Show them.
  @ViewBuilder var foot: some View {
    VStack(spacing: Scale.sp4) {
      if hiddenCount > 0 {
        note("\(hiddenCount) \(hiddenCount == 1 ? "session" : "sessions") hidden by filters", action: "Clear filters") { model.clearFilters() }
      }
      if !snoozed.isEmpty {
        note("\(snoozed.count) snoozed\(SnoozeTerm.summary(snoozed, now: Date()))", action: snoozed.count == 1 ? "Show it" : "Show them") {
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
        .buttonStyle(.plain)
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
    .padding(.horizontal, Scale.sp4)
  }
}

/// "in <parent>", on a sub-session drawn away from its parent's row.
struct ParentCrumb: View {
  let family: SessionFamily
  let model: AppModel

  var body: some View {
    HStack(spacing: Scale.sp4) {
      Text("in")
      if let mark = family.parent.flatMap(model.repoMark(of:)) { RepoMarkView(mark: mark) }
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
  let saved: [SavedView]
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews

  var body: some View {
    ScrollViewReader { proxy in
      ScrollView(.horizontal, showsIndicators: false) {
        GlassEffectContainer(spacing: Scale.sp4) {
          HStack(spacing: Scale.sp8) {
            ForEach(BuiltinView.allCases, id: \.self) { v in
              tab(v.label, count: v == .needs ? needsCount : 0, isOn: model.savedViewID == nil && model.quick.isEmpty && model.view == v) {
                model.show(.view(v))
              }
              .id(v.rawValue)
            }
            ForEach(saved) { v in
              tab(v.name, count: 0, isOn: model.savedViewID == v.id && model.quick.isEmpty) { model.open(v) }
                .id(v.id)
                .contextMenu { menu(v) }
            }
          }
          .padding(.horizontal, Phone.gutter)
          .padding(.vertical, Scale.sp2)
        }
      }
      .onChange(of: model.savedViewID) { withAnimation { proxy.scrollTo(model.savedViewID ?? model.view.rawValue, anchor: .center) } }
      .onChange(of: model.view) { withAnimation { proxy.scrollTo(model.view.rawValue, anchor: .center) } }
    }
  }

  func tab(_ title: String, count: Int, isOn: Bool, _ action: @escaping () -> Void) -> some View {
    Button(action: action) {
      HStack(spacing: Scale.sp6) {
        Text(title)
        if count > 0 { Text("\(count)").monospacedDigit().foregroundStyle(isOn ? Token.onAccent.opacity(0.75) : Palette.secondary) }
      }
      .font(Face.smallMedium)
      .foregroundStyle(isOn ? Token.onAccent : Palette.body)
      .padding(.horizontal, Scale.sp14)
      .frame(height: 36)
      .contentShape(Capsule())
    }
    .buttonStyle(.plain)
    .glassEffect(isOn ? .regular.tint(Token.accent).interactive() : .regular.interactive(), in: .capsule)
    .accessibilityAddTraits(isOn ? .isSelected : [])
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
    } label: { Label(menu: "Delete…", .trash) }
  }
}

/// A group's band: a caret that folds it, its glyph, its name and its count, on glass so the rows
/// pass under it while it is held at the top.
struct GroupHeader: View {
  let group: ListGroup
  let glyph: StatusGlyph.Kind?
  /// The repository's mark, on a group by repository.
  let mark: RepoMark?
  let isFiltered: Bool
  let isFolded: Bool
  let toggle: () -> Void

  var body: some View {
    Button(action: toggle) {
      HStack(spacing: Scale.sp8) {
        if let glyph { StatusGlyph(kind: glyph) } else if let mark { RepoMarkView(mark: mark) }
        Text(group.label).fontWeight(.semibold).foregroundStyle(Palette.title).lineLimit(1)
        Text(SessionGrouping.groupCount(group, filtered: isFiltered)).monospacedDigit().foregroundStyle(Palette.secondary).fixedSize()
        Spacer(minLength: 0)
        if let rollup = group.family?.rollup.text, !rollup.isEmpty {
          Text(rollup).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary).lineLimit(1)
        }
        Image(web: .caret, size: Scale.iconLg).foregroundStyle(Palette.secondary).rotationEffect(.degrees(isFolded ? -90 : 0))
      }
      .font(Face.small)
      .padding(.horizontal, Scale.sp14)
      .frame(height: 38)
      .contentShape(Capsule())
    }
    .buttonStyle(.plain)
    .textCase(nil)
    .glassEffect(.regular, in: .capsule)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(.isHeader)
    .accessibilityValue(isFolded ? "Collapsed" : "Expanded")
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
    HStack(spacing: Scale.sp10) {
      confidence
      VStack(alignment: .leading, spacing: Scale.sp2) {
        Text(session.displayTitle).font(Face.bodyMedium).foregroundStyle(Palette.title).lineLimit(1)
        if let crumb { ParentCrumb(family: crumb, model: model) }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      StatusPill(session.status)
      if !age.isEmpty { Text(age).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary).fixedSize() }
    }
    .padding(.horizontal, Scale.sp4)
    .frame(minHeight: Phone.target + Scale.sp4)
    .accessibilityElement(children: .combine)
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
      Text(session.displayTitle).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title).lineLimit(2)
      if !ask.reason.isEmpty { Text(ask.reason).font(Face.small).foregroundStyle(Palette.body).lineLimit(3) }
      if let crumb { ParentCrumb(family: crumb, model: model) }
      HStack(spacing: Scale.sp8) {
        if model.properties.contains(.repository), let mark = model.repoMark(of: session) { RepoMarkView(mark: mark).padding(.trailing, -Scale.sp2) }
        Text(session.reference(showingRepository: model.properties.contains(.repository)))
          .font(Face.mini).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
        Spacer(minLength: Scale.sp8)
        AskButtons(session: session, ask: ask, model: model)
      }
    }
    .multilineTextAlignment(.leading)
    .padding(.leading, Scale.sp16)
    .padding(.trailing, Scale.sp10)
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
        Menu {
          ForEach(ask.secondary, id: \.self) { a in Button(a.label) { run(a) }.disabled(!model.canPerform(a, on: session)) }
        } label: {
          Image(web: .more, size: Scale.iconLg).foregroundStyle(Palette.secondary).frame(width: 36, height: 36).contentShape(Rectangle())
        }
        .accessibilityLabel("More actions")
      }
      Button(ask.primary.label) { run(ask.primary) }
        .buttonStyle(ask.primary == .merge ? .pillPrimary : .pill)
        .disabled(!model.canPerform(ask.primary, on: session))
    }
    .fixedSize()
  }

  func run(_ action: AskAction) {
    if let url = session.page(for: action) { return model.openExternal(url) }
    model.perform(action, on: session)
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
      Button(role: .destructive) { model.askArchive(session) } label: { Label(menu: "Archive session…", .archive) }
        .disabled(session.archivePending)
    }
  }

  /// A view opens the session on it; anything else acts from the list.
  func open(_ a: SessionAction) {
    switch a {
    case .proof: model.open(sessionID: session.id, tab: .proof)
    case .chat: model.open(sessionID: session.id, tab: .chats)
    case .terminal: model.open(sessionID: session.id, tab: .terminal)
    default: model.perform(a, on: session)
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
      Picker("Grouping", selection: grouping) { ForEach(ListGrouping.allCases, id: \.self) { Text($0.label) } }.pickerStyle(.menu)
      Picker("Sub-sessions", selection: subSessions) { ForEach(SubSessions.allCases, id: \.self) { Text($0.label) } }.pickerStyle(.menu)
      Picker("Ordering", selection: $model.ordering) { ForEach(SessionOrdering.allCases, id: \.self) { Text($0.label) } }.pickerStyle(.menu)
      Menu("Properties") {
        ForEach(RowProperty.allCases) { p in
          Toggle(p.label, isOn: Binding(
            get: { model.properties.contains(p) }, set: { model.properties = RowProperty.toggle(model.properties, p, on: $0) }))
        }
      }
      Section {
        Button { model.isNamingView = true } label: { Label(menu: "Save as a new view", .layers) }
      }
    } label: { Image(web: .display, size: Scale.iconXl) }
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
        EmptyNote(title: offline.title, message: offline.detail(isFiltered: model.isFiltered, now: now), icon: .device) {
          if offline.isAnyConnected, model.capabilities.contains(.machineContent) {
            Button("New session") { model.isNewSessionShown = true }.buttonStyle(.pillPrimary)
          }
        }
      }
    case .loading: ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
    case .noSessions: EmptyNote(title: "No sessions", icon: .sessions)
    case .firstRun:
      EmptyNote(title: "No sessions yet", message: "Start one with New session, or run boss in a repository on your computer.", icon: .sessions)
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
  let error: any Error
  let model: AppModel

  var kind: BackendError? { error as? BackendError }

  var body: some View {
    if kind == .deviceNotApproved, let account = model.account, let cloud = model.router.current as? CloudBackend {
      ApprovalForm(account: account, cloud: cloud, model: model)
      .onAppear { model.requestDeviceApproval(cloud: cloud) }
    } else {
      EmptyNote(title: "No sessions could be loaded", message: error.localizedDescription, icon: .info, isDanger: true) {
        if kind?.kind == .unauthenticated, let account = model.account {
          Button("Sign in again") { account.signInAgain() }.buttonStyle(.pillPrimary)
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
    Form {
      Group {
        Text("Your account shows sessions only on approved devices. Approve this iPhone from one of your other devices.")
          .foregroundStyle(Palette.secondary).listRowBackground(Color.clear)
        if let enrol { EnrolCard(enrol: enrol, model: model).listRowBackground(Palette.card) }
      }
    }
    .font(Face.body)
    .tokenForm()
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
