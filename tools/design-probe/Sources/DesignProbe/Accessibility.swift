import AppKit
import ApplicationServices
import Darwin
import DesignProbeKit

enum ProbeError: Error, CustomStringConvertible {
  case message(String)

  var description: String {
    switch self {
    case .message(let m): return m
    }
  }
}

/// Reads and drives an app through the accessibility API.
struct AXApp {
  let pid: pid_t
  let app: AXUIElement

  init(pid: pid_t) {
    self.pid = pid
    app = AXUIElementCreateApplication(pid)
    AXUIElementSetMessagingTimeout(app, 3)
  }

  static func running(bundleId: String) -> MeasuredApp? { MeasuredApp.find(bundleId: bundleId) }

  func attr<T>(_ e: AXUIElement, _ name: String) -> T? {
    var v: CFTypeRef?
    guard AXUIElementCopyAttributeValue(e, name as CFString, &v) == .success else { return nil }
    return v as? T
  }

  func point(_ e: AXUIElement, _ name: String) -> CGPoint? {
    var v: CFTypeRef?
    guard AXUIElementCopyAttributeValue(e, name as CFString, &v) == .success, let v,
      CFGetTypeID(v) == AXValueGetTypeID()
    else { return nil }
    var p = CGPoint.zero
    return AXValueGetValue(v as! AXValue, .cgPoint, &p) ? p : nil
  }

  func size(_ e: AXUIElement, _ name: String) -> CGSize? {
    var v: CFTypeRef?
    guard AXUIElementCopyAttributeValue(e, name as CFString, &v) == .success, let v,
      CFGetTypeID(v) == AXValueGetTypeID()
    else { return nil }
    var s = CGSize.zero
    return AXValueGetValue(v as! AXValue, .cgSize, &s) ? s : nil
  }

  func frame(_ e: AXUIElement) -> CGRect? {
    guard let p = point(e, kAXPositionAttribute), let s = size(e, kAXSizeAttribute) else {
      return nil
    }
    return CGRect(origin: p, size: s)
  }

  /// The app's main window, falling back to its first standard window.
  func mainWindow() throws -> AXUIElement {
    if let w: AXUIElement = attr(app, kAXMainWindowAttribute) { return w }
    let windows: [AXUIElement] = attr(app, kAXWindowsAttribute) ?? []
    if let w = windows.first(where: { (attr($0, kAXSubroleAttribute) as String?) == kAXStandardWindowSubrole }) {
      return w
    }
    throw ProbeError.message(
      "no window found for pid \(pid); is Accessibility granted and is the app's window open?")
  }

  func setFrame(_ w: AXUIElement, _ r: Rect) throws {
    var p = CGPoint(x: r.x, y: r.y)
    var s = CGSize(width: r.width, height: r.height)
    let pv = AXValueCreate(.cgPoint, &p)!
    let sv = AXValueCreate(.cgSize, &s)!
    // Size, move, then size again: a window that would cross the screen edge clamps its size.
    _ = AXUIElementSetAttributeValue(w, kAXSizeAttribute as CFString, sv)
    _ = AXUIElementSetAttributeValue(w, kAXPositionAttribute as CFString, pv)
    let err = AXUIElementSetAttributeValue(w, kAXSizeAttribute as CFString, sv)
    if err != .success { throw ProbeError.message("could not resize the window: AXError \(err.rawValue)") }
  }

  /// The window's tree with frames made window-relative. Elements wholly outside the window, such
  /// as rows scrolled out of view, are dropped with their subtrees.
  func tree(of window: AXUIElement, maxNodes: Int = 20000) -> AXNode {
    let origin = frame(window)?.origin ?? .zero
    let bounds = frame(window) ?? .zero
    var budget = maxNodes
    func node(_ e: AXUIElement, depth: Int) -> AXNode? {
      budget -= 1
      guard budget > 0 else { return nil }
      let f = frame(e)
      if let f, depth > 0, !f.intersects(bounds), f.width > 0 { return nil }
      let kids: [AXUIElement] = depth < 60 ? (attr(e, kAXChildrenAttribute) ?? []) : []
      return AXNode(
        role: attr(e, kAXRoleAttribute) ?? "?",
        subrole: attr(e, kAXSubroleAttribute),
        identifier: attr(e, kAXIdentifierAttribute),
        title: nonEmpty(attr(e, kAXTitleAttribute)),
        label: nonEmpty(attr(e, kAXDescriptionAttribute)),
        frame: f.map {
          Rect(x: $0.minX - origin.x, y: $0.minY - origin.y, width: $0.width, height: $0.height)
        },
        children: kids.compactMap { node($0, depth: depth + 1) })
    }
    return node(window, depth: 0) ?? AXNode(role: "AXWindow")
  }

  private func nonEmpty(_ s: String?) -> String? {
    guard let s, !s.isEmpty else { return nil }
    return s
  }

  /// Every menu item with a key equivalent, in menu order.
  func shortcuts() -> [Shortcut] {
    guard let bar: AXUIElement = attr(app, kAXMenuBarAttribute) else { return [] }
    var out: [Shortcut] = []
    func walk(_ e: AXUIElement, _ path: [String]) {
      let kids: [AXUIElement] = attr(e, kAXChildrenAttribute) ?? []
      for k in kids {
        let role: String = attr(k, kAXRoleAttribute) ?? ""
        let title: String = attr(k, kAXTitleAttribute) ?? ""
        if role == kAXMenuItemRole as String, let ch: String = attr(k, kAXMenuItemCmdCharAttribute),
          !ch.isEmpty
        {
          let mods: Int = attr(k, kAXMenuItemCmdModifiersAttribute) ?? 0
          out.append(Shortcut(path: path + [title], keys: formatShortcut(char: ch, modifiers: mods)))
        } else if role == kAXMenuItemRole as String,
          let glyph: Int = attr(k, kAXMenuItemCmdGlyphAttribute), let name = glyphName(glyph)
        {
          let mods: Int = attr(k, kAXMenuItemCmdModifiersAttribute) ?? 0
          out.append(Shortcut(path: path + [title], keys: formatShortcut(char: name, modifiers: mods)))
        }
        let next = role == kAXMenuRole as String || title.isEmpty ? path : path + [title]
        // The Apple menu belongs to the system, not the app.
        if path.isEmpty && title == "Apple" { continue }
        walk(k, next)
      }
    }
    walk(bar, [])
    return out
  }

  /// Names for the menu glyphs that stand in for non-character keys.
  private func glyphName(_ g: Int) -> String? {
    switch g {
    case 0x02: return "⇥"
    case 0x04: return "↩"
    case 0x0B: return "↩"
    case 0x17: return "⌫"
    case 0x1B: return "⎋"
    case 0x1C: return "⌧"
    case 0x64: return "←"
    case 0x65: return "→"
    case 0x68: return "↑"
    case 0x6A: return "↓"
    case 0x09: return "Space"
    default: return nil
    }
  }

  /// Presses the menu item at `path`, e.g. `["View", "Today"]`.
  func pressMenu(_ path: [String]) throws {
    guard let bar: AXUIElement = attr(app, kAXMenuBarAttribute) else {
      throw ProbeError.message("the app has no menu bar")
    }
    var current = bar
    for (i, title) in path.enumerated() {
      let items: [AXUIElement] = attr(current, kAXChildrenAttribute) ?? []
      var found: AXUIElement?
      for it in items {
        if (attr(it, kAXTitleAttribute) as String?) == title {
          found = it
          break
        }
        // Menu bar items and submenu items hold their items inside an AXMenu child.
        for menu in (attr(it, kAXChildrenAttribute) as [AXUIElement]?) ?? [] {
          for sub in (attr(menu, kAXChildrenAttribute) as [AXUIElement]?) ?? []
          where (attr(sub, kAXTitleAttribute) as String?) == title {
            found = sub
          }
        }
        if found != nil { break }
      }
      guard let f = found else {
        throw ProbeError.message("menu item not found: \(path[0...i].joined(separator: " > "))")
      }
      current = f
    }
    let err = AXUIElementPerformAction(current, kAXPressAction as CFString)
    if err != .success {
      throw ProbeError.message("could not press \(path.joined(separator: " > ")): AXError \(err.rawValue)")
    }
  }
}

/// The measured app's process. A session outside the desktop's, such as a tmux server a daemon
/// started, sees few apps through NSRunningApplication even while Accessibility and Screen
/// Recording reach them, so the process is found by its executable's path when the list misses it.
struct MeasuredApp {
  let processIdentifier: pid_t
  let bundleURL: URL?

  static func find(bundleId: String) -> MeasuredApp? {
    if let r = NSRunningApplication.runningApplications(withBundleIdentifier: bundleId).first(where: { !$0.isTerminated }) {
      return MeasuredApp(processIdentifier: r.processIdentifier, bundleURL: r.bundleURL)
    }
    guard let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: bundleId),
      let executable = Bundle(url: url)?.executableURL?.resolvingSymlinksInPath().path
    else { return nil }
    let count = proc_listallpids(nil, 0)
    guard count > 0 else { return nil }
    var pids = [pid_t](repeating: 0, count: Int(count) * 2)
    let filled = proc_listallpids(&pids, Int32(pids.count * MemoryLayout<pid_t>.size))
    var path = [CChar](repeating: 0, count: 4 * Int(MAXPATHLEN))
    for pid in pids.prefix(Int(max(filled, 0))) where pid > 0 {
      guard proc_pidpath(pid, &path, UInt32(path.count)) > 0 else { continue }
      if String(cString: path) == executable { return MeasuredApp(processIdentifier: pid, bundleURL: url) }
    }
    return nil
  }

  /// Brings the app to the front, through AppKit when this session can see it, else Accessibility.
  func activate() {
    if let r = NSRunningApplication(processIdentifier: processIdentifier) {
      r.activate()
    } else {
      AXUIElementSetAttributeValue(
        AXUIElementCreateApplication(processIdentifier), kAXFrontmostAttribute as CFString, kCFBooleanTrue)
    }
  }
}
