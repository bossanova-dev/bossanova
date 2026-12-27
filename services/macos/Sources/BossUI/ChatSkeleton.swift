import BossApp
import SwiftUI

/// A conversation's shape while its messages load (the web's ChatSkeleton): replies on the right,
/// the agent's words across the column, fading out downwards. The line over the reply box says
/// that it is loading.
struct ChatSkeleton: View {
  @Environment(\.accessibilityReduceMotion) var reduceMotion
  /// Late, so a conversation that answers at once never flashes its shape.
  @State private var isShown = false

  /// Each exchange: how much of the column the person's message takes, then each line of the reply.
  static let exchanges: [(ask: CGFloat, lines: [CGFloat])] = [
    (0.55, [0.81, 0.91, 0.65]), (0.46, [0.82, 0.97, 0.53]), (0.41, [0.96, 0.85, 0.68]), (0.5, [0.88, 0.93, 0.6]),
  ]
  static let height: CGFloat = 584

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp32) {
      ForEach(Self.exchanges.indices, id: \.self) { i in
        VStack(alignment: .leading, spacing: Scale.sp10) {
          bar(height: 34, fraction: Self.exchanges[i].ask, radius: Scale.rControl, alignment: .trailing)
            .padding(.bottom, Scale.sp14)
          ForEach(Self.exchanges[i].lines, id: \.self) { bar(height: 12, fraction: $0, radius: Scale.r3xs, alignment: .leading) }
        }
      }
    }
    // A short window cuts the shape off rather than squeezing it.
    .frame(minHeight: 0, maxHeight: Self.height, alignment: .top)
    .mask { LinearGradient(stops: [.init(color: Palette.content, location: 0.3), .init(color: .clear, location: 1)], startPoint: .top, endPoint: .bottom) }
    // The ground's colour over the shape at half strength draws the shape at half opacity.
    .overlay { PulsingVeil(color: Palette.content, isOn: !reduceMotion) }
    .frame(maxWidth: Metrics.chatColumnWidth)
    .opacity(isShown ? 1 : 0)
    .onAppear { withAnimation(.easeOut(duration: 0.2).delay(0.12)) { isShown = true } }
    .allowsHitTesting(false)
    .accessibilityHidden(true)
  }

  /// `--hover`: the usual skeleton fill all but disappears on the conversation's ground in dark.
  func bar(height: CGFloat, fraction: CGFloat, radius: CGFloat, alignment: Alignment) -> some View {
    GeometryReader { geo in
      RoundedRectangle(cornerRadius: radius).fill(Token.hover)
        .frame(width: geo.size.width * fraction, height: height)
        .frame(width: geo.size.width, alignment: alignment)
    }
    .frame(height: height)
  }
}
