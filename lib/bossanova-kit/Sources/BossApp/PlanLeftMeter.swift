import BossCore
import SwiftUI

/// A weekly limit as a bar: what is used, then, striped, what the tickets should use.
public struct PlanLeftMeter: View {
  let left: PlanLeft
  public init(left: PlanLeft) { self.left = left }

  public var body: some View {
    Canvas { context, size in
      let used = size.width * min(max(left.usedShare, 0), 1)
      context.fill(Path(CGRect(x: 0, y: 0, width: used, height: size.height)), with: .color(Token.accent))
      let tickets = CGRect(x: used, y: 0, width: min(size.width - used, size.width * left.ticketShare), height: size.height)
      context.clip(to: Path(tickets))
      var stripes = Path()
      for x in stride(from: tickets.minX - size.height, to: tickets.maxX + size.height, by: 5) {
        stripes.move(to: CGPoint(x: x, y: size.height))
        stripes.addLine(to: CGPoint(x: x + size.height, y: 0))
      }
      context.stroke(stripes, with: .color(Token.accent), lineWidth: 2)
    }
    .background(Token.accent.opacity(0.22))
    .clipShape(RoundedRectangle(cornerRadius: Scale.r2xs))
    .accessibilityHidden(true)
  }
}
