import AppKit
import BossCore
import Carbon.HIToolbox
import Sharing
import SwiftUI

/// The Filter button and its panel (shared/ui/views/FilterMenu.tsx): the facets under an
/// "Add filter…" field, and beside them the open facet's values under a "Filter…" field, each with
/// its glyph and session count. Typing narrows either list, and the facets' field also offers the
/// values it matches, as Linear's quick filters do. The keys follow `FilterMenuKey`. A native menu
/// jumps only to a first letter, so the panel is the web's rather than an NSMenu.
struct FilterMenu: View {
  @Bindable var model: AppModel
  let sessions: [Session]
  let names: [String: String]
  var title = "Filter"
  var icon = WebIconName.filter
  var iconSize: CGFloat = 16
  /// The header's Filter opens on `f`, as on the web; the filter bar's Add filter has its own state.
  var opensOnKey = true
  @State var isOpen = false

  var isShown: Binding<Bool> { opensOnKey ? $model.isFilterMenuShown : $isOpen }

  var body: some View {
    Button { isShown.wrappedValue.toggle() } label: { Label(title, web: icon, size: iconSize) }
      .help("Add a filter")
      .menuPanel(isPresented: isShown) {
        FilterPanel(model: model, sessions: sessions, names: names)
      }
  }
}

/// A filter chip's values (the web's FilterMenu with `only`): the one facet's panel alone. The
/// chip styles the button.
struct FacetValuesButton<Label: View>: View {
  @Bindable var model: AppModel
  let facet: SessionFacet
  let sessions: [Session]
  let names: [String: String]
  @ViewBuilder let label: Label
  @State var isOpen = false

  var body: some View {
    Button { isOpen.toggle() } label: { label }
      .menuPanel(isPresented: $isOpen) {
        FilterPanel(model: model, sessions: sessions, names: names, only: facet)
      }
  }
}

/// What a key does to a column of the filter menu, as the web's menuKeys.ts `rowKey`: ↑ and ↓
/// move the highlight, wrapping; Return runs the highlighted row or else the first; → opens a
/// highlighted facet and Space ticks a highlighted value, so with nothing highlighted Space types;
/// ← and Escape go back to the facets from values opened under them; Escape on the facets, or on
/// a chip's values alone, closes the menu.
enum FilterMenuKey: Equatable {
  case move(to: Int)
  case open(at: Int)
  case toggle(at: Int)
  case back
  case close

  /// A row opens a facet's values, or ticks a value.
  enum Row { case facet, value }

  enum Press {
    case up, down, left, right, enter, space, escape

    /// The key pressed bare; a key with a modifier is the field's, ⌘A or ⇧← say.
    init?(_ event: NSEvent) {
      guard event.modifierFlags.isDisjoint(with: [.command, .control, .option, .shift]) else { return nil }
      switch Int(event.keyCode) {
      case kVK_UpArrow: self = .up
      case kVK_DownArrow: self = .down
      case kVK_LeftArrow: self = .left
      case kVK_RightArrow: self = .right
      case kVK_Return, kVK_ANSI_KeypadEnter: self = .enter
      case kVK_Space: self = .space
      case kVK_Escape: self = .escape
      default: return nil
      }
    }
  }

  static func of(_ press: Press, rows: [Row], highlight: Int, isNested: Bool) -> FilterMenuKey? {
    let lit = rows.indices.contains(highlight) ? rows[highlight] : nil
    switch press {
    case .up, .down:
      guard !rows.isEmpty else { return nil }
      let step = press == .down ? 1 : -1
      return .move(to: highlight < 0 ? (step > 0 ? 0 : rows.count - 1) : (highlight + step + rows.count) % rows.count)
    case .enter:
      let at = max(0, highlight)
      guard rows.indices.contains(at) else { return nil }
      return rows[at] == .facet ? .open(at: at) : .toggle(at: at)
    case .right: return lit == .facet ? .open(at: highlight) : nil
    case .space: return lit == .value ? .toggle(at: highlight) : nil
    case .left: return isNested ? .back : nil
    case .escape: return isNested ? .back : .close
    }
  }
}

/// A row of the facets' column: a facet, or a value its field matched.
enum FilterMenuRow: Hashable {
  case facet(SessionFacet)
  case value(SessionFacet, String)

  var kind: FilterMenuKey.Row {
    if case .facet = self { .facet } else { .value }
  }
}

struct FilterPanel: View {
  @Bindable var model: AppModel
  let sessions: [Session]
  let names: [String: String]
  var only: SessionFacet?
  /// The facet whose values show first, for the screen captures.
  var initiallyOpen: SessionFacet?
  @State var query = ""
  @State var valueQuery = ""
  @State var open: SessionFacet?
  @State var highlight = -1
  @State var valueHighlight = -1
  @FocusState var focus: Column?
  @Environment(\.menuPanel) var panel

  enum Column { case facets, values }

  static func matches(_ text: String, _ query: String) -> Bool {
    let needle = query.trimmingCharacters(in: .whitespaces)
    return needle.isEmpty || text.localizedCaseInsensitiveContains(needle)
  }

  /// The facets with values, in menu order.
  var offered: [SessionFacet] { SessionFacet.menuOrder.filter { !$0.options(in: sessions, names: names).isEmpty } }

  /// The facets `query` matches, then, once something is typed, the values it matches.
  var rows: [FilterMenuRow] {
    let facets = offered.filter { Self.matches($0.label, query) }.map(FilterMenuRow.facet)
    guard !query.trimmingCharacters(in: .whitespaces).isEmpty else { return facets }
    return facets
      + offered.flatMap { facet in
        facet.options(in: sessions, names: names)
          .filter { Self.matches(facet.valueLabel($0, names: names), query) }
          .map { FilterMenuRow.value(facet, $0) }
      }
  }

  var shown: SessionFacet? { only ?? open }

  func values(_ facet: SessionFacet) -> [String] {
    facet.options(in: sessions, names: names).filter { Self.matches(facet.valueLabel($0, names: names), valueQuery) }
  }

  var body: some View {
    HStack(alignment: .top, spacing: 0) {
      if only == nil {
        facetColumn.frame(minWidth: Scale.panelWXs + 29)
      }
      if let facet = shown {
        if only == nil { Rectangle().fill(Token.menuSep).frame(width: 1) }
        valueColumn(facet).frame(minWidth: 240)
      }
    }
    .fixedSize()
    .background(Palette.menu)
    .menuPanelKeys(handleKey)
    .onAppear {
      open = initiallyOpen
      focus = only == nil ? .facets : .values
    }
  }

  var facetColumn: some View {
    VStack(alignment: .leading, spacing: 0) {
      FilterSearchField(placeholder: "Add filter…", label: "Add filter", text: $query)
        .focused($focus, equals: .facets)
        .onChange(of: query) { highlight = -1 }
      VStack(spacing: 0) {
        ForEach(Array(rows.enumerated()), id: \.element) { i, row in
          switch row {
          case .facet(let facet):
            FilterRow(isHighlighted: open == facet, isKeyed: i == highlight, action: { openFacet(facet) }) {
              Image(web: facet.icon, size: Scale.iconLg).foregroundStyle(Palette.secondary)
              Text(facet.label)
              Spacer(minLength: Scale.sp16)
              Text(verbatim: "▶").font(.system(size: 6)).foregroundStyle(Palette.tertiary).padding(.trailing, Scale.sp2)
            }
            .onHover { if $0 { open = facet } }
          case .value(let facet, let value):
            valueRow(facet, value, isKeyed: i == highlight, showsFacet: true)
          }
        }
      }
      .padding(.vertical, Scale.sp6)
    }
  }

  func valueColumn(_ facet: SessionFacet) -> some View {
    let shownValues = values(facet)
    return VStack(alignment: .leading, spacing: 0) {
      FilterSearchField(placeholder: "Filter…", label: "Filter \(facet.plural)", text: $valueQuery)
        .focused($focus, equals: .values)
        .onChange(of: valueQuery) { valueHighlight = -1 }
      VStack(spacing: 0) {
        if shownValues.isEmpty {
          Text(valueQuery.isEmpty ? "No \(facet.plural) yet" : "No matches")
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .padding(.horizontal, Scale.sp12)
            .padding(.top, Scale.sp4)
            .padding(.bottom, Scale.sp6)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        ForEach(Array(shownValues.enumerated()), id: \.element) { i, value in
          valueRow(facet, value, isKeyed: i == valueHighlight, showsFacet: false)
        }
      }
      .padding(.vertical, Scale.sp6)
    }
  }

  /// A value's row: its checkbox, its facet's name where values of several facets share a list,
  /// its glyph, its name and its count.
  func valueRow(_ facet: SessionFacet, _ value: String, isKeyed: Bool, showsFacet: Bool) -> some View {
    let isOn = model.filter.selection[facet]?.contains(value) ?? false
    let n = facet.count(value, in: sessions)
    return FilterRow(isKeyed: isKeyed, action: { model.filter.toggle(facet, value) }) {
      FilterCheckbox(isOn: isOn)
      if showsFacet { Text(facet.label).foregroundStyle(Palette.secondary) }
      ValueGlyph(
        facet: facet, value: value, sessions: sessions, name: facet.valueLabel(value, names: names),
        saved: model.savedRepoMarks)
      Text(facet.valueLabel(value, names: names))
      Spacer(minLength: Scale.sp16)
      if n > 0 {
        Text(n == 1 ? "1 session" : "\(n) sessions")
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.tertiary)
          .padding(.trailing, Scale.sp4)
      }
    }
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }

  /// A key pressed anywhere in the panel, before the field holding the keyboard sees it.
  func handleKey(_ event: NSEvent) -> Bool {
    guard let press = FilterMenuKey.Press(event) else { return false }
    if let facet = shown, only != nil || focus == .values {
      let shownValues = values(facet)
      let rows = shownValues.map { _ in FilterMenuKey.Row.value }
      switch FilterMenuKey.of(press, rows: rows, highlight: valueHighlight, isNested: only == nil) {
      case .move(let to): valueHighlight = to
      case .toggle(let at): model.filter.toggle(facet, shownValues[at])
      case .back: back()
      case .close: panel?.dismiss()
      case .open, nil: return false
      }
      return true
    }
    let rows = rows
    switch FilterMenuKey.of(press, rows: rows.map(\.kind), highlight: highlight, isNested: false) {
    case .move(let to): highlight = to
    case .open(let at):
      guard case .facet(let facet) = rows[at] else { return false }
      openFacet(facet)
    case .toggle(let at):
      guard case .value(let facet, let value) = rows[at] else { return false }
      model.filter.toggle(facet, value)
    case .close: panel?.dismiss()
    case .back, nil: return false
    }
    return true
  }

  /// Opens a facet's values with the keyboard in them, so only their highlight is ringed.
  func openFacet(_ facet: SessionFacet) {
    open = facet
    highlight = -1
    valueQuery = ""
    valueHighlight = -1
    focus = .values
  }

  /// From a facet's values to the facets, the facet highlighted.
  func back() {
    highlight = open.flatMap { rows.firstIndex(of: .facet($0)) } ?? -1
    open = nil
    focus = .facets
  }
}

/// The panel's search row (`.ui-pop-in`): a field across the top over a hairline.
struct FilterSearchField: View {
  let placeholder: String
  let label: String
  @Binding var text: String
  /// The hairline under it, which a field alone in its panel goes without.
  var hasRule = true

  var body: some View {
    TextField(label, text: $text, prompt: Text(placeholder).foregroundStyle(Palette.secondary))
      .textFieldStyle(.plain)
      .font(.system(size: Scale.fsSmall))
      .foregroundStyle(Palette.title)
      .padding(.leading, Scale.sp14)
      .padding(.trailing, Scale.sp12)
      .frame(height: Scale.sp18 * 2)
      .overlay(alignment: .bottom) { if hasRule { Rectangle().fill(Token.menuSep).frame(height: 1) } }
  }
}

/// A row of a panel that keeps its own highlight, moved by its search field's arrow keys: the
/// menu's row, lit while highlighted or under the pointer.
struct FilterRow<Content: View>: View {
  /// Lit whatever the pointer does, as a facet whose values are open is.
  var isHighlighted = false
  /// The row the panel's keys moved to, ringed as a highlighted session card is.
  var isKeyed = false
  let action: () -> Void
  @ViewBuilder let content: Content

  var body: some View {
    MenuItemFrame(isHighlighted: isHighlighted || isKeyed, isKeyed: isKeyed, action: action) { isLit, run in
      MenuItemLabel(run: run) { content }
        .foregroundStyle(Palette.body)
        .environment(\.filterRowIsLit, isLit)
    }
  }
}

extension EnvironmentValues {
  /// Whether the menu row around a view is highlighted or under the pointer.
  @Entry var filterRowIsLit = false
}

/// A value row's checkbox (`.ui-cb`): hidden until the row is lit, filled with the accent when on.
struct FilterCheckbox: View {
  let isOn: Bool
  @Environment(\.filterRowIsLit) var isLit

  var body: some View {
    RoundedRectangle(cornerRadius: Scale.r2xs)
      .fill(isOn ? Token.accent : Color.clear)
      .overlay(RoundedRectangle(cornerRadius: Scale.r2xs).strokeBorder(isOn ? Token.accent : Token.cbBorder, lineWidth: 1))
      .overlay { if isOn { Image(web: .check, size: Scale.iconXs).foregroundStyle(Palette.onAccent) } }
      .frame(width: Scale.iconMd, height: Scale.iconMd)
      .opacity(isOn || isLit ? 1 : 0)
  }
}

/// What leads a value (shared/ui/views/OptionGlyph.tsx): a status glyph, an icon, a label's
/// colour dot or an agent's lettered disc.
struct ValueGlyph: View {
  let facet: SessionFacet
  let value: String
  let sessions: [Session]
  /// A status glyph's size: the menu's 14pt, or a chip's 12pt.
  var statusSize = Scale.iconMd
  /// A repository's name, which its default mark hashes where its origin names no host.
  var name = ""
  var saved: [String: RepoMarkChoice] = [:]
  @SharedReader(.repositories) var repositories

  var body: some View {
    switch facet {
    case .status:
      if let g = SessionGroup(rawValue: value) { status(g.glyph) }
    case .needs:
      if let n = SessionNeed(rawValue: value) { status(n.glyph) }
    case .label:
      let color = sessions.lazy.flatMap(\.labels).first { $0.name == value }?.color ?? ""
      Circle().fill(Color(hex: color) ?? Palette.secondary).frame(width: Scale.icon2xs, height: Scale.icon2xs)
    case .reviewPage:
      Image(web: value == "yes" ? .proof : .x, size: Scale.iconLg).foregroundStyle(Palette.secondary)
    case .size:
      Image(web: .pr, size: Scale.iconLg).foregroundStyle(Palette.secondary)
    case .author:
      Image(web: .user, size: Scale.iconLg).foregroundStyle(Palette.secondary)
    case .targetBranch:
      Image(web: .branch, size: Scale.iconLg).foregroundStyle(Palette.secondary)
    case .agent:
      let isClaude = value == "claude"
      Text(["claude": "C", "codex": "X"][value] ?? String(value.prefix(1)).uppercased())
        .font(.system(size: 9, weight: .bold))
        .foregroundStyle(isClaude ? Token.link : Palette.body)
        .frame(width: Scale.iconLg, height: Scale.iconLg)
        .background(Circle().fill(isClaude ? Palette.accentSoft : Token.bg3))
    case .repository:
      RepoMarkView(
        mark: RepoMarks(sessions: sessions, repositories: repositories, saved: saved)
          .mark(originURL: value, displayName: name))
    case .organization, .machine:
      EmptyView()
    }
  }

  func status(_ kind: StatusGlyph.Kind) -> some View {
    StatusGlyph(kind: kind).scaleEffect(statusSize / Scale.iconMd).frame(width: statusSize, height: statusSize)
  }
}

extension SessionFacet {
  /// The web's facet icon (features/sessions/lib/sessionFacets.ts FACET_SHAPES).
  var icon: WebIconName {
    switch self {
    case .status: .layers
    case .needs: .bolt
    case .label: .tag
    case .repository: .repo
    case .organization: .members
    case .machine: .device
    case .reviewPage: .proof
    case .size: .pr
    case .agent: .sparkle
    case .author: .user
    case .targetBranch: .branch
    }
  }
}
