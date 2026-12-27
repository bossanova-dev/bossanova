import SwiftUI

/// Bossanova's mark: a square with the "b" cut out.
public struct BrandMark: View {
  public init() {}

  public var body: some View { Brand().fill(Token.accent, style: FillStyle(eoFill: true)) }

  struct Brand: Shape {
    func path(in rect: CGRect) -> Path {
      var p = Path()
      p.addRect(CGRect(x: 0, y: 0, width: 800, height: 800))
      p.addLines([(209, 154), (336, 154), (336, 277), (590, 277), (590, 646), (209, 646)].map { CGPoint(x: $0.0, y: $0.1) })
      p.closeSubpath()
      p.addRect(CGRect(x: 336, y: 400, width: 127, height: 123))
      let s = min(rect.width, rect.height) / 800
      return p.applying(CGAffineTransform(scaleX: s, y: s).concatenating(CGAffineTransform(translationX: rect.minX, y: rect.minY)))
    }
  }
}
