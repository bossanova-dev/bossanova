import BossApp
import BossCore
import SwiftUI
import UIKit

// How the app answers a finger: rows that give under a press, copies that say they worked, areas
// big enough to hit, and movement only for people who want it.

// MARK: - Movement

/// `withAnimation` for something that moves; under Reduce Motion it is there at once.
@MainActor func moving(_ animation: Animation = .snappy, _ change: () -> Void) {
  withAnimation(UIAccessibility.isReduceMotionEnabled ? nil : animation, change)
}

private struct Moves<Value: Equatable>: ViewModifier {
  let animation: Animation
  let value: Value
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  func body(content: Content) -> some View { content.animation(reduceMotion ? nil : animation, value: value) }
}

extension View {
  /// `animation(_:value:)` for something that moves; under Reduce Motion it is there at once.
  func moves(_ animation: Animation = .snappy, value: some Equatable) -> some View { modifier(Moves(animation: animation, value: value)) }
}

// MARK: - Pressing

/// What a row does under a finger: it shrinks a little and darkens. Only darker under Reduce Motion.
private struct Pressed: ViewModifier {
  let isPressed: Bool
  let radius: CGFloat
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  func body(content: Content) -> some View {
    content
      .overlay(RoundedRectangle(cornerRadius: radius, style: .continuous).fill(Palette.title.opacity(isPressed ? 0.055 : 0)).allowsHitTesting(false))
      .scaleEffect(isPressed && !reduceMotion ? 0.97 : 1)
      .animation(.snappy(duration: 0.18), value: isPressed)
  }
}

/// A row that is one button.
struct RowPress: PrimitiveButtonStyle {
  var radius: CGFloat = Phone.card
  func makeBody(configuration: Configuration) -> some View { RowTap(configuration: configuration, radius: radius) }
}

extension PrimitiveButtonStyle where Self == RowPress {
  static var row: RowPress { RowPress() }
}

private struct RowTap: View {
  let configuration: PrimitiveButtonStyleConfiguration
  let radius: CGFloat
  @State private var isTapped = false

  var body: some View {
    Button(role: configuration.role) {
      flash($isTapped)
      configuration.trigger()
    } label: {
      configuration.label
    }
    .buttonStyle(Held(radius: radius, isTapped: isTapped))
  }

  private struct Held: ButtonStyle {
    let radius: CGFloat
    let isTapped: Bool
    func makeBody(configuration: Configuration) -> some View {
      configuration.label.modifier(Pressed(isPressed: configuration.isPressed || isTapped, radius: radius))
    }
  }
}

/// A list holds a touch back until it knows it isn't a scroll, so a quick tap is over before a row
/// hears of a finger. This shows the press as the tap lands.
@MainActor private func flash(_ isTapped: Binding<Bool>) {
  isTapped.wrappedValue = true
  Task {
    try? await Task.sleep(for: .milliseconds(150))
    isTapped.wrappedValue = false
  }
}

/// A row with buttons of its own, which cannot be one button without hiding them from VoiceOver.
/// They keep their own presses, and scrolling, swipes and the row's menu go on as before.
struct PressableRow: ViewModifier {
  let open: () -> Void
  @State private var isHeld = false
  @State private var isTapped = false

  func body(content: Content) -> some View {
    content
      .modifier(Pressed(isPressed: isHeld || isTapped, radius: Phone.card))
      .contentShape(Rectangle())
      .onTapGesture {
        flash($isTapped)
        open()
      }
      // Never long enough to do anything: it only says when a finger is down and still.
      .onLongPressGesture(minimumDuration: 60, maximumDistance: 8) {} onPressingChanged: { isHeld = $0 }
  }
}

// MARK: - Reach

extension View {
  /// Takes touches this far outside what is drawn, up to Apple's 44 points, without moving
  /// anything around it.
  func reach(_ vertical: CGFloat, _ horizontal: CGFloat = 0) -> some View { contentShape(Reach(vertical: vertical, horizontal: horizontal)) }
}

private struct Reach: Shape {
  let vertical: CGFloat
  let horizontal: CGFloat
  func path(in rect: CGRect) -> Path { Path(rect.insetBy(dx: -horizontal, dy: -vertical)) }
}

// MARK: - Holding

extension View {
  /// A second thing a button does when it is held, in place of its tap. VoiceOver offers it by
  /// `name` among the button's actions.
  func onHold(_ name: String, isEnabled: Bool = true, perform action: @escaping () -> Void) -> some View {
    modifier(Hold(name: name, isEnabled: isEnabled, action: action))
  }
}

private struct Hold: ViewModifier {
  let name: String
  let isEnabled: Bool
  let action: () -> Void
  @State private var holds = 0

  func body(content: Content) -> some View {
    content
      .highPriorityGesture(
        LongPressGesture(minimumDuration: 0.5).onEnded { _ in
          holds += 1
          action()
        }, isEnabled: isEnabled
      )
      .sensoryFeedback(.impact, trigger: holds)
      .accessibilityActions { if isEnabled { Button(name, action: action) } }
  }
}

// MARK: - Copying

/// Copies, taps, and shows that it has for two seconds.
struct CopyButton<Words: View>: View {
  let copy: () -> Void
  @ViewBuilder let label: (_ isCopied: Bool) -> Words
  @State private var copies = 0
  @State private var isCopied = false

  var body: some View {
    Button {
      copy()
      copies += 1
      isCopied = true
      AccessibilityNotification.Announcement("Copied").post()
    } label: {
      label(isCopied).contentTransition(.opacity).animation(.easeOut(duration: 0.15), value: isCopied)
    }
    .task(id: copies) {
      guard isCopied else { return }
      do { try await Task.sleep(for: .seconds(2)) } catch { return }
      isCopied = false
    }
    .sensoryFeedback(.impact(weight: .light), trigger: copies)
  }
}

/// The copy icon, which is a green tick once it has copied.
struct CopyIcon: View {
  let isCopied: Bool
  var size: CGFloat = Scale.iconLg
  var color = Palette.secondary
  var body: some View { Image(web: isCopied ? .check : .copy, size: size).foregroundStyle(isCopied ? Token.green : color) }
}

extension AppModel {
  /// Copies from a menu, which has closed by the time it could show a tick.
  func copyFromMenu(_ text: String, _ said: String) {
    copy(text)
    banner = Banner(text: said, isError: false, feel: .light)
  }

  /// A session's action as this phone does it: copying the link says so.
  func performHere(_ action: SessionAction, on s: Session, chat: Chat? = nil) {
    if action == .copy, let url = s.prLink { copyFromMenu(url.absoluteString, "Link copied") } else { perform(action, on: s, chat: chat) }
  }
}

// MARK: - The side menu's edge

/// How far the side menu has been pulled in from the left edge; nil while no finger pulls it. Its
/// own object, so a pull redraws the menu alone and not the list under it.
@MainActor @Observable final class DrawerPull {
  var x: CGFloat?
}

/// A pull from the screen's left edge, on the screens with nothing to go back to.
struct EdgePull: UIGestureRecognizerRepresentable {
  let changed: (CGFloat) -> Void
  let ended: (_ moved: CGFloat, _ heading: CGFloat) -> Void

  /// A row's own swipe to the right, and the view tabs, wait to see that this is not one.
  final class Coordinator: NSObject, UIGestureRecognizerDelegate {
    func gestureRecognizer(_: UIGestureRecognizer, shouldBeRequiredToFailBy other: UIGestureRecognizer) -> Bool { other is UIPanGestureRecognizer }
  }

  func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

  func makeUIGestureRecognizer(context: Context) -> UIScreenEdgePanGestureRecognizer {
    let pan = UIScreenEdgePanGestureRecognizer()
    pan.edges = .left
    pan.delegate = context.coordinator
    return pan
  }

  func handleUIGestureRecognizerAction(_ pan: UIScreenEdgePanGestureRecognizer, context: Context) {
    let x = pan.translation(in: pan.view?.window).x
    switch pan.state {
    case .began, .changed: changed(max(0, x))
    case .ended: ended(x, x + pan.velocity(in: pan.view?.window).x * 0.2)
    case .cancelled, .failed: ended(x, 0)
    default: break
    }
  }
}
