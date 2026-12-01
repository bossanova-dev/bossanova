import AppKit
import CoreGraphics
import DesignProbeKit

/// Synthetic keyboard and mouse input, posted at the HID level like a person's.
enum Input {
  nonisolated(unsafe) static let source = CGEventSource(stateID: .hidSystemState)

  static func pause(_ s: Double) { usleep(UInt32(s * 1_000_000)) }

  static func key(_ chord: KeyChord) {
    var flags: CGEventFlags = []
    if chord.command { flags.insert(.maskCommand) }
    if chord.shift { flags.insert(.maskShift) }
    if chord.option { flags.insert(.maskAlternate) }
    if chord.control { flags.insert(.maskControl) }
    for down in [true, false] {
      let e = CGEvent(keyboardEventSource: source, virtualKey: chord.keyCode, keyDown: down)
      e?.flags = flags
      e?.post(tap: .cghidEventTap)
      pause(0.02)
    }
  }

  static func type(_ text: String) {
    for ch in text {
      let units = Array(String(ch).utf16)
      for down in [true, false] {
        let e = CGEvent(keyboardEventSource: source, virtualKey: 0, keyDown: down)
        e?.keyboardSetUnicodeString(stringLength: units.count, unicodeString: units)
        e?.post(tap: .cghidEventTap)
      }
      pause(0.03)
    }
  }

  static func move(_ p: CGPoint) {
    CGEvent(mouseEventSource: source, mouseType: .mouseMoved, mouseCursorPosition: p, mouseButton: .left)?
      .post(tap: .cghidEventTap)
  }

  static func click(_ p: CGPoint, count: Int = 1) {
    move(p)
    pause(0.05)
    for n in 1...count {
      for type in [CGEventType.leftMouseDown, .leftMouseUp] {
        let e = CGEvent(mouseEventSource: source, mouseType: type, mouseCursorPosition: p, mouseButton: .left)
        e?.setIntegerValueField(.mouseEventClickState, value: Int64(n))
        e?.post(tap: .cghidEventTap)
        pause(0.02)
      }
    }
  }

  /// Presses at `from`, moves to `to` in small steps over `duration`, and releases.
  static func drag(from: CGPoint, to: CGPoint, duration: Double = 0.4) {
    move(from)
    pause(0.05)
    CGEvent(mouseEventSource: source, mouseType: .leftMouseDown, mouseCursorPosition: from, mouseButton: .left)?
      .post(tap: .cghidEventTap)
    pause(0.15)
    let steps = 24
    for i in 1...steps {
      let t = Double(i) / Double(steps)
      let p = CGPoint(x: from.x + (to.x - from.x) * t, y: from.y + (to.y - from.y) * t)
      CGEvent(mouseEventSource: source, mouseType: .leftMouseDragged, mouseCursorPosition: p, mouseButton: .left)?
        .post(tap: .cghidEventTap)
      pause(duration / Double(steps))
    }
    pause(0.1)
    CGEvent(mouseEventSource: source, mouseType: .leftMouseUp, mouseCursorPosition: to, mouseButton: .left)?
      .post(tap: .cghidEventTap)
  }
}

extension Input {
  static func rightClick(_ p: CGPoint) {
    move(p)
    pause(0.05)
    for type in [CGEventType.rightMouseDown, .rightMouseUp] {
      CGEvent(mouseEventSource: source, mouseType: type, mouseCursorPosition: p, mouseButton: .right)?
        .post(tap: .cghidEventTap)
      pause(0.02)
    }
  }
}
