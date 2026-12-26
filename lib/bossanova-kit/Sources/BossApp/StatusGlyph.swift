import BossCore
import SwiftUI

/// The web's 14pt status glyphs (shared/ui/StatusGlyph.tsx): Orchestrator's lightning bolt, what a
/// session needs, Working and Idle, each in its token.
public struct StatusGlyph: View {
  public enum Kind: Sendable { case orchestrator, answer, unblock, merge, review, working, idle }
  let kind: Kind

  public init(kind: Kind) { self.kind = kind }

  var color: Color {
    switch kind {
    case .orchestrator: Token.orange
    case .answer: Token.accent
    case .unblock: Token.red
    case .merge: Token.green
    case .review: Token.violet
    case .working: Token.yellow
    case .idle: Palette.secondary
    }
  }

  public var body: some View {
    Canvas { ctx, size in
      let s = size.width / 14
      ctx.scaleBy(x: s, y: s)
      let ring = Path(ellipseIn: CGRect(x: 1, y: 1, width: 12, height: 12))
      let disc = Path(ellipseIn: CGRect(x: 0, y: 0, width: 14, height: 14))
      let line = StrokeStyle(lineWidth: 1.5, lineCap: .round, lineJoin: .round)
      switch kind {
      case .orchestrator:
        var bolt = Path()
        bolt.move(to: CGPoint(x: 7.6, y: 1.2))
        bolt.addLine(to: CGPoint(x: 1.8, y: 8.2))
        bolt.addLine(to: CGPoint(x: 7, y: 8.2))
        bolt.addLine(to: CGPoint(x: 6.4, y: 12.8))
        bolt.addLine(to: CGPoint(x: 12.2, y: 5.8))
        bolt.addLine(to: CGPoint(x: 7, y: 5.8))
        bolt.closeSubpath()
        ctx.fill(bolt, with: .color(color))
      case .idle:
        ctx.stroke(ring, with: .color(color), style: StrokeStyle(lineWidth: 1.5, lineCap: .round, dash: [1.6, 1.6]))
      case .working:
        ctx.stroke(ring, with: .color(color), style: line)
        var half = Path()
        half.move(to: CGPoint(x: 7, y: 3.5))
        half.addArc(center: CGPoint(x: 7, y: 7), radius: 3.5, startAngle: .degrees(-90), endAngle: .degrees(90), clockwise: false)
        half.closeSubpath()
        ctx.fill(half, with: .color(color))
      case .review:
        ctx.stroke(ring, with: .color(color), style: line)
        var three = Path()
        three.move(to: CGPoint(x: 7, y: 7))
        three.addLine(to: CGPoint(x: 7, y: 3.5))
        three.addArc(center: CGPoint(x: 7, y: 7), radius: 3.5, startAngle: .degrees(-90), endAngle: .degrees(180), clockwise: false)
        three.closeSubpath()
        ctx.fill(three, with: .color(color))
      case .merge:
        ctx.fill(disc, with: .color(color))
        var tick = Path()
        tick.move(to: CGPoint(x: 4.2, y: 7.2))
        tick.addLine(to: CGPoint(x: 6.1, y: 9))
        tick.addLine(to: CGPoint(x: 9.8, y: 5.1))
        ctx.stroke(tick, with: .color(Palette.content), style: StrokeStyle(lineWidth: 1.6, lineCap: .round, lineJoin: .round))
      case .answer:
        ctx.fill(disc, with: .color(color))
        var q = Path()
        q.move(to: CGPoint(x: 5.4, y: 5.4))
        q.addCurve(to: CGPoint(x: 8.6, y: 6.1), control1: CGPoint(x: 5.8, y: 3.8), control2: CGPoint(x: 8.6, y: 4.2))
        q.addCurve(to: CGPoint(x: 7, y: 8.3), control1: CGPoint(x: 8.6, y: 7.2), control2: CGPoint(x: 7, y: 7.5))
        q.move(to: CGPoint(x: 7, y: 10.1))
        q.addLine(to: CGPoint(x: 7.01, y: 10.1))
        ctx.stroke(q, with: .color(Palette.content), style: StrokeStyle(lineWidth: 1.5, lineCap: .round, lineJoin: .round))
      case .unblock:
        ctx.stroke(ring, with: .color(color), style: line)
        var slash = Path()
        slash.move(to: CGPoint(x: 3, y: 11))
        slash.addLine(to: CGPoint(x: 11, y: 3))
        ctx.stroke(slash, with: .color(color), style: line)
      }
    }
    .frame(width: Scale.iconMd, height: Scale.iconMd)
    .accessibilityHidden(true)
  }
}

extension SessionGroup {
  /// The web's glyph for the group's column or heading.
  public var glyph: StatusGlyph.Kind {
    switch self {
    case .orchestrator: .orchestrator
    case .needs: .answer
    case .working: .working
    case .idle: .idle
    }
  }
}

extension SessionNeed {
  public var glyph: StatusGlyph.Kind {
    switch self {
    case .answer: .answer
    case .unblock: .unblock
    case .merge: .merge
    case .review: .review
    }
  }
}

extension StatusGlyph.Kind {
  /// The glyph a kind of ask draws (askKinds.ts `shape`).
  public init(_ ask: AskKind) {
    switch ask {
    case .question: self = .answer
    case .fix: self = .unblock
    case .review: self = .review
    case .merge: self = .merge
    }
  }
}
