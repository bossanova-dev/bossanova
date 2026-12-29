import BossApp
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
  @State private var tabDrag = ViewTabDrag()

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      crumbs
      tabs
      // Naming a view opens its row under the tabs and the filter bar with it, as the web's
      // NewViewRow does.
      if model.isNamingView { NewViewRow(model: model) }
      if model.isFilterBarShown { FilterBar(model: model, sessions: sessions, names: names) }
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
          .disabled(!model.capabilities.contains(.machineContent))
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
      ScrollViewReader { proxy in
      ScrollView(.horizontal, showsIndicators: false) {
        HStack(spacing: Scale.sp4) {
          ForEach(model.viewTabs(savedViews), id: \.self) { item in
            let target = item.viewTarget ?? ""
            tab(item).modifier(DraggedTab(target: target, saved: savedViews, model: model, drag: tabDrag)).id(target)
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
        .coordinateSpace(.named(ViewTabDrag.content))
      }
      .scrollsUnder(tabDrag, current: model.currentViewTab)
      // ← and → can ring a tab scrolled out of sight; it scrolls into view.
      .onChange(of: model.focusedViewTab) {
        if let tab = model.focusedViewTab?.viewTarget { proxy.scrollTo(tab) }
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

  @ViewBuilder func tab(_ item: SidebarItem) -> some View {
    if case .view(let v) = item {
      ViewTab(
        title: v.label, icon: nil, count: v == .needs ? SessionGrouping.needsYouCount(model.staying(list.sessions)) : nil,
        isOn: model.savedViewID == nil && model.quick.isEmpty && model.view == v,
        isFocused: model.focusedViewTab == item
      ) { model.show(item) }
    } else if case .saved(let id) = item, let v = savedViews.first(where: { $0.id == id }) {
      ViewTab(
        title: v.name, icon: nil, count: nil, isOn: model.savedViewID == id && model.quick.isEmpty, isFocused: model.focusedViewTab == item
      ) { model.open(v) }
      .help(v.description)
      .contextMenu { SavedViewMenu(model: model, view: v) }
    }
  }

  /// Find in view (shared/ui/views/FindBox.css `.ui-find`): a 160pt field on the page ground
  /// under a hairline, the glyph over its leading padding and Close find over its trailing once
  /// there is text, which closes the box as the web's does.
  var findBox: some View {
    HStack(spacing: 0) {
      Image(web: .search, size: Scale.sp16)
        .foregroundStyle(Palette.secondary)
        .frame(width: Scale.sp16 * 2 - Scale.sp6, alignment: .trailing)
        .padding(.trailing, Scale.sp6)
        .accessibilityHidden(true)
      TextField("Search", text: $model.search, prompt: Text("Search").foregroundStyle(Palette.secondary))
        .textFieldStyle(.plain)
        .fontWeight(.medium)
        .foregroundStyle(Token.text)
        .accessibilityLabel("Search")
        .focused($isFindFocused)
        .onSubmit { model.focusList() }
        .onExitCommand { closeFind() }
      if !model.search.isEmpty {
        Button(action: closeFind) {
          Image(web: .x, size: Scale.sp12).frame(width: Scale.hCtlXs, height: Scale.hCtlXs).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(Palette.secondary)
        .help("Close find")
        .accessibilityLabel("Close find")
        .padding(.trailing, Scale.sp3)
      }
    }
    .font(.system(size: Scale.fsSmall))
    .frame(width: 160, height: Scale.hCtl)
    .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.bg))
    .overlay(
      RoundedRectangle(cornerRadius: Scale.rControl)
        .strokeBorder(isFindFocused ? Token.focusRing : Token.findBorder, lineWidth: isFindFocused ? 1 : Scale.strokeHair)
    )
    // Linear sits the field 2pt above the header's middle.
    .offset(y: -Scale.sp2)
    .onAppear { takeFind() }
    .onChange(of: model.findRequest) { takeFind() }
    // As on the web, a box left empty closes when it loses focus.
    .onChange(of: isFindFocused) { _, focused in
      if !focused, model.search.isEmpty { model.isFindShown = false }
    }
  }

  /// ⌘F, with no button of its own: the web opens Find from the keyboard or the command menu.
  var findShortcut: some View {
    Button("Search sessions") { model.find() }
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
        await model.attempt {
          if starred { try await backend.removeFavorite(target) } else { try await backend.setFavorite(target) }
        }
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
        await model.attempt {
          try await model.router.current.deleteSavedView(id: id)
          if model.savedViewID == id { model.show(.view(.all)) }
        }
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
  /// The keyboard is on the tab, after v.
  var isFocused = false
  let action: () -> Void

  var body: some View {
    WebTab(isOn: isOn, isFocused: isFocused, action: action) {
      if let icon { Image(web: icon, size: Scale.iconSm).foregroundStyle(Palette.secondary) }
      Text(title)
      if let count, count > 0 {
        Text("\(count)").fontWeight(.regular).monospacedDigit().foregroundStyle(Palette.secondary)
      }
    }
  }
}

/// A view's tab that the pointer drags along the row; a click still opens it.
private struct DraggedTab: ViewModifier {
  let target: String
  let saved: SavedViews
  let model: AppModel
  let drag: ViewTabDrag

  func body(content: Content) -> some View {
    content
      .slides(target, in: drag)
      .highPriorityGesture(
        DragGesture(minimumDistance: 5, coordinateSpace: .global)
          .onChanged { drag.move(target, of: model.viewTabs(saved).compactMap(\.viewTarget), to: $0.location.x, from: $0.startLocation.x) }
          .onEnded { _ in if let targets = drag.end() { model.reorderViewTabs(targets) } }
      )
      .accessibilityAction(named: "Move left") { model.moveViewTab(target, by: -1, saved: saved) }
      .accessibilityAction(named: "Move right") { model.moveViewTab(target, by: 1, saved: saved) }
  }
}

/// Lays out, groups and orders the sessions, and picks what each row shows.
struct DisplayMenu: View {
  @Bindable var model: AppModel

  var body: some View {
    DropdownMenu(edge: .trailing, minWidth: 220) {
      DisplayMenuItems(model: model)
    } label: {
      Label("Display options", web: .display)
    }
    .help("Layout, grouping, ordering and what rows show")
  }
}

/// The display menu's rows: the layout, grouping, sub-sessions and ordering, each ticked on the current one,
/// then whether idle sessions show, and the row properties in a submenu.
struct DisplayMenuItems: View {
  @Bindable var model: AppModel
  @SharedReader(.savedViews) var savedViews

  var body: some View {
    MenuSectionTitle("Layout")
    ForEach(SessionsLayout.allCases, id: \.self) { l in MenuCheckRow(l.label, isOn: model.layout == l) { model.layout = l } }
    MenuSeparator()
    MenuSectionTitle(model.layout == .board ? "Columns" : "Grouping")
    ForEach(ListGrouping.allCases, id: \.self) { g in
      MenuCheckRow(g.label, isOn: model.shownGrouping(savedViews) == g) {
        model.choose(ViewDisplayOptions(grouping: g), saved: savedViews)
      }
    }
    MenuSeparator()
    MenuSectionTitle("Sub-sessions")
    ForEach(SubSessions.allCases, id: \.self) { s in
      MenuCheckRow(s.label, isOn: model.shownSubSessions(savedViews) == s) {
        model.choose(ViewDisplayOptions(subSessions: s), saved: savedViews)
      }
    }
    MenuSeparator()
    MenuSectionTitle("Ordering")
    ForEach(SessionOrdering.allCases, id: \.self) { o in MenuCheckRow(o.label, isOn: model.ordering == o) { model.ordering = o } }
    MenuSeparator()
    SubmenuRow(key: "properties", title: "Properties") {
      MenuList {
        ForEach(RowProperty.allCases) { p in
          Toggle(p.label, isOn: Binding(
            get: { model.properties.contains(p) },
            set: { model.properties = RowProperty.toggle(model.properties, p, on: $0) }))
        }
      }
    }
  }
}

/// Shows the sidebar where it is folded away, or in a menu panel in a one-pane window. The window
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
      .menuPanel(isPresented: $model.isSidebarPopoverShown) {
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
  @State var isCreating = false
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
      Button(isCreating ? "Creating…" : "Create view", action: create).primaryButton().disabled(isCreating || trimmed.isEmpty)
    }
    .padding(.top, Scale.sp14)
    .padding(.horizontal, Scale.sp18)
    .padding(.bottom, Scale.sp10)
    .overlay(alignment: .bottom) { Rectangle().fill(Token.border).frame(height: 1) }
    .onAppear { isNameFocused = true }
  }

  func cancel() { model.isNamingView = false }

  func create() {
    guard !isCreating, !trimmed.isEmpty else { return }
    let filter = model.filter
    let display = ViewDisplayOptions(
      grouping: model.shownGrouping(savedViews), subSessions: model.shownSubSessions(savedViews))
    let (name, detail) = (trimmed, detail)
    isCreating = true
    Task {
      defer { isCreating = false }
      do {
        let v = try await model.router.current.createSavedView(
          name: name, description: detail, filter: filter, display: display)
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
