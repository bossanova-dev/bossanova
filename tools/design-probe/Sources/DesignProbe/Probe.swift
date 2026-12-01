import AppKit
import ApplicationServices
import DesignProbeKit
import Foundation
@preconcurrency import ScreenCaptureKit

/// Runs a profile against its app and builds the spec.
@MainActor
final class Probe {
  let profile: Profile
  let scratch: URL
  let sheet: ContactSheet
  var report: [String] = []
  var app: AXApp!
  var running: MeasuredApp!

  init(profile: Profile, scratch: URL) {
    self.profile = profile
    self.scratch = scratch
    sheet = ContactSheet(dir: scratch.appendingPathComponent("sheet"))
  }

  func note(_ s: String) {
    report.append(s)
    FileHandle.standardError.write(Data("design-probe: \(s)\n".utf8))
  }

  // MARK: Lifecycle

  func launch() async throws {
    let id = profile.app.bundleId
    if AXApp.running(bundleId: id) == nil {
      guard let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: id) else {
        throw ProbeError.message("\(id) is not installed")
      }
      _ = try await NSWorkspace.shared.openApplication(at: url, configuration: .init())
      Input.pause(3)
    }
    guard let r = AXApp.running(bundleId: id) else { throw ProbeError.message("\(id) did not start") }
    running = r
    app = AXApp(pid: r.processIdentifier)
  }

  func activate() {
    running.activate()
    Input.pause(0.4)
  }

  func windowFrame() throws -> Rect {
    let w = try app.mainWindow()
    guard let f = app.frame(w) else { throw ProbeError.message("the main window has no frame") }
    return Rect(x: f.minX, y: f.minY, width: f.width, height: f.height)
  }

  func placeWindow() throws {
    try app.setFrame(try app.mainWindow(), profile.window)
    Input.pause(0.5)
  }

  /// Moves the pointer off the window so no hover state reaches a capture.
  func parkPointer() {
    Input.move(CGPoint(x: profile.window.x + profile.window.width + 40, y: profile.window.y + 20))
    Input.pause(0.2)
  }

  // MARK: Steps

  func elements() throws -> [String: [ClassifiedElement]] {
    Classifier.classify(app.tree(of: try app.mainWindow()), rules: profile.kinds)
  }

  func resolve(_ t: Target) throws -> CGPoint {
    let win = try windowFrame()
    if let kind = t.kind {
      let list = try elements()[kind] ?? []
      let i = t.index ?? 0
      guard i < list.count else {
        throw ProbeError.message("no \(kind) at index \(i): only \(list.count) on screen")
      }
      let f = list[i].frame
      let at = t.at ?? [0.5, 0.5]
      return CGPoint(x: win.x + f.x + f.width * at[0], y: win.y + f.y + f.height * at[1])
    }
    let p = t.point ?? [win.width / 2, win.height / 2]
    return CGPoint(x: win.x + p[0], y: win.y + p[1])
  }

  func perform(_ steps: [Step]?) throws {
    for step in steps ?? [] {
      switch step {
      case .key(let k):
        guard let chord = KeyChord.parse(k) else { throw ProbeError.message("unknown key: \(k)") }
        Input.key(chord)
      case .menu(let path): try app.pressMenu(path)
      case .click(let t): Input.click(try resolve(t))
      case .doubleClick(let t): Input.click(try resolve(t), count: 2)
      case .rightClick(let t): Input.rightClick(try resolve(t))
      case .drag(let from, let to): Input.drag(from: try resolve(from), to: try resolve(to))
      case .type(let s): Input.type(s)
      case .wait(let s): Input.pause(s)
      case .url(let s):
        guard URL(string: s) != nil else { throw ProbeError.message("bad URL: \(s)") }
        // open(1), not NSWorkspace: a session outside the desktop's, such as a daemon's tmux
        // server, reports the URL opened while the app never receives it.
        _ = try SystemState.run("/usr/bin/open", [s])
        Input.pause(1)
      case .script(let src): try SystemState.run("/usr/bin/osascript", ["-e", src])
      }
      Input.pause(0.15)
    }
  }

  // MARK: Measurement

  struct ViewCapture {
    var elements: [String: [ClassifiedElement]]
    var image: Raster
    var scale: Double
  }

  func capture() async throws -> ViewCapture {
    parkPointer()
    let els = try elements()
    let (img, scale) = try await Capture.still(pid: running.processIdentifier)
    return ViewCapture(elements: els, image: img, scale: scale)
  }

  func enter(_ viewId: String) throws {
    guard let v = profile.views.first(where: { $0.id == viewId }) else {
      throw ProbeError.message("unknown view \(viewId)")
    }
    try perform(v.enter)
    Input.pause(0.8)
  }

  func measure(appearances only: [String]?, motion: Bool) async throws -> Spec {
    try await launch()
    if SystemState.saved() != nil {
      throw ProbeError.message(
        "a previous run did not restore your settings; run `design-probe restore` first")
    }
    activate()
    let original = SystemState.current(window: try? windowFrame())
    try original.save()
    var restored = false
    let restore = { [self] in
      guard !restored else { return }
      restored = true
      try? original.apply()
      if let w = original.window, let win = try? app.mainWindow() { try? app.setFrame(win, w) }
      SystemState.clearSaved()
    }
    Signals.onInterrupt { restore() }
    defer { restore() }

    var spec = Spec(
      source: .init(
        bundleId: profile.app.bundleId,
        appVersion: running.bundleURL.flatMap { Bundle(url: $0)?.infoDictionary?["CFBundleShortVersionString"] as? String } ?? "?",
        osVersion: {
          let v = ProcessInfo.processInfo.operatingSystemVersion
          return "\(v.majorVersion).\(v.minorVersion)"
        }()),
      settings: .init(
        windowWidth: profile.window.width, windowHeight: profile.window.height,
        accent: profile.accent, reduceTransparency: true, scale: 0))

    activate()
    try perform(profile.fixture?.create)
    defer {
      activate()
      try? perform(profile.fixture?.remove)
    }

    let accent = SystemState.accents[profile.accent] ?? (4, nil)
    for (n, appearance) in profile.appearances.enumerated() where only?.contains(appearance) ?? true {
      try SystemState(
        dark: appearance == "dark", accent: accent.0, highlight: accent.1, reduceTransparency: true,
        window: nil
      ).apply()
      Input.pause(1.5)
      activate()
      try placeWindow()
      try perform(profile.prepare)
      var a = AppearanceSpec()
      for view in profile.views {
        try enter(view.id)
        let cap = try await capture()
        spec.settings.scale = cap.scale
        a.views[view.id] = cap.elements.mapValues(ElementStats.of)
        sheet.addView(title: "\(appearance) · \(view.id)", capture: cap)
        for role in profile.colors where role.view == view.id && role.before == nil {
          a.colors[role.role] = sampleColor(role, cap)
        }
        for role in profile.textRoles where role.view == view.id && role.before == nil {
          if let f = try matchFont(role, cap, appearance: appearance) { a.fonts[role.role] = f }
        }
        for role in profile.colors where role.view == view.id && role.before != nil {
          try perform(role.before)
          Input.pause(0.6)
          let c = try await capture()
          a.colors[role.role] = sampleColor(role, c)
          sheet.addView(title: "\(appearance) · \(view.id) · \(role.role)", capture: c)
          try enter(view.id)
        }
        for role in profile.textRoles where role.view == view.id && role.before != nil {
          try perform(role.before)
          Input.pause(0.6)
          let c = try await capture()
          if let f = try matchFont(role, c, appearance: appearance) { a.fonts[role.role] = f }
          try enter(view.id)
        }
      }
      for s in profile.surfaces ?? [] {
        do {
          if let m = try await measureSurface(s, appearance: appearance) { a.surfaces[s.id] = m }
        } catch {
          note("surface \(s.id) (\(appearance)): \(error)")
          try? perform(s.close)
        }
      }
      a.mergeViews()
      for (role, c) in a.colors.sorted(by: { $0.key < $1.key }) {
        sheet.addSwatch(appearance: appearance, role: role, hex: c.hex)
      }
      for (role, f) in a.fonts.sorted(by: { $0.key < $1.key }) {
        sheet.addFont(appearance: appearance, role: role, font: f)
      }
      spec.appearances[appearance] = a
      if n == 0 && motion {
        for i in profile.interactions {
          do {
            if let m = try await measureMotion(i) { spec.motion[i.id] = m }
          } catch {
            note("interaction \(i.id): \(error)")
          }
        }
      }
    }
    spec.shortcuts = app.shortcuts()
    spec.scripting = scripting()
    try sheet.write(report: report)
    return spec
  }

  // MARK: Colours and fonts

  func sampleColor(_ role: Profile.ColorRole, _ cap: ViewCapture) -> RoleColor? {
    let list = cap.elements[role.kind] ?? []
    let i = role.index ?? 0
    guard i < list.count else {
      note("colour \(role.role): no \(role.kind) at index \(i)")
      return nil
    }
    let inset = role.inset ?? 0
    let f = list[i].frame
    let r = Rect(x: f.x + inset, y: f.y + inset, width: f.width - 2 * inset, height: f.height - 2 * inset)
      .pixels(scale: cap.scale)
    guard let bg = ColorStats.mode(cap.image, in: r) else { return nil }
    switch role.sample {
    case "fill":
      return RoleColor(hex: bg.hex)
    case "ink":
      guard let line = try? OCR.mainLine(in: cap.image, rect: r),
        let ink = ColorStats.ink(cap.image, in: line.box, background: bg)
      else {
        note("colour \(role.role): no text found in \(role.kind)")
        return nil
      }
      return RoleColor(hex: ink.hex)
    case "rule":
      guard let rule = ColorStats.horizontalRules(cap.image, in: r, background: bg).first else {
        note("colour \(role.role): no line found in \(role.kind)")
        return nil
      }
      return RoleColor(hex: rule.color.hex, thickness: Spec.round(Double(rule.thickness) / cap.scale))
    default:
      note("colour \(role.role): unknown sample \(role.sample)")
      return nil
    }
  }

  func matchFont(_ role: Profile.TextRole, _ cap: ViewCapture, appearance: String) throws -> FontSpec? {
    let list = cap.elements[role.kind] ?? []
    var matches: [FontMatch] = []
    for el in list.prefix(role.samples ?? 5) {
      let r = el.frame.pixels(scale: cap.scale)
      guard let line = try OCR.mainLine(in: cap.image, rect: r) else { continue }
      let pad = Int(cap.scale * 2)
      let box = PixelRect(
        x: line.box.x - pad, y: line.box.y - pad, width: line.box.width + 2 * pad,
        height: line.box.height + 2 * pad
      ).clamped(width: cap.image.width, height: cap.image.height)
      let crop = cap.image.crop(box)
      let whole = PixelRect(x: 0, y: 0, width: crop.width, height: crop.height)
      guard let bg = ColorStats.mode(crop, in: whole), let ink = ColorStats.ink(crop, in: whole, background: bg)
      else { continue }
      let mask = InkMask.from(crop, background: bg, ink: ink)
      if let m = FontMatcher.match(text: line.text, target: mask, scale: cap.scale) {
        matches.append(m)
        sheet.addFontSample(
          appearance: appearance, role: role.role, crop: crop, match: m, text: line.text)
      }
    }
    guard let best = FontMatcher.vote(matches) else {
      note("font \(role.role) (\(appearance)): no match from \(list.count) \(role.kind)")
      return nil
    }
    return best.spec
  }

  // MARK: Surfaces

  func axChildren(_ e: AXUIElement) -> [AXUIElement] {
    app.attr(e, kAXChildrenAttribute) ?? []
  }

  /// Windows, sheets, popovers and menus the app shows, found from the app and its windows.
  func overlays() -> [AXUIElement] {
    let roles: Set<String> = ["AXWindow", "AXSheet", "AXPopover", "AXMenu", "AXDialog"]
    var out: [AXUIElement] = []
    for top in axChildren(app.app) {
      let role: String = app.attr(top, kAXRoleAttribute) ?? ""
      if roles.contains(role) { out.append(top) }
      if role == "AXWindow" {
        for c in axChildren(top) where roles.contains(app.attr(c, kAXRoleAttribute) ?? "") {
          out.append(c)
        }
      }
    }
    return out
  }

  func measureSurface(_ s: Profile.Surface, appearance: String) async throws -> SurfaceSpec? {
    try enter(s.view)
    parkPointer()
    let before = overlays()
    let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
    let windowsBefore = Set(content.windows.map(\.windowID))
    try perform(s.open)
    Input.pause(0.8)
    let after = overlays()
    guard let el = after.first(where: { a in !before.contains { CFEqual($0, a) } }) else {
      note("surface \(s.id) (\(appearance)): nothing new opened")
      try perform(s.close)
      return nil
    }
    let role: String = app.attr(el, kAXRoleAttribute) ?? "AXWindow"
    let subrole: String? = app.attr(el, kAXSubroleAttribute)
    let type: String
    switch role {
    case "AXSheet": type = "sheet"
    case "AXPopover": type = "popover"
    case "AXMenu": type = "menu"
    default: type = subrole == "AXDialog" ? "dialog" : "window"
    }
    let tree = app.tree(of: el)
    let size = tree.frame ?? Rect(x: 0, y: 0, width: 0, height: 0)
    let stats = Classifier.classify(tree, rules: profile.kinds).mapValues(ElementStats.of)

    var radius: Double?
    var background: String?
    let now = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
    let fresh = now.windows.filter {
      $0.owningApplication?.processID == running.processIdentifier && !windowsBefore.contains($0.windowID)
        && $0.frame.width > 20
    }
    if let w = fresh.max(by: { $0.frame.width * $0.frame.height < $1.frame.width * $1.frame.height }) {
      let filter = SCContentFilter(desktopIndependentWindow: w)
      let scale = Double(filter.pointPixelScale)
      let cg = try await SCScreenshotManager.captureImage(
        contentFilter: filter, configuration: Capture.configuration(w, scale: scale))
      if let img = Raster(cgImage: cg) {
        radius = img.cornerRadius().map { Spec.round($0 / scale) }
        let inner = PixelRect(x: img.width / 4, y: img.height / 4, width: img.width / 2, height: img.height / 2)
        background = ColorStats.mode(img, in: inner)?.hex
        sheet.addSurface(title: "\(appearance) · \(s.id) (\(type))", image: img)
      }
    } else {
      note("surface \(s.id) (\(appearance)): opened as \(role) but no separate window to capture")
    }
    try perform(s.close)
    Input.pause(0.4)
    return SurfaceSpec(
      type: type, width: Spec.round(size.width), height: Spec.round(size.height), cornerRadius: radius,
      background: background, elements: stats)
  }

  // MARK: Motion

  func measureMotion(_ i: Profile.Interaction) async throws -> MotionSpec? {
    try enter(i.view)
    try perform(i.setup)
    Input.pause(0.5)
    var trials: [MotionAnalysis] = []
    var intervals: [Double] = []
    let factor = 4
    for n in 0..<(i.trials ?? 5) {
      let rec = Recorder(factor: factor)
      try await rec.start(pid: running.processIdentifier)
      Input.pause(0.4)
      let t = Recorder.now()
      try perform(i.action)
      Input.pause(i.record ?? 1.2)
      let frames = try await rec.stop()
      try perform(i.undo)
      Input.pause(0.6)
      guard frames.count >= 3 else {
        note("interaction \(i.id) trial \(n): \(frames.count) frames, nothing moved")
        continue
      }
      let scale = Double(frames[0].thumb.width) / profile.window.width
      let region = i.region.map {
        PixelRect(
          x: Int($0.x * scale), y: Int($0.y * scale), width: Int($0.width * scale),
          height: Int($0.height * scale))
      }
      let timed = frames.map { f in
        TimedFrame(time: f.time, frame: region.map { f.luma.crop($0) } ?? f.luma)
      }
      guard let m = Motion.analyse(timed, method: i.progress ?? .pixels, actionTime: t) else {
        note("interaction \(i.id) trial \(n): no visible change")
        continue
      }
      trials.append(m)
      let moving = frames.filter { $0.time >= t }.map(\.time)
      intervals.append(contentsOf: zip(moving, moving.dropFirst()).map { $1 - $0 }.filter { $0 > 0.002 })
      if n == 0 { sheet.addMotion(id: i.id, frames: frames, analysis: m, actionTime: t) }
    }
    guard !trials.isEmpty else { return nil }
    let sorted = intervals.sorted()
    let measured = sorted.isEmpty ? 1.0 / 60 : sorted[sorted.count / 2]
    return Motion.summarise(trials, frameInterval: standardFrameInterval(measured: measured))
  }

  // MARK: Scripting dictionary

  func scripting() -> Scripting? {
    guard let rel = profile.sdef, let bundle = running.bundleURL else { return nil }
    let url = bundle.appendingPathComponent(rel)
    guard let doc = try? XMLDocument(contentsOf: url, options: []) else { return nil }
    func names(_ xpath: String) -> [String] {
      let nodes = (try? doc.nodes(forXPath: xpath)) ?? []
      return Array(Set(nodes.compactMap { ($0 as? XMLElement)?.attribute(forName: "name")?.stringValue })).sorted()
    }
    return Scripting(commands: names("//command"), classes: names("//class"))
  }
}

/// Runs a handler on SIGINT or SIGTERM, then exits, so an interrupted run still restores the
/// user's settings.
enum Signals {
  nonisolated(unsafe) static var sources: [DispatchSourceSignal] = []

  static func onInterrupt(_ handler: @escaping @MainActor () -> Void) {
    for sig in [SIGINT, SIGTERM] {
      signal(sig, SIG_IGN)
      let s = DispatchSource.makeSignalSource(signal: sig, queue: .main)
      s.setEventHandler {
        MainActor.assumeIsolated { handler() }
        exit(130)
      }
      s.resume()
      sources.append(s)
    }
  }
}
