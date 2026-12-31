import AppKit
import SwiftUI

/// A text field that grows with its words up to `lines`, then scrolls. SwiftUI's own lays out every
/// word several times for each change, so 800 pasted lines took it ten seconds a key, which looked
/// like a hang. This one measures no more than can show.
///
/// Return submits, and Shift-Return and Option-Return start a line. With no `submit`, Return is the
/// window's, for its default button.
struct GrowingField: NSViewRepresentable {
  /// Its name for VoiceOver.
  let label: String
  @Binding var text: String
  var prompt = ""
  var promptColor = Palette.secondary
  var size = Scale.fsRegular
  var color = Token.text
  var lines = 1...8
  var submit: (() -> Void)?

  func makeCoordinator() -> Coordinator { Coordinator(self) }

  func makeNSView(context: Context) -> Field {
    let field = Field(wrappingLabelWithString: text)
    field.isEditable = true
    field.isSelectable = true
    field.focusRingType = .none
    field.delegate = context.coordinator
    field.setAccessibilityLabel(label)
    return field
  }

  func updateNSView(_ field: Field, context: Context) {
    context.coordinator.parent = self
    field.isEnabled = context.environment.isEnabled
    field.font = .systemFont(ofSize: size)
    field.textColor = Token.appKit(color)
    field.lines = lines
    field.placeholderAttributedString = NSAttributedString(
      string: prompt, attributes: [.font: NSFont.systemFont(ofSize: size), .foregroundColor: Token.appKit(promptColor)])
    // Words an input method is composing are not in `text` yet, and writing over them ends the
    // composition, so that the Return meant for the input method submits.
    let editor = field.currentEditor() as? NSTextView
    guard editor?.hasMarkedText() != true, field.stringValue != text else { return }
    field.stringValue = text
    // Words put there from elsewhere, as a quote is, are typed on from their end.
    editor?.selectedRange = NSRange(location: (text as NSString).length, length: 0)
  }

  func sizeThatFits(_ proposal: ProposedViewSize, nsView field: Field, context: Context) -> CGSize? {
    let width = proposal.width.map { $0.isFinite ? $0 : 400 } ?? 400
    return CGSize(width: width, height: field.height(of: text, in: width))
  }

  @MainActor final class Coordinator: NSObject, NSTextFieldDelegate {
    var parent: GrowingField

    init(_ parent: GrowingField) { self.parent = parent }

    func controlTextDidChange(_ note: Notification) {
      if let field = note.object as? NSTextField { parent.text = field.stringValue }
    }

    func control(_ control: NSControl, textView: NSTextView, doCommandBy command: Selector) -> Bool {
      guard command == #selector(NSResponder.insertNewline(_:)), let submit = parent.submit else { return false }
      submit()
      return true
    }
  }

  final class Field: NSTextField {
    var lines = 1...1

    var lineHeight: CGFloat { NSLayoutManager().defaultLineHeight(for: font ?? .systemFont(ofSize: NSFont.systemFontSize)) }

    /// The height of the first words, as many as could fill the lines it may have.
    func height(of text: String, in width: CGFloat) -> CGFloat {
      let font = font ?? .systemFont(ofSize: NSFont.systemFontSize)
      let line = lineHeight
      // No letter is narrower than a sixth of the font's size.
      let most = Int(width / font.pointSize * 6) * lines.upperBound
      var head = text.prefix(most).split(separator: "\n", maxSplits: lines.upperBound, omittingEmptySubsequences: false)
        .prefix(lines.upperBound).joined(separator: "\n")
      if head.isEmpty || head.hasSuffix("\n") { head += " " }
      let box = (head as NSString).boundingRect(
        with: CGSize(width: max(1, width - 4), height: .greatestFiniteMagnitude), options: [.usesLineFragmentOrigin, .usesFontLeading],
        attributes: [.font: font])
      let count = Int((box.height / line).rounded())
      return line * CGFloat(min(max(count, lines.lowerBound), lines.upperBound))
    }

    /// AppKit selects all the words of a field that takes the keyboard, which the next key would wipe.
    override func becomeFirstResponder() -> Bool {
      guard super.becomeFirstResponder() else { return false }
      currentEditor()?.selectedRange = NSRange(location: (stringValue as NSString).length, length: 0)
      return true
    }

    /// Scrolls the words when there are more than show, else what the field is in.
    override func scrollWheel(with event: NSEvent) {
      guard let editor = currentEditor() as? NSTextView, let clip = editor.superview as? NSClipView, editor.frame.height > clip.bounds.height + 1
      else { return super.scrollWheel(with: event) }
      var by = event.scrollingDeltaY
      // A mouse wheel counts lines, and a slow notch only a part of one.
      if !event.hasPreciseScrollingDeltas, by != 0 { by = (by < 0 ? -1 : 1) * max(1, abs(by)) * lineHeight }
      let to = clip.constrainBoundsRect(clip.bounds.offsetBy(dx: 0, dy: -by))
      clip.scroll(to: to.origin)
    }
  }
}
