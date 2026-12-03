import AppKit
import SwiftUI

/// A title edited in place, as the web's RenameInput (`.session-rename`): a field on `--bg-2`
/// ringed in `--border-3` that holds the keyboard with its text selected. Return or leaving it
/// saves; Escape commits an empty title, which every caller reads as keeping the old one.
struct RenameField: View {
  @State var text: String
  @State var isDone = false
  let placeholder: String
  /// The web's field box; off where the row around the field already draws one.
  var isBoxed = true
  let commit: (String) -> Void

  init(initial: String, placeholder: String = "Session name", isBoxed: Bool = true, commit: @escaping (String) -> Void) {
    _text = State(initialValue: initial)
    self.placeholder = placeholder
    self.isBoxed = isBoxed
    self.commit = commit
  }

  var body: some View {
    TextField(placeholder, text: $text)
      .textFieldStyle(.plain)
      .foregroundStyle(Token.text)
      .onSubmit { finish(text) }
      .onExitCommand { finish("") }
      .background(TakesKeyboard { finish(text) })
      .padding(.horizontal, isBoxed ? Scale.sp6 : 0)
      .frame(minWidth: 120, maxWidth: .infinity, minHeight: isBoxed ? Scale.hCtlSm : nil)
      .background {
        if isBoxed {
          RoundedRectangle(cornerRadius: Scale.rXs)
            .fill(Token.bg2)
            .overlay(RoundedRectangle(cornerRadius: Scale.rXs).strokeBorder(Token.border3, lineWidth: 1))
        }
      }
  }

  /// Return, Escape and leaving the field each end the edit; only the first counts.
  func finish(_ title: String) {
    guard !isDone else { return }
    isDone = true
    commit(title)
  }
}

/// Puts the keyboard in the text field it sits behind once both are in a window, which selects
/// the field's text, and reports when the field stops editing. SwiftUI's focus request from
/// `onAppear` arrives before the field is in the window, and is dropped whenever another view holds
/// the keyboard, as the reply box does on an open session.
private struct TakesKeyboard: NSViewRepresentable {
  let ended: () -> Void

  func makeNSView(context: Context) -> Probe { Probe(ended: ended) }
  func updateNSView(_ probe: Probe, context: Context) { probe.ended = ended }

  final class Probe: NSView {
    var ended: () -> Void
    private weak var field: NSTextField?

    init(ended: @escaping () -> Void) {
      self.ended = ended
      super.init(frame: .zero)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      take()
    }

    override func layout() {
      super.layout()
      take()
    }

    /// The editable field drawn over this view's middle.
    func fieldOver(in root: NSView) -> NSTextField? {
      let middle = convert(CGPoint(x: bounds.midX, y: bounds.midY), to: nil)
      func search(_ view: NSView) -> NSTextField? {
        if let f = view as? NSTextField, f.isEditable, f.convert(f.bounds, to: nil).contains(middle) { return f }
        return view.subviews.lazy.compactMap(search).first
      }
      return search(root)
    }

    func take() {
      guard field == nil, let window, let root = window.contentView, let found = fieldOver(in: root) else { return }
      field = found
      window.makeFirstResponder(found)
      NotificationCenter.default.addObserver(
        self, selector: #selector(didEndEditing), name: NSControl.textDidEndEditingNotification, object: found)
    }

    @objc func didEndEditing(_ note: Notification) { ended() }
  }
}
