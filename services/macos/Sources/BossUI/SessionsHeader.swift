import BossClient
import BossCore
import Sharing
import SwiftUI

/// The web's sessions header (services/web/src/app/frame/FrameHeader.tsx and
/// SessionsViewChrome.tsx) in Things' tokens: the breadcrumb, with the favorite star and New
/// session, or Find while it is open; the views as tabs, with Save as a new view, Filter and
/// Display options; and the active filters, when there are any.
struct SessionsHeader: View {
  @Bindable var model: AppModel
  /// The sessions the views count and the filters offer values from.
  let sessions: [Session]
  let names: [String: String]
  /// What the breadcrumb names after Sessions; nil on plain All sessions.
  let crumb: String?
  @SharedReader(.savedViews) var savedViews
  @SharedReader(.favorites) var favorites
  @SharedReader(.sessions) var list
  @FocusState var isFindFocused: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      crumbs
      tabs
      // Naming a view opens its row under the tabs and the filter bar with it, as the web's
      // NewViewRow does.
      if model.isNamingView { NewViewRow(model: model) }
      if !model.filter.isEmpty || model.isNamingView {
        FilterBar(model: model, sessions: sessions, names: names, savedViews: savedViews)
      }
    }
    .background { findShortcut }
  }

  var crumbs: some View {
    FrameHeader {
      SidebarToggle(model: model)
      CrumbRoot(title: "Sessions") { model.show(.view(.all)) }
      if let crumb {
        CrumbSeparator()
        Text(crumb).lineLimit(1)
      }
      if let target = model.currentTarget { star(target) }
      Spacer(minLength: Scale.sp12)
      if model.isFindShown || !model.search.isEmpty {
        findBox
      } else {
        HeaderButton(title: "New session", icon: .plus) { model.isNewSessionShown = true }
          .help("New session (⌘N)")
      }
    }
  }

  func star(_ target: String) -> some View {
    let starred = favorites.contains(target)
    return Button {
      Task {
        await model.toggleFavorite(isFavorite: starred)
        try? await $favorites.load()
      }
    } label: {
      Image(web: .star, size: 14)
    }
    .buttonStyle(.plain)
    .foregroundStyle(starred ? Palette.star : Palette.secondary)
    .help(starred ? "Remove from favorites" : "Add to favorites")
    .accessibilityLabel(starred ? "Remove from favorites" : "Add to favorites")
  }

  var tabs: some View {
    HStack(spacing: 4) {
      ScrollView(.horizontal, showsIndicators: false) {
        HStack(spacing: Scale.sp4) {
          ForEach(BuiltinView.allCases, id: \.self) { v in
            ViewTab(
              title: v.label, icon: nil, count: v == .needs ? SessionGrouping.needsYouCount(list.sessions) : nil,
              isOn: model.savedViewID == nil && model.quick.isEmpty && model.view == v
            ) { model.show(.view(v)) }
          }
          ForEach(savedViews.sortedByName(\.name)) { v in
            ViewTab(title: v.name, icon: nil, count: nil, isOn: model.savedViewID == v.id && model.quick.isEmpty) {
              model.open(v)
            }
            .help(v.description)
            .contextMenu { SavedViewMenu(model: model, view: v) }
          }
          if model.isNamingView {
            WebTab(isOn: true, isDashed: true, action: {}) {
              Image(web: .layers, size: Scale.iconSm)
              Text("New view")
            }
          }
          Button {
            model.isNamingView = true
          } label: {
            Label("Save as a new view", web: .plus)
          }
          .roundItem()
          .help("Save as a new view")
        }
      }
      FilterMenu(model: model, sessions: sessions, names: names)
        .roundItem(isFilled: true)
        .overlay(alignment: .topTrailing) {
          // The web's `.ui-round-dot`: filters are on.
          if !model.filter.isEmpty {
            Circle().fill(Token.dot).frame(width: 7, height: 7)
          }
        }
      DisplayMenu(model: model).roundItem(isFilled: true)
    }
    .padding(.horizontal, Scale.sp8)
    .frame(height: 43)
  }

  var findBox: some View {
    HStack(spacing: 6) {
      Image(web: .search, size: 14).foregroundStyle(Palette.secondary)
      TextField("Find in view…", text: $model.search)
        .textFieldStyle(.plain)
        .focused($isFindFocused)
        .onSubmit { isFindFocused = false }
        .onExitCommand { closeFind() }
      if !model.search.isEmpty {
        Button { model.search = "" } label: { Image(web: .x, size: 12) }
          .buttonStyle(.plain)
          .foregroundStyle(Palette.secondary)
          .help("Clear the search")
      }
    }
    .font(Typography.row)
    .padding(.horizontal, 8)
    .frame(width: 240, height: 26)
    .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(Palette.chipFill))
    .overlay(RoundedRectangle(cornerRadius: Metrics.corner).strokeBorder(Palette.chipBorder, lineWidth: 1))
    .onAppear { takeFind() }
    .onChange(of: model.findRequest) { takeFind() }
    // As on the web, a box left empty closes when it loses focus.
    .onChange(of: isFindFocused) { _, focused in
      if !focused, model.search.isEmpty { model.isFindShown = false }
    }
  }

  /// ⌘F, with no button of its own: the web opens Find from the keyboard or the command menu.
  var findShortcut: some View {
    Button("Find in view") { model.find() }
    .keyboardShortcut("f")
    .opacity(0)
    .frame(width: 0, height: 0)
    .accessibilityHidden(true)
  }

  /// Puts the keyboard in the box once it is on screen and selects what is typed there, so the
  /// next keystroke replaces it.
  func takeFind() {
    isFindFocused = true
    Task { @MainActor in
      // The field takes the keyboard on a later pass; its editor then holds what is typed.
      for _ in 0..<20 {
        let windows = [NSApp.keyWindow].compactMap { $0 } + NSApp.windows
        if let editor = windows.lazy.compactMap({ $0.firstResponder as? NSTextView }).first(where: \.isFieldEditor) {
          editor.selectAll(nil)
          return
        }
        try? await Task.sleep(for: .milliseconds(16))
      }
    }
  }

  func closeFind() {
    model.search = ""
    model.isFindShown = false
    isFindFocused = false
  }
}

/// A saved view's tab menu, as the web's: favorite it or delete it.
struct SavedViewMenu: View {
  let model: AppModel
  let view: SavedView
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews

  var body: some View {
    let starred = favorites.contains(view.target)
    Button(starred ? "Unfavorite" : "Favorite") {
      let backend = model.router.current
      let target = view.target
      Task {
        if starred { try? await backend.removeFavorite(target) } else { try? await backend.setFavorite(target) }
        try? await $favorites.load()
      }
    }
    Divider()
    Button("Delete…", role: .destructive) {
      let id = view.id
      model.confirm = AppModel.Confirmation(
        title: "Delete the view “\(view.name)”?", message: "Its filter is removed; no sessions change.",
        actionTitle: "Delete", isDestructive: true
      ) {
        if model.savedViewID == id { model.show(.view(.all)) }
        try? await model.router.current.deleteSavedView(id: id)
        try? await $savedViews.load()
      }
    }
  }
}

/// A view as one of the web's tabs: its icon, name and count.
struct ViewTab: View {
  let title: String
  let icon: WebIconName?
  let count: Int?
  let isOn: Bool
  let action: () -> Void

  var body: some View {
    WebTab(isOn: isOn, action: action) {
      if let icon { Image(web: icon, size: Scale.iconSm).foregroundStyle(Palette.secondary) }
      Text(title)
      if let count, count > 0 {
        Text("\(count)").fontWeight(.regular).monospacedDigit().foregroundStyle(Palette.secondary)
      }
    }
  }
}

/// Lays out, groups and orders the sessions, and picks what each row shows.
struct DisplayMenu: View {
  @Bindable var model: AppModel

  var body: some View {
    Menu {
      Picker("Layout", selection: $model.layout) {
        ForEach(SessionsLayout.allCases, id: \.self) { Text($0.label).tag($0) }
      }
      .pickerStyle(.inline)
      Divider()
      Picker(model.layout == .board ? "Columns" : "Grouping", selection: $model.grouping) {
        ForEach(ListGrouping.allCases, id: \.self) { Text($0.label).tag($0) }
      }
      .pickerStyle(.inline)
      Divider()
      Picker("Ordering", selection: $model.ordering) {
        ForEach(SessionOrdering.allCases, id: \.self) { Text($0.label).tag($0) }
      }
      .pickerStyle(.inline)
      Divider()
      Toggle("Show idle sessions", isOn: $model.showIdle)
      Menu("Properties") {
        ForEach(RowProperty.allCases) { p in
          Toggle(p.label, isOn: Binding(
            get: { model.properties.contains(p) },
            set: { model.properties = RowProperty.toggle(model.properties, p, on: $0) }))
        }
      }
    } label: {
      Label("Display options", web: .display)
    }
    .help("Layout, grouping, ordering and what rows show")
  }
}

/// The active filters, one chip per facet: its name, the operator, which flips between is and is
/// not where the facet allows it, the values, and a remove button. Then Add filter, and Clear or
/// Save as a new view.
struct FilterBar: View {
  @Bindable var model: AppModel
  let sessions: [Session]
  let names: [String: String]
  let savedViews: [SavedView]

  var body: some View {
    HStack(spacing: 6) {
      ScrollView(.horizontal, showsIndicators: false) {
        HStack(spacing: 6) {
          ForEach(SessionFacet.menuOrder.filter { model.filter.selection[$0] != nil }) { chip($0) }
          FilterMenu(model: model, sessions: sessions, names: names, title: "Add filter", icon: .plus, opensOnKey: false)
            .roundItem()
        }
      }
      if let v = savedViews.first(where: { $0.id == model.savedViewID }) {
        if model.filter != v.filter {
          Button("Reset") { model.open(v) }.buttonStyle(.plain).foregroundStyle(Palette.secondary)
        }
      } else if !model.isNamingView {
        // Naming a view, its row has the actions; the bar has none, as the web's.
        Button("Clear") { model.filter.clear() }.buttonStyle(.plain).foregroundStyle(Palette.secondary)
        Button("Save") { model.isNamingView = true }.buttonStyle(.plain).foregroundStyle(Color.bossAccent)
      }
    }
    .font(Typography.rowSecondary)
    // The web's `.ui-fbar`: a box on `--bg-4`, ringed in `--border-panel`, 8pt in from the pane.
    .padding(Scale.sp10)
    .background(
      RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.bg4)
        .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.borderPanel, lineWidth: 0.5)))
    .padding(.horizontal, Scale.sp8)
    .padding(.bottom, Scale.sp8)
  }

  func chip(_ facet: SessionFacet) -> some View {
    let labels = (model.filter.selection[facet] ?? []).map { facet.valueLabel($0, names: names) }.sorted()
    let negated = model.filter.negated.contains(facet)
    let op = SessionFacet.operatorText(valueCount: labels.count, negated: negated)
    return HStack(spacing: 4) {
      Text(facet.label).foregroundStyle(Palette.secondary)
      if facet.isNegatable {
        Button(op) { model.filter.flip(facet) }
          .buttonStyle(.plain)
          .foregroundStyle(Palette.tertiary)
          .help(negated ? "Show sessions with these values" : "Hide sessions with these values")
      } else {
        Text(op).foregroundStyle(Palette.tertiary)
      }
      FacetValuesButton(model: model, facet: facet, sessions: sessions, names: names) {
        Text(labels.count == 1 ? labels[0] : "\(labels.count) \(facet.plural)").foregroundStyle(Palette.title)
      }
      .fixedSize()
      .help(labels.joined(separator: ", "))
      Button {
        model.filter.clear(facet)
      } label: {
        Image(web: .x, size: 10)
      }
      .buttonStyle(.plain)
      .foregroundStyle(Palette.secondary)
      .help("Remove the \(facet.label) filter")
      .accessibilityLabel("Remove \(facet.label) filter")
    }
    .lineLimit(1)
    .padding(.horizontal, 8)
    .frame(height: 24)
    .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(Palette.chipFill))
    .overlay(RoundedRectangle(cornerRadius: Metrics.corner).strokeBorder(Palette.chipBorder, lineWidth: 1))
  }
}

/// Shows the sidebar where it is folded away, or in a popover in a one-pane window. The window
/// has no toolbar, so the button sits at the start of the pane's breadcrumb, after the window's
/// buttons.
struct SidebarToggle: View {
  @Bindable var model: AppModel

  var body: some View {
    if model.windowLayout == .compact {
      Button {
        model.isSidebarPopoverShown.toggle()
      } label: {
        Label("Show sidebar", web: .menu)
      }
      .roundItem()
      .help("Show the sidebar")
      .tokenPopover(isPresented: $model.isSidebarPopoverShown, arrowEdge: .bottom) {
        SidebarView(model: model).frame(width: Metrics.sidebarWidth, height: 520)
      }
      .padding(.leading, Metrics.trafficLightsWidth)
    } else if !model.isSidebarShown {
      Button {
        model.isSidebarShown = true
      } label: {
        Label("Show sidebar", web: .menu)
      }
      .roundItem()
      .help("Show the sidebar (⌃⌘S)")
      .padding(.leading, Metrics.trafficLightsWidth)
    }
  }
}

extension View {
  /// A 28pt round button or menu holding one icon, as the web's RoundButton; filled, it sits
  /// raised on `--btn` with its ring, as `.ui-round.is-fill`.
  func roundItem(isFilled: Bool = false) -> some View {
    self
      .labelStyle(.iconOnly)
      .buttonStyle(.borderless)
      .menuStyle(.borderlessButton)
      .menuIndicator(.hidden)
      .foregroundStyle(Palette.secondary)
      .frame(width: Scale.hCtl, height: Scale.hCtl)
      .background {
        if isFilled {
          Circle().fill(Token.btn)
            .shadow(color: Palette.cardShadow, radius: 1.5, y: 0.5)
            .overlay(Circle().strokeBorder(Token.ring, lineWidth: 0.5))
        }
      }
      .contentShape(Circle())
  }
}

/// Naming the current filter as a view (shared/ui/views/NewViewRow.tsx): an icon tile, the name
/// and an optional description, then Cancel and Create view. Return in either field creates it;
/// Escape cancels.
struct NewViewRow: View {
  @Bindable var model: AppModel
  @SharedReader(.savedViews) var savedViews
  @State var name = ""
  @State var detail = ""
  @FocusState var isNameFocused: Bool

  var trimmed: String { name.trimmingCharacters(in: .whitespaces) }

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Image(web: .layers, size: Scale.iconMd)
        .foregroundStyle(Palette.secondary)
        .frame(width: Scale.hCtl, height: Scale.hCtl)
        .background(RoundedRectangle(cornerRadius: Scale.rSm).fill(Token.bg3))
      VStack(alignment: .leading, spacing: Scale.sp2) {
        TextField("View name", text: $name, prompt: Text("View name").foregroundStyle(Palette.tertiary))
          .font(.system(size: Scale.fsRegular, weight: .medium))
          .foregroundStyle(Palette.title)
          .focused($isNameFocused)
        TextField("Description", text: $detail, prompt: Text("Description (optional)").foregroundStyle(Palette.tertiary))
          .font(.system(size: Scale.fsSmall))
          .foregroundStyle(Palette.secondary)
      }
      .textFieldStyle(.plain)
      .onSubmit(create)
      .onExitCommand(perform: cancel)
      Button("Cancel", action: cancel).plainButton()
      Button("Create view", action: create).primaryButton().disabled(trimmed.isEmpty)
    }
    .padding(.top, Scale.sp14)
    .padding(.horizontal, Scale.sp18)
    .padding(.bottom, Scale.sp10)
    .overlay(alignment: .bottom) { Rectangle().fill(Token.border).frame(height: 1) }
    .onAppear { isNameFocused = true }
  }

  func cancel() { model.isNamingView = false }

  func create() {
    guard !trimmed.isEmpty else { return }
    let filter = model.filter
    let (name, detail) = (trimmed, detail)
    Task {
      do {
        let v = try await model.router.current.createSavedView(name: name, description: detail, filter: filter)
        try? await $savedViews.load()
        model.isNamingView = false
        model.open(v)
        model.banner = AppModel.Banner(text: "View created · \(v.name)", isError: false)
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
    }
  }
}
