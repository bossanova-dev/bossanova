import Foundation

/// One captured frame with its presentation time in seconds.
public struct TimedFrame: Sendable {
  public var time: Double
  public var frame: LumaFrame

  public init(time: Double, frame: LumaFrame) {
    self.time = time
    self.frame = frame
  }
}

/// How an interaction's progress is read from frames.
public enum ProgressMethod: String, Sendable, Codable {
  /// Share of the pixel change still to come. Right for fades and cross-dissolves.
  case pixels
  /// Remaining vertical offset of the content, for slides and reorders.
  case translationY
  /// Remaining horizontal offset of the content.
  case translationX
}

public struct MotionAnalysis: Sendable, Equatable {
  /// Seconds from the last still frame before the change to the first settled frame.
  public var duration: Double
  /// (normalised time, progress) pairs, both 0…1 apart from overshoot.
  public var samples: [ProgressSample]
  public var overshoot: Bool

  public struct ProgressSample: Sendable, Equatable {
    public var t: Double
    public var p: Double
  }
}

public enum Motion {
  /// Finds the animation inside a recording. Returns nil when nothing visibly changed.
  ///
  /// The first frame is the state before the action and the last frame is the settled state.
  /// The animation starts after the last frame that still matches the first, and ends at the
  /// first frame from which every later frame matches the last.
  ///
  /// ScreenCaptureKit only delivers changed frames, so the last still frame can be long before the
  /// action. `actionTime`, on the frames' clock, bounds the start from below.
  public static func analyse(
    _ frames: [TimedFrame], method: ProgressMethod = .pixels, actionTime: Double? = nil
  ) -> MotionAnalysis?
  {
    guard frames.count >= 3, let first = frames.first?.frame, let last = frames.last?.frame else {
      return nil
    }
    let total = first.distance(to: last)
    guard total > 0.05 else { return nil }
    let threshold = max(0.02 * total, 0.01)
    let fromStart = frames.map { $0.frame.distance(to: first) }
    let toEnd = frames.map { $0.frame.distance(to: last) }
    guard let firstMoving = fromStart.firstIndex(where: { $0 > threshold }) else { return nil }
    let startIndex = max(0, firstMoving - 1)
    var endIndex = frames.count - 1
    while endIndex > firstMoving && toEnd[endIndex - 1] <= threshold { endIndex -= 1 }
    let t0 = max(frames[startIndex].time, min(actionTime ?? -.infinity, frames[firstMoving].time))
    let t1 = frames[endIndex].time
    let duration = t1 - t0
    guard duration > 0 else { return nil }

    let window = Array(frames[startIndex...endIndex])
    let raw: [Double]
    switch method {
    case .pixels:
      raw = window.map { 1 - $0.frame.distance(to: last) / total }
    case .translationY, .translationX:
      let alongY = method == .translationY
      let target = last.profile(alongY: alongY)
      let maxShift = max(4, target.count / 3)
      let offsets = window.map { Double(shift(of: $0.frame.profile(alongY: alongY), to: target, maxShift: maxShift)) }
      let initial = offsets.first ?? 0
      raw = initial == 0 ? window.map { 1 - $0.frame.distance(to: last) / total } : offsets.map { 1 - $0 / initial }
    }
    let samples = zip(window, raw).map { f, p in
      MotionAnalysis.ProgressSample(t: max(0, f.time - t0) / duration, p: p)
    }
    let overshoot = raw.contains { $0 > 1.03 }
    return MotionAnalysis(duration: duration, samples: samples, overshoot: overshoot)
  }

  /// The integer offset that best aligns profile `a` to `b`, by mean absolute difference over the
  /// overlap. Ties break towards the smaller offset.
  public static func shift(of a: [Double], to b: [Double], maxShift: Int) -> Int {
    var best = 0
    var bestErr = Double.infinity
    for s in stride(from: 0, through: maxShift, by: 1) {
      for signed in s == 0 ? [0] : [s, -s] {
        var err = 0.0
        var n = 0
        for i in 0..<b.count {
          let j = i + signed
          if j >= 0 && j < a.count {
            err += abs(a[j] - b[i])
            n += 1
          }
        }
        guard n > b.count / 2 else { continue }
        err /= Double(n)
        if err < bestErr - 1e-9 {
          bestErr = err
          best = signed
        }
      }
    }
    return best
  }
}

/// A CSS-style cubic Bézier timing curve through (0,0) and (1,1).
public struct Bezier: Sendable, Equatable {
  public var x1: Double
  public var y1: Double
  public var x2: Double
  public var y2: Double

  public init(_ x1: Double, _ y1: Double, _ x2: Double, _ y2: Double) {
    self.x1 = x1
    self.y1 = y1
    self.x2 = x2
    self.y2 = y2
  }

  public static let named: [(String, Bezier)] = [
    ("linear", Bezier(0, 0, 1, 1)),
    ("easeIn", Bezier(0.42, 0, 1, 1)),
    ("easeOut", Bezier(0, 0, 0.58, 1)),
    ("easeInOut", Bezier(0.42, 0, 0.58, 1)),
    // Core Animation's default timing function.
    ("default", Bezier(0.25, 0.1, 0.25, 1)),
  ]

  private func coord(_ s: Double, _ p1: Double, _ p2: Double) -> Double {
    let u = 1 - s
    return 3 * u * u * s * p1 + 3 * u * s * s * p2 + s * s * s
  }

  /// Progress at normalised time `t`.
  public func value(at t: Double) -> Double {
    if t <= 0 { return 0 }
    if t >= 1 { return 1 }
    var lo = 0.0
    var hi = 1.0
    for _ in 0..<30 {
      let mid = (lo + hi) / 2
      if coord(mid, x1, x2) < t { lo = mid } else { hi = mid }
    }
    return coord((lo + hi) / 2, y1, y2)
  }

  public func rms(_ samples: [MotionAnalysis.ProgressSample]) -> Double {
    guard !samples.isEmpty else { return .infinity }
    var e = 0.0
    for s in samples {
      let d = value(at: s.t) - s.p
      e += d * d
    }
    return (e / Double(samples.count)).squareRoot()
  }

  /// Least-squares fit by grid search, coarse then fine. Deterministic: the grid and the
  /// tie-break order are fixed.
  public static func fit(_ samples: [MotionAnalysis.ProgressSample]) -> Bezier {
    func search(
      _ xs1: [Double], _ ys1: [Double], _ xs2: [Double], _ ys2: [Double]
    ) -> Bezier {
      var best = Bezier(0, 0, 1, 1)
      var bestErr = Double.infinity
      for a in xs1 {
        for c in xs2 {
          for b in ys1 {
            for d in ys2 {
              let z = Bezier(a, b, c, d)
              let e = z.rms(samples)
              if e < bestErr - 1e-12 {
                bestErr = e
                best = z
              }
            }
          }
        }
      }
      return best
    }
    func grid(_ lo: Double, _ hi: Double, _ step: Double) -> [Double] {
      stride(from: lo, through: hi + 1e-9, by: step).map { ($0 * 1000).rounded() / 1000 }
    }
    let coarse = search(grid(0, 1, 0.1), grid(-0.5, 1.5, 0.1), grid(0, 1, 0.1), grid(-0.5, 1.5, 0.1))
    func around(_ v: Double, _ lo: Double, _ hi: Double) -> [Double] {
      grid(max(lo, v - 0.1), min(hi, v + 0.1), 0.02)
    }
    return search(
      around(coarse.x1, 0, 1), around(coarse.y1, -0.5, 1.5), around(coarse.x2, 0, 1),
      around(coarse.y2, -0.5, 1.5))
  }

  /// The closest named curve, or `spring` when the motion overshoots.
  public static func nearestName(_ samples: [MotionAnalysis.ProgressSample], overshoot: Bool)
    -> String
  {
    if overshoot { return "spring" }
    var best = "linear"
    var bestErr = Double.infinity
    for (name, z) in named {
      let e = z.rms(samples)
      if e < bestErr - 1e-12 {
        bestErr = e
        best = name
      }
    }
    return best
  }
}

extension Motion {
  /// Combines repeated trials into one spec entry: the median duration, snapped to whole frames,
  /// and a curve fitted to every trial's samples together.
  public static func summarise(_ trials: [MotionAnalysis], frameInterval: Double) -> MotionSpec? {
    guard !trials.isEmpty, frameInterval > 0 else { return nil }
    let durations = trials.map(\.duration).sorted()
    let median = durations[durations.count / 2]
    let frames = (median / frameInterval).rounded()
    let all = trials.flatMap(\.samples).sorted { $0.t != $1.t ? $0.t < $1.t : $0.p < $1.p }
    let overshoot = trials.filter(\.overshoot).count * 2 > trials.count
    let z = Bezier.fit(all)
    func snap(_ v: Double) -> Double { (v * 20).rounded() / 20 }
    return MotionSpec(
      durationMs: (frames * frameInterval * 1000).rounded(),
      bezier: [snap(z.x1), snap(z.y1), snap(z.x2), snap(z.y2)].map(Spec.round2),
      nearest: Bezier.nearestName(all, overshoot: overshoot),
      frameIntervalMs: Spec.round2(frameInterval * 1000))
  }
}
