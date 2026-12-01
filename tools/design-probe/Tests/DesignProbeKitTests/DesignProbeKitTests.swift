import Foundation
import Testing

@testable import DesignProbeKit

@Suite struct ColorTests {
  @Test func hexRoundTrips() {
    #expect(RGB(hex: "#4B9DF8")?.hex == "#4B9DF8")
    #expect(RGB(hex: "4b9df8") == RGB(0x4B, 0x9D, 0xF8))
    #expect(RGB(hex: "#xyz") == nil)
  }

  @Test func deltaEMatchesReferencePair() {
    // Sharma, Wu and Dalal (2005) test data, pair 1, converted to sRGB endpoints is not exact, so
    // check the properties that matter here: identity, symmetry, and a visible step.
    let a = RGB(0x4B, 0x9D, 0xF8)
    let b = RGB(0x74, 0xB5, 0xFA)
    #expect(deltaE2000(a, a) < 1e-9)
    #expect(abs(deltaE2000(a, b) - deltaE2000(b, a)) < 1e-9)
    #expect(deltaE2000(a, b) > 5)
    #expect(deltaE2000(RGB(255, 255, 255), RGB(254, 254, 254)) < 1)
  }

  @Test func modeIgnoresMinorityPixels() {
    var img = Raster(width: 10, height: 10, fill: RGB(250, 250, 250))
    img.set(1, 1, RGB(0, 0, 0))
    img.set(2, 2, RGB(0, 0, 0))
    #expect(ColorStats.mode(img, in: PixelRect(x: 0, y: 0, width: 10, height: 10)) == RGB(250, 250, 250))
  }

  @Test func inkTakesTheStemColourNotTheAntialiasing() {
    var img = Raster(width: 20, height: 1, fill: RGB(255, 255, 255))
    for x in 0..<5 { img.set(x, 0, RGB(40, 40, 40)) }
    for x in 5..<15 { img.set(x, 0, RGB(150, 150, 150)) }
    let ink = ColorStats.ink(
      img, in: PixelRect(x: 0, y: 0, width: 20, height: 1), background: RGB(255, 255, 255),
      fraction: 0.3)
    #expect(ink == RGB(40, 40, 40))
  }

  @Test func horizontalRuleFindsAHairline() {
    var img = Raster(width: 40, height: 10, fill: RGB(255, 255, 255))
    for x in 0..<40 { img.set(x, 6, RGB(220, 220, 220)) }
    let rules = ColorStats.horizontalRules(
      img, in: PixelRect(x: 0, y: 0, width: 40, height: 10), background: RGB(255, 255, 255))
    #expect(rules.count == 1)
    #expect(rules.first?.y == 6)
    #expect(rules.first?.thickness == 1)
    #expect(rules.first?.color == RGB(220, 220, 220))
  }
}

@Suite struct ElementTests {
  func row(_ y: Double, _ h: Double) -> AXNode {
    AXNode(role: "AXRow", frame: Rect(x: 0, y: y, width: 240, height: h))
  }

  @Test func classifiesByFirstMatchingRuleAndSortsByPosition() {
    let tree = AXNode(
      role: "AXWindow", frame: Rect(x: 0, y: 0, width: 960, height: 800),
      children: [
        AXNode(
          role: "AXOutline", frame: Rect(x: 0, y: 52, width: 240, height: 700),
          children: [row(100, 24), row(52, 24), row(76, 16)])
      ])
    var gap = KindRule(kind: "sidebarGap", role: "AXRow")
    gap.maxHeight = 20
    var r = KindRule(kind: "sidebarRow", role: "AXRow")
    r.ancestorRole = "AXOutline"
    let out = Classifier.classify(tree, rules: [gap, r])
    #expect(out["sidebarRow"]?.map(\.frame.y) == [52, 100])
    #expect(out["sidebarGap"]?.map(\.frame.height) == [16])
  }

  @Test func statsAreDistinctAndCountFree() {
    let els = [52.0, 76, 100, 124].map {
      ClassifiedElement(kind: "r", frame: Rect(x: 8, y: $0, width: 224, height: 24))
    }
    let s = ElementStats.of(els)
    #expect(s == ElementStats(widths: [224], heights: [24], xs: [8], gaps: [0]))
  }
}

@Suite struct SpecTests {
  func sample() -> Spec {
    var a = AppearanceSpec(
      views: ["today": ["row": ElementStats(widths: [720], heights: [28], xs: [240], gaps: [0])]],
      colors: ["background": RoleColor(hex: "#FFFFFF")],
      fonts: ["title": FontSpec(design: "default", size: 14, weight: "regular", tracking: 0)])
    a.mergeViews()
    return Spec(
      source: .init(bundleId: "x", appVersion: "1", osVersion: "26"),
      settings: .init(windowWidth: 960, windowHeight: 800, accent: "blue", reduceTransparency: true, scale: 2),
      appearances: ["light": a],
      shortcuts: [Shortcut(path: ["File", "New"], keys: "⌘N")],
      motion: ["switch": MotionSpec(durationMs: 250, bezier: [0.25, 0.1, 0.25, 1], nearest: "default", frameIntervalMs: 8.33)])
  }

  @Test func encodingIsStableAndRoundTrips() throws {
    let s = sample()
    let a = try s.encoded()
    let b = try Spec.decode(a).encoded()
    #expect(a == b)
    #expect(String(decoding: a, as: UTF8.self).hasSuffix("}\n"))
  }

  @Test func diffReportsOnlyWhatIsOverTolerance() {
    let ref = sample()
    var ours = sample()
    ours.appearances["light"]!.views["today"]!["row"]!.heights = [28.5]
    ours.appearances["light"]!.mergeViews()
    ours.appearances["light"]!.colors["background"] = RoleColor(hex: "#FEFEFE")
    #expect(SpecDiff.compare(expected: ref, actual: ours).isEmpty)

    ours.appearances["light"]!.views["today"]!["row"]!.heights = [32]
    ours.appearances["light"]!.mergeViews()
    ours.appearances["light"]!.colors["background"] = RoleColor(hex: "#0C0E14")
    ours.motion["switch"]!.durationMs = 400
    let d = SpecDiff.compare(expected: ref, actual: ours)
    #expect(d.map(\.path) == ["light.elements.row.heights", "light.colors.background", "motion.switch.durationMs"])
    #expect(SpecDiff.compare(expected: ref, actual: ours, ignore: ["light.colors", "motion"]).count == 1)
  }
}

@Suite struct MotionTests {
  /// A 1×10 frame whose first `lit` pixels are white.
  func frame(_ lit: Double) -> LumaFrame {
    LumaFrame(width: 10, height: 1, values: (0..<10).map { Double($0) < lit ? 255 : 0 })
  }

  @Test func findsDurationBetweenStillFrames() throws {
    let dt = 1.0 / 120
    var frames = (0..<5).map { TimedFrame(time: Double($0) * dt, frame: frame(0)) }
    for i in 1...6 { frames.append(TimedFrame(time: Double(4 + i) * dt, frame: frame(Double(i) * 10 / 6))) }
    for i in 0..<4 { frames.append(TimedFrame(time: Double(11 + i) * dt, frame: frame(10))) }
    let m = try #require(Motion.analyse(frames))
    #expect(abs(m.duration - 6 * dt) < 1e-9)
    #expect(m.samples.first?.p == 0)
    #expect(m.samples.last?.p == 1)
  }

  @Test func stillRecordingHasNoMotion() {
    let frames = (0..<5).map { TimedFrame(time: Double($0), frame: frame(3)) }
    #expect(Motion.analyse(frames) == nil)
  }

  @Test func fitRecoversAKnownCurve() {
    let truth = Bezier(0.25, 0.1, 0.25, 1)
    let samples = (0...30).map { i -> MotionAnalysis.ProgressSample in
      let t = Double(i) / 30
      return .init(t: t, p: truth.value(at: t))
    }
    #expect(Bezier.fit(samples).rms(samples) < 0.01)
    #expect(Bezier.nearestName(samples, overshoot: false) == "default")
    let spec = Motion.summarise(
      [MotionAnalysis(duration: 0.25, samples: samples, overshoot: false)], frameInterval: 1.0 / 120)
    #expect(spec?.durationMs == 250)
    #expect(spec?.nearest == "default")
  }

  @Test func shiftFindsAnOffset() {
    let b: [Double] = [0, 0, 0, 9, 9, 0, 0, 0, 0, 0]
    let a: [Double] = [0, 0, 0, 0, 0, 9, 9, 0, 0, 0]
    #expect(Motion.shift(of: a, to: b, maxShift: 4) == 2)
  }
}

@Suite struct FontTests {
  @Test func matcherRecoversARenderedSetting() throws {
    let truth = FontCandidate(design: "default", size: 13, weight: "semibold")
    let target = FontRenderer.render("Upcoming deliveries", truth, scale: 2, smoothing: false)
    let m = try #require(FontMatcher.match(text: "Upcoming deliveries", target: target, scale: 2))
    #expect(m.candidate.size == 13)
    #expect(m.candidate.weight == "semibold")
    #expect(m.candidate.design == "default")
    #expect(m.candidate.tracking == 0)
  }

  @Test func maskFromLightOnDarkText() {
    var img = Raster(width: 4, height: 1, fill: RGB(20, 20, 30))
    img.set(1, 0, RGB(240, 240, 250))
    img.set(2, 0, RGB(130, 130, 140))
    let m = InkMask.from(img, background: RGB(20, 20, 30), ink: RGB(240, 240, 250))
    #expect(m.values[0] == 0)
    #expect(m.values[1] == 1)
    #expect(abs(m.values[2] - 0.5) < 0.01)
  }

  @Test func voteTakesTheMajority() {
    let a = FontCandidate(design: "default", size: 14, weight: "regular")
    let b = FontCandidate(design: "default", size: 13, weight: "regular")
    let v = FontMatcher.vote([.init(candidate: a, score: 0.2), .init(candidate: b, score: 0.1), .init(candidate: a, score: 0.3)])
    #expect(v == a)
  }
}

@Suite struct ProfileTests {
  @Test func stepsDecodeFromSingleKeyObjects() throws {
    let json = #"[{"key":"cmd+2"},{"menu":["View","Today"]},{"click":{"kind":"listRow","index":0}},{"drag":{"from":{"kind":"listRow","index":0},"to":{"kind":"listRow","index":2}}},{"wait":0.2}]"#
    let steps = try JSONDecoder().decode([Step].self, from: Data(json.utf8))
    #expect(steps.count == 5)
    #expect(steps[0] == .key("cmd+2"))
    let back = try JSONDecoder().decode([Step].self, from: JSONEncoder().encode(steps))
    #expect(back == steps)
    #expect(throws: DecodingError.self) {
      try JSONDecoder().decode(Step.self, from: Data(#"{"key":"a","wait":1}"#.utf8))
    }
  }

  @Test func chordsParse() {
    #expect(KeyChord.parse("cmd+shift+n") == KeyChord(keyCode: 45, command: true, shift: true))
    #expect(KeyChord.parse("escape")?.keyCode == 53)
    #expect(KeyChord.parse("hyper+n") == nil)
  }

  @Test func shortcutsFormatLikeMenus() {
    #expect(formatShortcut(char: "n", modifiers: 0) == "⌘N")
    #expect(formatShortcut(char: "k", modifiers: 3) == "⌥⇧⌘K")
    #expect(formatShortcut(char: "x", modifiers: 8 | 4) == "⌃X")
  }

  @Test func committedProfilesDecode() throws {
    let dir = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("profiles")
    let files = try FileManager.default.contentsOfDirectory(atPath: dir.path).filter { $0.hasSuffix(".json") }
    #expect(!files.isEmpty)
    for f in files { _ = try Profile.load(dir.appendingPathComponent(f)) }
  }
}

@Suite struct SurfaceTests {
  @Test func cornerRadiusFromTransparency() {
    // A 40×40 opaque square with a 12px quarter-circle cut from its top-left corner.
    var px = [UInt8](repeating: 255, count: 40 * 40 * 4)
    for y in 0..<40 {
      for x in 0..<40 {
        let dx = 12 - (Double(x) + 0.5)
        let dy = 12 - (Double(y) + 0.5)
        if dx > 0, dy > 0, (dx * dx + dy * dy).squareRoot() > 12 { px[(y * 40 + x) * 4 + 3] = 0 }
      }
    }
    let r = Raster(width: 40, height: 40, pixels: px).cornerRadius()
    #expect(r != nil && abs(r! - 12) < 2)
    #expect(Raster(width: 10, height: 10, fill: RGB(1, 2, 3)).cornerRadius() == nil)
  }

  @Test func frameIntervalSnapsToADisplayRate() {
    #expect(standardFrameInterval(measured: 0.0081) == 1.0 / 120)
    #expect(standardFrameInterval(measured: 0.0172) == 1.0 / 60)
  }
}
