import AppKit
import SwiftUI

/// A line of text that changes every second, as "Working for 12s". It writes itself again from its
/// own timer and takes the width it is offered, so counting updates no view and moves nothing: a
/// `TimelineView` here laid the whole window out each second, and a long conversation with it.
struct CountingText: NSViewRepresentable {
  let size: CGFloat
  let color: Color
  let text: @MainActor () -> String

  func makeNSView(context: Context) -> Line { Line() }

  func updateNSView(_ line: Line, context: Context) {
    line.font = .monospacedDigitSystemFont(ofSize: size, weight: .regular)
    line.color = Token.appKit(color)
    line.text = text
    line.write()
  }

  func sizeThatFits(_ proposal: ProposedViewSize, nsView: Line, context: Context) -> CGSize? {
    let own = nsView.words.size()
    return CGSize(width: proposal.replacingUnspecifiedDimensions(by: own).width, height: own.height.rounded(.up))
  }

  final class Line: NSView {
    var font = NSFont.systemFont(ofSize: 0)
    var color = Token.appKit(Token.chatText3) { didSet { if color != oldValue { needsDisplay = true } } }
    var text: @MainActor () -> String = { "" }
    private(set) var shown = ""
    private var timer: Timer?

    var words: NSAttributedString {
      NSAttributedString(string: shown, attributes: [.font: font, .foregroundColor: color])
    }

    override var isFlipped: Bool { true }

    /// Clicks fall through to the conversation the line stands in.
    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    func write() {
      let next = text()
      guard next != shown else { return }
      shown = next
      setAccessibilityElement(true)
      setAccessibilityRole(.staticText)
      setAccessibilityValue(next)
      needsDisplay = true
    }

    override func draw(_ dirtyRect: NSRect) {
      words.draw(with: bounds, options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine])
    }

    override func viewDidChangeEffectiveAppearance() {
      super.viewDidChangeEffectiveAppearance()
      needsDisplay = true
    }

    /// Counts only while it is in a window.
    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      timer?.invalidate()
      timer = nil
      guard window != nil else { return }
      let timer = Timer(timeInterval: 1, repeats: true) { [weak self] _ in
        MainActor.assumeIsolated { self?.write() }
      }
      RunLoop.main.add(timer, forMode: .common)
      self.timer = timer
    }
  }
}
