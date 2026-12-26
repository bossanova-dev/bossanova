import AppKit
import Carbon.HIToolbox
import SwiftUI

/// Where a menu panel hangs from the view that opens it, as the web's Popover places `.ui-pop`.
public enum MenuPanelPlacement: Equatable, Sendable {
  /// Under the view, 6pt below, its leading or trailing edge in line with the view's; above it
  /// when the screen has no room below.
  case below(HorizontalEdge)
  /// Beside the menu holding the view, a row, its top level with the row's and 2pt over the
  /// menu's edge, on the other side when the screen has no room: a submenu (submenu.ts besideMenu).
  case beside

  static let gap: CGFloat = 6
  static let overlap: CGFloat = 2
  static let margin: CGFloat = 8

  /// The panel's frame in screen points, y up as AppKit counts them. `anchor` is the view that
  /// opens it, `menu` the window holding that view, and `screen` the visible screen, when the
  /// window is on one; the panel stays 8pt inside it.
  public func frame(size: CGSize, anchor: CGRect, menu: CGRect, screen: CGRect?) -> CGRect {
    var origin: CGPoint
    switch self {
    case .below(let edge):
      origin = CGPoint(x: edge == .leading ? anchor.minX : anchor.maxX - size.width, y: anchor.minY - Self.gap - size.height)
      if let screen, origin.y < screen.minY + Self.margin, anchor.maxY + Self.gap + size.height <= screen.maxY - Self.margin {
        origin.y = anchor.maxY + Self.gap
      }
    case .beside:
      origin = CGPoint(x: menu.maxX - Self.overlap, y: anchor.maxY - size.height)
      if let screen, origin.x + size.width > screen.maxX - Self.margin {
        origin.x = menu.minX - size.width + Self.overlap
      }
    }
    if let screen {
      // The leading and top edges win where the panel is larger than the screen.
      origin.x = max(screen.minX + Self.margin, min(origin.x, screen.maxX - Self.margin - size.width))
      origin.y = min(screen.maxY - Self.margin - size.height, max(origin.y, screen.minY + Self.margin))
    }
    return CGRect(origin: origin, size: size)
  }
}

extension View {
  /// Shows `content` in the app's menu panel while `isPresented`: an arrowless panel with rounded
  /// corners on `--menu`, hung from this view as a macOS menu hangs from its button. A click
  /// outside it, Escape, or the app going to the background closes it; a click on this view
  /// closes it without opening it again. Every dropdown in the app opens through this.
  public func menuPanel<Content: View>(
    isPresented: Binding<Bool>, placement: MenuPanelPlacement = .below(.leading), @ViewBuilder content: @escaping () -> Content
  ) -> some View {
    background(MenuPanelAnchor(isPresented: isPresented, placement: placement, content: content))
  }

  /// The menu panel's surface (`.ui-pop`): `--menu` inside a hairline of `--menu-border`, with the
  /// panel's 12pt corners. The window server draws the panel's shadow from its shape.
  public func menuSurface() -> some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rPanel, style: .continuous)
    return background(shape.fill(Palette.menu))
      .clipShape(shape)
      .overlay(shape.strokeBorder(Token.menuBorder, lineWidth: Scale.strokeHair))
  }
}

/// What a view inside a menu panel can ask of it: to close, to hear the keys nothing in the
/// panel took, which a menu's arrow keys move through its rows with, and to hear keys before a
/// search field in it does.
@MainActor
final class MenuPanelContext {
  let dismiss: () -> Void
  var onKey: ((NSEvent) -> Bool)?
  /// Offered every key first, a field's included: a field's editor keeps the arrows, Return and
  /// Space for itself, and SwiftUI's `onKeyPress` on the field never hears them.
  var onFieldKey: ((NSEvent) -> Bool)?

  init(dismiss: @escaping () -> Void) { self.dismiss = dismiss }
}

extension View {
  /// Hears the menu panel's keys before a search field in it does, so a menu moves through the
  /// rows its field narrows while the field keeps the typing. `handle` says whether it took the key.
  func menuPanelKeys(_ handle: @escaping (NSEvent) -> Bool) -> some View {
    background(MenuPanelKeys(handle: handle))
  }
}

/// Hands the panel the latest `handle`, which reads the view's state as it is now.
private struct MenuPanelKeys: NSViewRepresentable {
  let handle: (NSEvent) -> Bool

  final class Holder: NSView {
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
  }

  func makeNSView(context: Context) -> Holder { Holder() }

  func updateNSView(_ view: Holder, context: Context) { context.environment.menuPanel?.onFieldKey = handle }
}

extension EnvironmentValues {
  /// The menu panel around a view, if it is in one.
  @Entry var menuPanel: MenuPanelContext?
}

struct MenuPanelAnchor<Content: View>: NSViewRepresentable {
  @Binding var isPresented: Bool
  let placement: MenuPanelPlacement
  let content: () -> Content

  func makeCoordinator() -> MenuPanelPresenter { MenuPanelPresenter() }

  func makeNSView(context: Context) -> MenuPanelPresenter.Anchor { MenuPanelPresenter.Anchor(presenter: context.coordinator) }

  func updateNSView(_ view: MenuPanelPresenter.Anchor, context: Context) {
    let presenter = context.coordinator
    presenter.placement = placement
    presenter.isPresented = $isPresented
    if isPresented {
      presenter.show(MenuPanelRoot(content: content(), panel: presenter.context) { [weak presenter] in presenter?.contentSized($0) })
    } else {
      presenter.hide()
    }
  }

  static func dismantleNSView(_ view: MenuPanelPresenter.Anchor, coordinator: MenuPanelPresenter) { coordinator.hide() }
}

/// The panel's content on its surface, at its own size, which the panel follows.
struct MenuPanelRoot<Content: View>: View {
  let content: Content
  let panel: MenuPanelContext
  let sized: (CGSize) -> Void

  var body: some View {
    content
      .menuSurface()
      .fixedSize()
      .environment(\.menuPanel, panel)
      .onGeometryChange(for: CGSize.self, of: \.size) { size in sized(size) }
  }
}

/// Opens, places and closes one view's menu panel: a borderless child window of the view's
/// window, so it moves with it and draws over it.
@MainActor
final class MenuPanelPresenter {
  /// The view the panel hangs from, behind the view that opens it.
  final class Anchor: NSView {
    weak var presenter: MenuPanelPresenter?

    init(presenter: MenuPanelPresenter) {
      self.presenter = presenter
      super.init(frame: .zero)
      presenter.anchor = self
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      presenter?.anchorMoved()
    }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }
  }

  weak var anchor: NSView?
  var placement = MenuPanelPlacement.below(.leading)
  var isPresented: Binding<Bool> = .constant(false)
  private(set) var panel: MenuPanelWindow?
  private var host: NSHostingView<AnyView>?
  private var root: AnyView?
  private var contentSize: CGSize?
  private var monitors: [Any] = []
  private var observers: [NSObjectProtocol] = []
  private(set) lazy var context = MenuPanelContext { [weak self] in self?.close() }

  func show(_ content: some View) {
    root = AnyView(content)
    if let host {
      host.rootView = root!
      place()
    } else {
      open()
    }
  }

  /// The anchor joined or left a window: a panel asked for before it had one opens now, and one
  /// whose anchor left goes with it.
  func anchorMoved() {
    if anchor?.window == nil { tearDown() } else if panel == nil, root != nil { open() }
  }

  private func open() {
    guard let root, let parent = anchor?.window else { return }
    let panel = MenuPanelWindow()
    panel.appearance = parent.appearance
    panel.onCancel = { [weak self] in self?.close() }
    panel.onKey = { [weak self] event in self?.context.onKey?(event) ?? false }
    panel.onFieldKey = { [weak self] event in self?.context.onFieldKey?(event) ?? false }
    let host = NSHostingView(rootView: root)
    host.sizingOptions = []
    panel.contentView = host
    self.panel = panel
    self.host = host
    place()
    parent.addChildWindow(panel, ordered: .above)
    panel.makeKeyAndOrderFront(nil)
    startMonitoring()
  }

  /// The content's size changed, e.g. a filter opened its values or a search narrowed a list: the
  /// panel follows once the pass that changed it is over.
  func contentSized(_ size: CGSize) {
    contentSize = size
    Task { @MainActor [weak self] in self?.place() }
  }

  /// Sizes the panel to its content and hangs it where its placement puts it.
  func place() {
    guard let panel, let host, let anchor, let window = anchor.window else { return }
    let size = contentSize ?? host.fittingSize
    let anchorRect = window.convertToScreen(anchor.convert(anchor.bounds, to: nil))
    let frame = placement.frame(size: size, anchor: anchorRect, menu: window.frame, screen: window.screen?.visibleFrame)
    guard frame != panel.frame else { return }
    panel.setFrame(frame, display: true)
    panel.invalidateShadow()
  }

  /// Asks the owner to close the panel; it goes once the owner's state says so.
  func close() {
    isPresented.wrappedValue = false
    Task { @MainActor [weak self] in
      guard let self, !self.isPresented.wrappedValue else { return }
      self.hide()
    }
  }

  func hide() {
    root = nil
    tearDown()
  }

  private func tearDown() {
    stopMonitoring()
    guard let panel else { return }
    let wasKey = panel.isKeyWindow
    let parent = panel.parent
    self.panel = nil
    host = nil
    contentSize = nil
    // Dropping the content closes any panel it opened, a submenu, with it.
    panel.contentView = nil
    parent?.removeChildWindow(panel)
    panel.orderOut(nil)
    if wasKey, let parent, parent.isVisible { parent.makeKey() }
  }

  /// A press outside the panel and every panel it opened closes it. A press on the view that
  /// opened it closes it too and goes no further, so that view's own toggle does not open it
  /// again. Returns whether the press goes on to the window it fell in.
  func pointerDown(in window: NSWindow?, at point: CGPoint) -> Bool {
    guard let panel else { return true }
    var w = window
    while let candidate = w {
      if candidate === panel { return true }
      w = candidate.parent
    }
    let onAnchor = anchor.flatMap { a in a.window.map { $0.convertToScreen(a.convert(a.bounds, to: nil)).contains(point) } } ?? false
    close()
    return !onAnchor
  }

  private func startMonitoring() {
    let presses: NSEvent.EventTypeMask = [.leftMouseDown, .rightMouseDown, .otherMouseDown]
    if let local = NSEvent.addLocalMonitorForEvents(matching: presses, handler: { [weak self] event in
      guard let self else { return event }
      let point = event.window.map { $0.convertPoint(toScreen: event.locationInWindow) } ?? event.locationInWindow
      return self.pointerDown(in: event.window, at: point) ? event : nil
    }) {
      monitors.append(local)
    }
    if let global = NSEvent.addGlobalMonitorForEvents(matching: presses, handler: { [weak self] _ in
      MainActor.assumeIsolated { self?.close() }
    }) {
      monitors.append(global)
    }
    observers.append(
      NotificationCenter.default.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) {
        [weak self] _ in MainActor.assumeIsolated { self?.close() }
      })
  }

  private func stopMonitoring() {
    monitors.forEach(NSEvent.removeMonitor)
    monitors = []
    observers.forEach(NotificationCenter.default.removeObserver)
    observers = []
  }
}

/// The menu panel's window: borderless and clear, so its content's rounded surface is its shape
/// and shadow, and able to take the keyboard for a menu's search field and arrow keys.
final class MenuPanelWindow: NSPanel {
  var onCancel: () -> Void = {}
  var onKey: (NSEvent) -> Bool = { _ in false }
  var onFieldKey: (NSEvent) -> Bool = { _ in false }
  /// The panel a key press is being delivered to. Its content's presses also reach the bare-key
  /// handlers of the view that opened it, which judge them by what holds this panel's keyboard;
  /// that panel need not be the key window.
  private(set) static var delivering: MenuPanelWindow?

  init() {
    super.init(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
    isOpaque = false
    backgroundColor = .clear
    hasShadow = true
    isReleasedWhenClosed = false
    animationBehavior = .none
    collectionBehavior = [.transient, .ignoresCycle]
    setAccessibilityRole(.popover)
  }

  override var canBecomeKey: Bool { true }
  override var canBecomeMain: Bool { false }

  /// The panel's content hears each key before the field holding the keyboard does, and Escape
  /// it leaves closes the panel wherever the keyboard is in it, as the web's menus close; a field
  /// still composing input keeps every key, to finish or cancel that.
  override func sendEvent(_ event: NSEvent) {
    let outer = Self.delivering
    if event.type == .keyDown { Self.delivering = self }
    defer { Self.delivering = outer }
    if event.type == .keyDown, !((firstResponder as? NSTextView)?.hasMarkedText() ?? false) {
      if onFieldKey(event) { return }
      if event.keyCode == UInt16(kVK_Escape) {
        onCancel()
        return
      }
    }
    super.sendEvent(event)
  }

  override func cancelOperation(_ sender: Any?) { onCancel() }

  override func keyDown(with event: NSEvent) {
    if !onKey(event) { super.keyDown(with: event) }
  }
}
