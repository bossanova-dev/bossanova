import AppKit
import SwiftUI

/// One of the web's icons turning a full circle every second, as the web spins its `spin` icon,
/// and still when off or under Reduce Motion. The turn is a Core Animation on the icon's own
/// layer, so no view updates for it: a SwiftUI animation repeating forever had the window's whole
/// view graph update every frame, and with a long conversation open each frame cost more than a
/// frame, which read as a hang.
struct SpinningIcon: NSViewRepresentable {
  let name: WebIconName
  var size: CGFloat = 16
  let color: Color
  var isOn = true

  func makeNSView(context: Context) -> Icon { Icon() }

  func updateNSView(_ icon: Icon, context: Context) {
    icon.image = WebIconImage.image(name, size: size)
    icon.contentTintColor = Token.appKit(color)
    icon.turns = isOn && !context.environment.accessibilityReduceMotion
  }

  func sizeThatFits(_ proposal: ProposedViewSize, nsView: Icon, context: Context) -> CGSize? {
    CGSize(width: size, height: size)
  }

  final class Icon: NSImageView {
    static let turnKey = "turn"
    var turns = false {
      didSet { if turns != oldValue { updateTurn() } }
    }

    init() {
      super.init(frame: .zero)
      wantsLayer = true
      imageScaling = .scaleNone
      setAccessibilityElement(false)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    /// Clicks fall through to what the icon sits on, as the folded turn's button.
    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func layout() {
      super.layout()
      // The layer turns about its centre; AppKit's layers turn about their origin until told.
      layer?.anchorPoint = CGPoint(x: 0.5, y: 0.5)
      layer?.position = CGPoint(x: frame.midX, y: frame.midY)
    }

    /// A layer leaving its window drops its animations, so a return starts the turn again.
    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      updateTurn()
    }

    func updateTurn() {
      guard let layer else { return }
      guard turns, window != nil else {
        layer.removeAnimation(forKey: Self.turnKey)
        return
      }
      guard layer.animation(forKey: Self.turnKey) == nil else { return }
      let turn = CABasicAnimation(keyPath: "transform.rotation.z")
      turn.fromValue = 0
      // Clockwise, as the web's.
      turn.toValue = -2 * Double.pi
      turn.duration = 1
      turn.repeatCount = .infinity
      layer.add(turn, forKey: Self.turnKey)
    }
  }
}
