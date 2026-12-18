import AppKit
import Carbon.HIToolbox
import SwiftUI

/// When a menu's submenu opens and closes under the pointer, as a value the menu drives with the
/// time each move happens at.
///
/// A pointer resting on a row with a submenu opens it after `openDelay`, so one crossing the row on
/// its way elsewhere opens nothing. A pointer on another row closes the open submenu after
/// `closeDelay`, so one crossing rows on its way into the submenu does not shut it; reaching the
/// submenu keeps it. A click or Return opens a row's submenu at once.
struct SubmenuHover: Equatable {
  /// The web opens a submenu on the first hover; the Mac waits for the pointer to rest, as its
  /// own menus do, so scrolling or sweeping past Labels… does not throw its picker open.
  static let openDelay: Duration = .milliseconds(250)
  /// The web's HOVER_SWITCH_MS (shared/ui/submenu.ts).
  static let closeDelay: Duration = .milliseconds(150)

  struct Change: Equatable {
    let open: String?
    let at: ContinuousClock.Instant
  }

  /// The submenu showing, by its row's key.
  private(set) var open: String?
  /// What happens if the pointer stays where it is, and when.
  private(set) var pending: Change?

  /// The pointer came onto a row, or left one with a submenu: `key` is the submenu of the row it is
  /// on now, nil for a row without one or for none.
  mutating func pointer(on key: String?, at now: ContinuousClock.Instant) {
    if key == open {
      pending = nil
    } else if let key {
      pending = Change(open: key, at: now + Self.openDelay)
    } else {
      pending = open == nil ? nil : Change(open: nil, at: now + Self.closeDelay)
    }
  }

  /// The pointer reached the open submenu: it stays open.
  mutating func pointerInSubmenu() {
    if pending?.open == nil { pending = nil }
  }

  /// A click or the keyboard opens `key`'s submenu now.
  mutating func choose(_ key: String) {
    open = key
    pending = nil
  }

  mutating func close() {
    open = nil
    pending = nil
  }

  /// Makes the pending change once its time has come.
  mutating func advance(to now: ContinuousClock.Instant) {
    guard let change = pending, now >= change.at else { return }
    open = change.open
    pending = nil
  }
}

/// Runs a menu's `SubmenuHover` on the clock.
@MainActor @Observable
final class SubmenuHoverDriver {
  private(set) var state = SubmenuHover()
  @ObservationIgnored private var timer: Task<Void, Never>?

  var open: String? { state.open }

  func pointer(on key: String?) {
    state.pointer(on: key, at: .now)
    schedule()
  }

  func pointerInSubmenu() {
    state.pointerInSubmenu()
    schedule()
  }

  func choose(_ key: String) {
    state.choose(key)
    schedule()
  }

  /// Closes `key`'s submenu, if it is the one open.
  func close(_ key: String) {
    guard state.open == key else { return }
    state.close()
    schedule()
  }

  func isOpen(_ key: String) -> Binding<Bool> {
    Binding(get: { self.open == key }, set: { if $0 { self.choose(key) } else { self.close(key) } })
  }

  private func schedule() {
    timer?.cancel()
    guard let at = state.pending?.at else { return }
    timer = Task { [weak self] in
      try? await Task.sleep(until: at, clock: .continuous)
      guard !Task.isCancelled else { return }
      self?.state.advance(to: .now)
    }
  }
}

/// A menu's keyboard: ↑ and ↓ move the highlight through its enabled rows, Return or Space chooses
/// the highlighted one. The pointer moves the same highlight, as in a macOS menu.
@MainActor @Observable
final class MenuKeyboard {
  struct Choice: Equatable {
    let id: UUID
    let count: Int
  }

  var highlighted: UUID?
  /// The row the keyboard chose last; the count makes choosing it again a change.
  private(set) var chosen: Choice?
  @ObservationIgnored var rows: [MenuRowSlot] = []

  func handle(_ event: NSEvent) -> Bool {
    switch Int(event.keyCode) {
    case kVK_DownArrow: return move(1)
    case kVK_UpArrow: return move(-1)
    case kVK_Return, kVK_ANSI_KeypadEnter, kVK_Space:
      guard let id = highlighted else { return false }
      chosen = Choice(id: id, count: (chosen?.count ?? 0) + 1)
      return true
    default: return false
    }
  }

  func move(_ step: Int) -> Bool {
    let enabled = rows.filter(\.isEnabled).map(\.id)
    guard !enabled.isEmpty else { return false }
    if let at = highlighted.flatMap(enabled.firstIndex) {
      highlighted = enabled[(at + step + enabled.count) % enabled.count]
    } else {
      highlighted = step > 0 ? enabled.first : enabled.last
    }
    return true
  }
}

/// A row's place in its menu, for the keyboard, in the order the rows are drawn.
struct MenuRowSlot: Equatable, Sendable {
  let id: UUID
  let isEnabled: Bool
}

struct MenuRowSlotsKey: PreferenceKey {
  static let defaultValue: [MenuRowSlot] = []
  static func reduce(value: inout [MenuRowSlot], nextValue: () -> [MenuRowSlot]) { value += nextValue() }
}

extension EnvironmentValues {
  /// The submenus of the menu around a view.
  @Entry var submenus: SubmenuHoverDriver?
}

/// A menu row's frame (`.ui-menu-item`): 32pt, 6pt in from the panel, on `--menu-hover` while the
/// pointer or the keyboard is on it, the highlight running under the whole row. Every row in every
/// menu panel is drawn in one. `content` draws the row given whether it is lit, and a way to run it.
struct MenuItemFrame<Content: View>: View {
  /// The submenu this row opens, by key, which the menu's submenus open and close.
  var submenu: String?
  var isEnabled = true
  /// Lit whatever the pointer does: a row the panel's own keys moved to, or an open submenu's.
  var isHighlighted = false
  /// Ringed as a highlighted session card is: the row the panel's own keys moved to.
  var isKeyed = false
  var action: () -> Void = {}
  @ViewBuilder let content: (_ isLit: Bool, _ run: @escaping () -> Void) -> Content
  @State var id = UUID()
  @State var isHovered = false
  @Environment(MenuKeyboard.self) var keyboard: MenuKeyboard?
  @Environment(\.submenus) var submenus

  var isLit: Bool {
    guard isEnabled else { return false }
    if isHighlighted || (submenu != nil && submenus?.open == submenu) { return true }
    return keyboard.map { $0.highlighted == id } ?? isHovered
  }

  func run() {
    guard isEnabled else { return }
    if let submenu { submenus?.choose(submenu) } else { action() }
  }

  var body: some View {
    content(isLit, run)
      .font(.system(size: Scale.fsSmall))
      .lineLimit(1)
      .frame(height: Scale.hCtlLg)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isLit || isKeyed ? Palette.menuHover : Color.clear))
      .overlay { if isKeyed { RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Palette.focusRing, lineWidth: 1) } }
      .padding(.horizontal, Scale.sp6)
      .onHover { on in
        isHovered = on
        if on {
          keyboard?.highlighted = id
        } else if keyboard?.highlighted == id {
          keyboard?.highlighted = nil
        }
        // Leaving a plain row says nothing: the pointer is on the next row, which says where.
        if on || submenu != nil { submenus?.pointer(on: on ? submenu : nil) }
      }
      .preference(key: MenuRowSlotsKey.self, value: [MenuRowSlot(id: id, isEnabled: isEnabled)])
      .onChange(of: keyboard?.chosen) { _, chosen in if chosen?.id == id { run() } }
  }
}

/// A row's insides: 8pt in from its highlight, the whole row clickable.
struct MenuItemLabel<Content: View>: View {
  let run: () -> Void
  @ViewBuilder let content: Content

  var body: some View {
    Button(action: run) {
      HStack(spacing: Scale.sp8) { content }
        .padding(.horizontal, Scale.sp8)
        .frame(maxHeight: .infinity)
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
  }
}

/// A menu's rows in a panel (`.ui-menu`): 6pt above and below, at least the web's 175pt wide,
/// a `Button` as a row that runs and closes the menu, a `Toggle` as a row ticked while on, and
/// the menu's keys and submenus.
struct MenuList<Content: View>: View {
  var minWidth: CGFloat = 175
  /// A fixed width, as ⋯ has.
  var width: CGFloat?
  @ViewBuilder let content: Content
  @State var keyboard = MenuKeyboard()
  @State var submenus = SubmenuHoverDriver()
  @Environment(\.menuPanel) var panel

  var body: some View {
    VStack(alignment: .leading, spacing: 0) { content }
      .padding(.vertical, Scale.sp6)
      .frame(minWidth: width ?? minWidth, maxWidth: width, alignment: .leading)
      .buttonStyle(MenuItemButtonStyle())
      .toggleStyle(MenuToggleStyle())
      .environment(keyboard)
      .environment(\.submenus, submenus)
      .onPreferenceChange(MenuRowSlotsKey.self) { rows in MainActor.assumeIsolated { keyboard.rows = rows } }
      .onAppear { panel?.onKey = { [keyboard] in keyboard.handle($0) } }
  }
}

/// A `Button` in a menu: its label, an icon in `--text-3` before the words, red for a destructive
/// one; choosing it runs it and closes the menu.
struct MenuItemButtonStyle: PrimitiveButtonStyle {
  func makeBody(configuration: Configuration) -> some View { MenuButtonRow(configuration: configuration) }
}

struct MenuButtonRow: View {
  let configuration: PrimitiveButtonStyleConfiguration
  @Environment(\.isEnabled) var isEnabled
  @Environment(\.menuPanel) var panel

  var isDanger: Bool { configuration.role == .destructive }

  var body: some View {
    MenuItemFrame(isEnabled: isEnabled, action: run) { isLit, run in
      MenuItemLabel(run: run) {
        configuration.label.labelStyle(MenuLabelStyle(isDanger: isDanger))
        Spacer(minLength: Scale.sp16)
      }
      .foregroundStyle(isDanger ? Token.red : isLit ? Token.text : Palette.body)
    }
    .opacity(isEnabled ? 1 : 0.55)
  }

  func run() {
    configuration.trigger()
    panel?.dismiss()
  }
}

/// A menu row's icon and words (`.ui-menu-item .ui-icon`).
struct MenuLabelStyle: LabelStyle {
  var isDanger = false

  func makeBody(configuration: Configuration) -> some View {
    HStack(spacing: Scale.sp8) {
      configuration.icon.foregroundStyle(isDanger ? Token.red : Palette.secondary)
      configuration.title
    }
  }
}

/// A `Toggle` in a menu: a row ticked while on, which stays open so several can be ticked, as
/// the filter and label pickers do.
struct MenuToggleStyle: ToggleStyle {
  func makeBody(configuration: Configuration) -> some View {
    MenuCheckRow(isOn: configuration.isOn, closes: false, action: { configuration.isOn.toggle() }) { configuration.label }
  }
}

/// A choice in a menu, ticked while it is the current one, as the composer's pickers tick theirs.
/// Choosing one closes the menu unless `closes` is false.
struct MenuCheckRow<Label: View>: View {
  let isOn: Bool
  var closes = true
  let action: () -> Void
  @ViewBuilder let label: Label
  @Environment(\.menuPanel) var panel
  @Environment(\.isEnabled) var isEnabled

  init(isOn: Bool, closes: Bool = true, action: @escaping () -> Void, @ViewBuilder label: () -> Label) {
    self.isOn = isOn
    self.closes = closes
    self.action = action
    self.label = label()
  }

  var body: some View {
    MenuItemFrame(isEnabled: isEnabled, action: choose) { isLit, run in
      MenuItemLabel(run: run) {
        label.labelStyle(MenuLabelStyle())
        Spacer(minLength: Scale.sp16)
        Image(web: .check, size: Scale.iconMd).opacity(isOn ? 1 : 0)
      }
      .foregroundStyle(isLit ? Token.text : Palette.body)
    }
    .opacity(isEnabled ? 1 : 0.55)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }

  func choose() {
    action()
    if closes { panel?.dismiss() }
  }
}

extension MenuCheckRow where Label == Text {
  init(_ title: String, isOn: Bool, closes: Bool = true, action: @escaping () -> Void) {
    self.init(isOn: isOn, closes: closes, action: action) { Text(title) }
  }
}

/// A row that opens a submenu beside the menu (`submenu.ts`): under a resting pointer, on a click
/// or on Return, its row lit while the submenu shows.
struct SubmenuRow<Flyout: View>: View {
  let key: String
  let title: String
  var icon: WebIconName?
  @ViewBuilder let flyout: () -> Flyout
  @Environment(\.submenus) var submenus

  var body: some View {
    MenuItemFrame(submenu: key) { isLit, run in
      MenuItemLabel(run: run) {
        if let icon { Image(web: icon, size: Scale.iconLg).foregroundStyle(Palette.secondary) }
        Text(title)
        Spacer(minLength: Scale.sp16)
        Text(verbatim: "▶").font(.system(size: 6)).foregroundStyle(Palette.tertiary).padding(.trailing, Scale.sp2)
      }
      .foregroundStyle(isLit ? Token.text : Palette.body)
    }
    .submenu(key, content: flyout)
  }
}

extension View {
  /// Hangs `key`'s submenu beside the menu holding this row, while the menu's submenus have it
  /// open. The pointer reaching it keeps it open.
  func submenu<Flyout: View>(_ key: String, @ViewBuilder content: @escaping () -> Flyout) -> some View {
    modifier(SubmenuPanel(key: key, flyout: content))
  }
}

struct SubmenuPanel<Flyout: View>: ViewModifier {
  let key: String
  let flyout: () -> Flyout
  @Environment(\.submenus) var submenus

  func body(content: Content) -> some View {
    content.menuPanel(isPresented: submenus?.isOpen(key) ?? .constant(false), placement: .beside) {
      flyout().onHover { if $0 { submenus?.pointerInSubmenu() } }
    }
  }
}

/// `.ui-menu-sep`: a line across the whole menu in the menu's separator colour.
struct MenuSeparator: View {
  var body: some View {
    Rectangle().fill(Token.menuSep).frame(height: 1).padding(.top, Scale.sp6).padding(.bottom, Scale.sp5)
  }
}

/// A quiet title over a menu's group of rows.
struct MenuSectionTitle: View {
  let title: String

  init(_ title: String) { self.title = title }

  var body: some View {
    Text(title)
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.secondary)
      .lineLimit(1)
      .padding(.horizontal, Scale.sp14)
      .padding(.top, Scale.sp6)
      .padding(.bottom, Scale.sp2)
  }
}

/// A button that opens a menu of rows under it in the app's menu panel, in place of a native
/// `Menu`: `items` are `Button`s, `Toggle`s, `MenuCheckRow`s, `SubmenuRow`s, `MenuSeparator`s and
/// `MenuSectionTitle`s. The caller styles the button.
struct DropdownMenu<Label: View, Items: View>: View {
  var edge: HorizontalEdge = .leading
  var minWidth: CGFloat = 175
  @ViewBuilder let items: () -> Items
  @ViewBuilder let label: () -> Label
  @State var isShown = false

  var body: some View {
    Button { isShown.toggle() } label: { label() }
      .menuPanel(isPresented: $isShown, placement: .below(edge)) { MenuList(minWidth: minWidth) { items() } }
  }
}
