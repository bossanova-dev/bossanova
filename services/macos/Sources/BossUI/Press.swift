import SwiftUI

/// How a press looks: a little smaller for as long as it is held, as on the web. Under Reduce
/// Motion the colour a control lights in says it alone.
struct Pressed: ViewModifier {
  let isPressed: Bool
  var scale: CGFloat = 0.97
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  func body(content: Content) -> some View {
    content
      .scaleEffect(isPressed && !reduceMotion ? scale : 1)
      .animation(.snappy(duration: 0.12), value: isPressed)
  }
}

/// A card or row with buttons of its own, which cannot be one button without hiding them from
/// VoiceOver: a click opens it, and it shows the press while the button is down.
private struct PressableRow: ViewModifier {
  let open: () -> Void
  @State private var isHeld = false

  func body(content: Content) -> some View {
    content
      .overlay { RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.text.opacity(isHeld ? 0.05 : 0)).allowsHitTesting(false) }
      .modifier(Pressed(isPressed: isHeld, scale: 0.985))
      .onTapGesture(perform: open)
      // Never long enough to do anything: it only says when the button is down.
      .onLongPressGesture(minimumDuration: 60, maximumDistance: 8) {} onPressingChanged: { isHeld = $0 }
      .accessibilityAction(.default, open)
  }
}

extension View {
  func pressable(_ open: @escaping () -> Void) -> some View { modifier(PressableRow(open: open)) }
}
