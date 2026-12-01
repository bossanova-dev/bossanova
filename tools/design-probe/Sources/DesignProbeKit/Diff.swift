import Foundation

public struct Tolerances: Sendable, Equatable, Codable {
  /// Points.
  public var geometry: Double = 0.5
  /// CIEDE2000.
  public var color: Double = 2
  /// Points.
  public var fontSize: Double = 0.5
  /// Points of extra tracking.
  public var tracking: Double = 0.1
  /// Milliseconds.
  public var duration: Double = 25
  /// Largest difference in any Bézier control point.
  public var bezier: Double = 0.15

  public init() {}
}

public struct Difference: Sendable, Equatable, CustomStringConvertible {
  /// A dotted path into the spec, e.g. `dark.colors.background`.
  public var path: String
  public var expected: String
  public var actual: String

  public var description: String { "\(path): expected \(expected), got \(actual)" }
}

public enum SpecDiff {
  /// Compares `actual` (our app) with `expected` (the reference). Only keys present in the
  /// reference are checked, and any path starting with an entry in `ignore` is skipped, so an app
  /// can keep its own accent without failing.
  public static func compare(
    expected: Spec, actual: Spec, tolerances t: Tolerances = Tolerances(), ignore: [String] = []
  ) -> [Difference] {
    var out: [Difference] = []
    func skip(_ p: String) -> Bool { ignore.contains { p == $0 || p.hasPrefix($0 + ".") } }
    func add(_ p: String, _ e: String, _ a: String) {
      if !skip(p) { out.append(Difference(path: p, expected: e, actual: a)) }
    }
    func fmt(_ xs: [Double]) -> String { "[" + xs.map { String($0) }.joined(separator: ", ") + "]" }

    for appearance in expected.appearances.keys.sorted() {
      let e = expected.appearances[appearance]!
      guard let a = actual.appearances[appearance] else {
        add(appearance, "present", "missing")
        continue
      }
      for kind in e.elements.keys.sorted() {
        let p = "\(appearance).elements.\(kind)"
        guard let ak = a.elements[kind] else {
          add(p, "present", "missing")
          continue
        }
        let ek = e.elements[kind]!
        for (field, ev, av) in [
          ("widths", ek.widths, ak.widths), ("heights", ek.heights, ak.heights),
          ("gaps", ek.gaps, ak.gaps),
        ] where !covers(ev, av, t.geometry) {
          add("\(p).\(field)", fmt(ev), fmt(av))
        }
      }
      for role in e.colors.keys.sorted() {
        let p = "\(appearance).colors.\(role)"
        guard let ac = a.colors[role] else {
          add(p, "present", "missing")
          continue
        }
        let ec = e.colors[role]!
        if let x = RGB(hex: ec.hex), let y = RGB(hex: ac.hex), deltaE2000(x, y) > t.color {
          add(p, ec.hex, ac.hex)
        }
        if let et = ec.thickness, abs(et - (ac.thickness ?? 0)) > t.geometry {
          add("\(p).thickness", String(et), ac.thickness.map { String($0) } ?? "none")
        }
      }
      for role in e.fonts.keys.sorted() {
        let p = "\(appearance).fonts.\(role)"
        guard let af = a.fonts[role] else {
          add(p, "present", "missing")
          continue
        }
        let ef = e.fonts[role]!
        if abs(ef.size - af.size) > t.fontSize { add("\(p).size", String(ef.size), String(af.size)) }
        if ef.weight != af.weight { add("\(p).weight", ef.weight, af.weight) }
        if ef.design != af.design { add("\(p).design", ef.design, af.design) }
        if abs(ef.tracking - af.tracking) > t.tracking {
          add("\(p).tracking", String(ef.tracking), String(af.tracking))
        }
      }
    }
    for id in expected.motion.keys.sorted() {
      let p = "motion.\(id)"
      guard let am = actual.motion[id] else {
        add(p, "present", "missing")
        continue
      }
      let em = expected.motion[id]!
      if abs(em.durationMs - am.durationMs) > t.duration {
        add("\(p).durationMs", String(em.durationMs), String(am.durationMs))
      }
      if em.bezier.count == 4, am.bezier.count == 4,
        zip(em.bezier, am.bezier).contains(where: { abs($0 - $1) > t.bezier })
      {
        add("\(p).bezier", fmt(em.bezier), fmt(am.bezier))
      }
    }
    return out
  }

  /// Every expected value has an actual value within `tol`, and every actual value has an
  /// expected one: the two sets agree both ways.
  static func covers(_ expected: [Double], _ actual: [Double], _ tol: Double) -> Bool {
    func within(_ v: Double, _ set: [Double]) -> Bool { set.contains { abs($0 - v) <= tol } }
    return expected.allSatisfy { within($0, actual) } && actual.allSatisfy { within($0, expected) }
  }
}
