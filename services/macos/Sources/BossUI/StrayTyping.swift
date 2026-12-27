import AppKit
import SwiftTerm
import SwiftUI

/// While a chat or its terminal shows, a character typed with the keyboard elsewhere on the page is
/// meant for it, as on the web (useWorkbenchKeys.ts `typeIntoChat`): run as a shortcut instead, an
/// `e` would rename the session and the rest of the sentence would be its new name.
@MainActor
enum StrayTyping {
  /// Puts the keyboard in the chat's reply box or terminal and types the event there. False when
  /// it is not a character, or the window shows neither.
  static func take(_ event: NSEvent) -> Bool {
    guard isCharacter(event), let root = event.window?.contentView else { return false }
    if let box = first(ReplyBoxMark.Mark.self, in: root) { return box.type(event) }
    guard let terminal = first(TerminalView.self, in: root), event.window?.makeFirstResponder(terminal) == true else { return false }
    terminal.keyDown(with: event)
    return true
  }

  /// A space is left alone, as on the web, and the arrow and function keys are no characters though
  /// AppKit gives them some.
  static func isCharacter(_ event: NSEvent) -> Bool {
    guard event.modifierFlags.isDisjoint(with: [.command, .control, .function]), let typed = event.characters?.unicodeScalars.first
    else { return false }
    return !typed.properties.isWhitespace && typed.properties.generalCategory != .control && !(0xF700...0xF8FF).contains(typed.value)
  }

  private static func first<V: NSView>(_ type: V.Type, in view: NSView) -> V? {
    if view.isHidden { return nil }
    return view as? V ?? view.subviews.lazy.compactMap { first(type, in: $0) }.first
  }
}

/// Marks the field drawn over it as the chat's reply box, for `StrayTyping`.
struct ReplyBoxMark: NSViewRepresentable {
  func makeNSView(context: Context) -> Mark { Mark() }
  func updateNSView(_ mark: Mark, context: Context) {}

  final class Mark: NSView {
    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    /// Types the event after the words in the box. The field takes the keyboard with its words
    /// selected, which the character would replace.
    func type(_ event: NSEvent) -> Bool {
      guard let window, let field = editableField(in: window), window.makeFirstResponder(field),
        let editor = field.currentEditor() as? NSTextView
      else { return false }
      editor.setSelectedRange(NSRange(location: (editor.string as NSString).length, length: 0))
      editor.interpretKeyEvents([event])
      return true
    }
  }
}

extension NSView {
  /// The editable text field drawn over this view's middle.
  func editableField(in window: NSWindow) -> NSTextField? {
    let middle = convert(CGPoint(x: bounds.midX, y: bounds.midY), to: nil)
    func search(_ view: NSView) -> NSTextField? {
      if let f = view as? NSTextField, f.isEditable, f.convert(f.bounds, to: nil).contains(middle) { return f }
      return view.subviews.lazy.compactMap(search).first
    }
    return window.contentView.flatMap(search)
  }
}
