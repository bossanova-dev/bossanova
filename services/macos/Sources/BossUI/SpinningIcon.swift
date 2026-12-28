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
    icon.tint = color
    icon.turns = isOn && !context.environment.accessibilityReduceMotion
  }

  func sizeThatFits(_ proposal: ProposedViewSize, nsView: Icon, context: Context) -> CGSize? {
    CGSize(width: size, height: size)
  }

  final class Icon: NSView {
    static let turnKey = "turn"
    /// The icon turns on a layer of its own. AppKit puts a view's layer back to turning about its
    /// corner whenever the view moves, and the icon then circles its place instead of spinning.
    let glyph = CALayer()
    var image: NSImage? { didSet { if image !== oldValue { needsDisplay = true } } }
    var tint: Color? { didSet { if tint != oldValue { needsDisplay = true } } }
    var turns = false {
      didSet { if turns != oldValue { updateTurn() } }
    }

    init() {
      super.init(frame: .zero)
      wantsLayer = true
      layerContentsRedrawPolicy = .onSetNeedsDisplay
      glyph.actions = ["contents": NSNull(), "position": NSNull(), "bounds": NSNull()]
      layer?.addSublayer(glyph)
      setAccessibilityElement(false)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    /// Clicks fall through to what the icon sits on, as the folded turn's button.
    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override var wantsUpdateLayer: Bool { true }

    /// Draws the icon in its colour, again when that, the light or dark look or the screen changes.
    override func updateLayer() {
      guard let image, let tint = tint.map(Token.appKit) else { return glyph.contents = nil }
      let tinted = NSImage(size: image.size, flipped: false) { rect in
        image.draw(in: rect)
        tint.set()
        rect.fill(using: .sourceAtop)
        return true
      }
      let scale = window?.backingScaleFactor ?? 2
      glyph.contentsScale = scale
      effectiveAppearance.performAsCurrentDrawingAppearance { glyph.contents = tinted.layerContents(forContentsScale: scale) }
      placeGlyph()
    }

    override func viewDidChangeEffectiveAppearance() {
      super.viewDidChangeEffectiveAppearance()
      needsDisplay = true
    }

    override func viewDidChangeBackingProperties() {
      super.viewDidChangeBackingProperties()
      needsDisplay = true
    }

    override func layout() {
      super.layout()
      placeGlyph()
    }

    private func placeGlyph() {
      glyph.bounds = CGRect(origin: .zero, size: image?.size ?? .zero)
      glyph.position = CGPoint(x: bounds.midX, y: bounds.midY)
    }

    /// A layer leaving its window drops its animations, so a return starts the turn again.
    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      updateTurn()
    }

    func updateTurn() {
      guard turns, window != nil else {
        glyph.removeAnimation(forKey: Self.turnKey)
        return
      }
      guard glyph.animation(forKey: Self.turnKey) == nil else { return }
      let turn = CABasicAnimation(keyPath: "transform.rotation.z")
      turn.fromValue = 0
      // Clockwise, as the web's.
      turn.toValue = -2 * Double.pi
      turn.duration = 1
      turn.repeatCount = .infinity
      glyph.add(turn, forKey: Self.turnKey)
    }
  }
}
