import BossCore
import SwiftUI

/// The Filter button and its panel (shared/ui/views/FilterMenu.tsx): the facets under an
/// "Add filter…" field, and beside them the open facet's values under a "Filter…" field, each with
/// its glyph and session count. Typing narrows either list; the arrow keys move through it,
/// Return picks, Right opens a facet's values and Left goes back. A native menu jumps only to
/// a first letter, so the panel is the web's rather than an NSMenu.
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
      .tokenPopover(isPresented: isShown, arrowEdge: .bottom) {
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
      .tokenPopover(isPresented: $isOpen, arrowEdge: .bottom) {
        FilterPanel(model: model, sessions: sessions, names: names, only: facet)
      }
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

  enum Column { case facets, values }

  static func matches(_ text: String, _ query: String) -> Bool {
    let needle = query.trimmingCharacters(in: .whitespaces)
    return needle.isEmpty || text.localizedCaseInsensitiveContains(needle)
  }

  var facets: [SessionFacet] {
    SessionFacet.menuOrder.filter { Self.matches($0.label, query) && !$0.options(in: sessions, names: names).isEmpty }
  }

  var shown: SessionFacet? { only ?? open }

  func values(_ facet: SessionFacet) -> [String] {
    facet.options(in: sessions, names: names).filter { Self.matches(facet.valueLabel($0, names: names), valueQuery) }
  }

  var body: some View {
    HStack(alignment: .top, spacing: 0) {
      if only == nil {
        facetColumn.frame(width: Scale.panelWXs + 29)
      }
      if let facet = shown {
        if only == nil { Rectangle().fill(Token.menuSep).frame(width: 1) }
        valueColumn(facet).frame(minWidth: 240)
      }
    }
    .fixedSize()
    .background(Palette.menu)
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
        .onKeyPress(.downArrow) { move(&highlight, by: 1, count: facets.count) }
        .onKeyPress(.upArrow) { move(&highlight, by: -1, count: facets.count) }
        .onKeyPress(.return) { openHighlighted() }
        .onKeyPress(.rightArrow) { highlight >= 0 ? openHighlighted() : .ignored }
      VStack(spacing: 0) {
        ForEach(Array(facets.enumerated()), id: \.element) { i, facet in
          FilterRow(isHighlighted: i == highlight || open == facet, action: { openFacet(facet) }) {
            Image(web: facet.icon, size: Scale.iconLg).foregroundStyle(Palette.secondary)
            Text(facet.label)
            Spacer(minLength: Scale.sp16)
            Text(verbatim: "▶").font(.system(size: 6)).foregroundStyle(Palette.tertiary).padding(.trailing, Scale.sp2)
          }
          .onHover { if $0 { open = facet } }
        }
      }
      .padding(.vertical, Scale.sp6)
    }
  }

  func valueColumn(_ facet: SessionFacet) -> some View {
    let shownValues = values(facet)
    let picked = model.filter.selection[facet] ?? []
    return VStack(alignment: .leading, spacing: 0) {
      FilterSearchField(placeholder: "Filter…", label: "Filter \(facet.plural)", text: $valueQuery)
        .focused($focus, equals: .values)
        .onChange(of: valueQuery) { valueHighlight = -1 }
        .onKeyPress(.downArrow) { move(&valueHighlight, by: 1, count: shownValues.count) }
        .onKeyPress(.upArrow) { move(&valueHighlight, by: -1, count: shownValues.count) }
        .onKeyPress(.return) {
          let at = valueHighlight >= 0 ? valueHighlight : 0
          guard shownValues.indices.contains(at) else { return .ignored }
          model.filter.toggle(facet, shownValues[at])
          return .handled
        }
        .onKeyPress(.leftArrow) {
          guard only == nil else { return .ignored }
          focus = .facets
          return .handled
        }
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
          let isOn = picked.contains(value)
          let n = facet.count(value, in: sessions)
          FilterRow(isHighlighted: i == valueHighlight, action: { model.filter.toggle(facet, value) }) {
            FilterCheckbox(isOn: isOn)
            ValueGlyph(facet: facet, value: value, sessions: sessions)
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
      }
      .padding(.vertical, Scale.sp6)
    }
  }

  func move(_ index: inout Int, by step: Int, count: Int) -> KeyPress.Result {
    guard count > 0 else { return .ignored }
    index = index < 0 ? (step > 0 ? 0 : count - 1) : (index + step + count) % count
    return .handled
  }

  func openHighlighted() -> KeyPress.Result {
    let at = highlight >= 0 ? highlight : 0
    guard facets.indices.contains(at) else { return .ignored }
    openFacet(facets[at])
    return .handled
  }

  func openFacet(_ facet: SessionFacet) {
    open = facet
    valueQuery = ""
    valueHighlight = -1
    focus = .values
  }
}

/// The panel's search row (`.ui-pop-in`): a field across the top over a hairline.
struct FilterSearchField: View {
  let placeholder: String
  let label: String
  @Binding var text: String

  var body: some View {
    TextField(label, text: $text, prompt: Text(placeholder).foregroundStyle(Palette.secondary))
      .textFieldStyle(.plain)
      .font(.system(size: Scale.fsSmall))
      .foregroundStyle(Palette.title)
      .padding(.leading, Scale.sp14)
      .padding(.trailing, Scale.sp12)
      .frame(height: Scale.sp18 * 2)
      .overlay(alignment: .bottom) { Rectangle().fill(Token.menuSep).frame(height: 1) }
  }
}

/// A menu row (`.ui-menu-item`): 32pt, 6pt in from the panel, on `--menu-hover` while highlighted
/// or under the pointer.
struct FilterRow<Content: View>: View {
  let isHighlighted: Bool
  let action: () -> Void
  @ViewBuilder let content: Content
  @State var isHovered = false

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp8) { content }
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.body)
        .lineLimit(1)
        .padding(.horizontal, Scale.sp8)
        .frame(height: Scale.hCtlLg)
        .background(
          RoundedRectangle(cornerRadius: Scale.rControl).fill(isHighlighted || isHovered ? Palette.menuHover : Color.clear))
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .padding(.horizontal, Scale.sp6)
    .onHover { isHovered = $0 }
    .environment(\.filterRowIsLit, isHighlighted || isHovered)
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
    case .repository, .organization, .machine:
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
