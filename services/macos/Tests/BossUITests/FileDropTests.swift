import AppKit
import BossApp
import SwiftUI
import Testing

@testable import BossUI

extension KeyboardFocusTests {
  @MainActor
  @Suite struct FileDropTests {
    /// Drops `items` on the words of a reply box that holds the keyboard, the way AppKit does: on
    /// the frontmost view there that takes their kind. Returns what was attached, and the words.
    func drop(_ items: [NSPasteboardWriting]) async throws -> (files: [String], words: String) {
      let files = ReplyFiles(route: .paths)
      var attach: (([URL]) -> Void)?
      let window = OffscreenWindow(width: 500, height: 200)
      window.contentView = NSHostingView(rootView: AnswerFromReplyBoxTests.Box(files: files) { attach = $0 })
      window.orderFront(nil)
      defer { window.close() }
      for _ in 0..<80 where attach == nil { try await Task.sleep(for: .milliseconds(25)) }
      let content = try #require(window.contentView)
      window.makeFirstResponder(SessionPageHost.editableFields(in: content).first)
      let editor = try #require(SessionPageHost.editor(in: window))
      let words = editor.convert(NSPoint(x: editor.bounds.midX, y: editor.bounds.midY), to: nil)

      let dragged = NSPasteboard(name: .init("file-drop-test-\(UUID().uuidString)"))
      defer { dragged.releaseGlobally() }
      dragged.clearContents()
      dragged.writeObjects(items)
      let drag = Drag(pasteboard: dragged, window: window, point: words)
      let taker = try #require(Self.taker(in: content, at: words, of: dragged))
      #expect(taker.draggingEntered(drag) != [])
      #expect(taker.prepareForDragOperation(drag) && taker.performDragOperation(drag))
      return (files.items.map(\.name), editor.string)
    }

    static func taker(in view: NSView, at point: NSPoint, of dragged: NSPasteboard) -> NSView? {
      guard !view.isHidden, view.bounds.contains(view.convert(point, from: nil)) else { return nil }
      for child in view.subviews.reversed() {
        if let found = taker(in: child, at: point, of: dragged) { return found }
      }
      return dragged.availableType(from: view.registeredDraggedTypes) == nil ? nil : view
    }

    @Test("A file dropped on the message is attached, not typed as its path @chat.AC567601")
    func aDroppedFileIsAttached() async throws {
      let dropped = try await drop([URL(fileURLWithPath: "/tmp/shot.png") as NSURL])
      #expect(dropped.files == ["shot.png"])
      #expect(dropped.words.isEmpty)
    }

    @Test("A picture that is no file yet is attached as one @chat.AC567601")
    func aDroppedPictureIsAttached() async throws {
      let picture = NSImage(size: NSSize(width: 4, height: 4), flipped: false) { NSColor.red.setFill(); $0.fill(); return true }
      #expect(try await drop([picture]).files == ["Image.png"])
    }

    @Test("Dropped words go into the message @chat.AC567601")
    func droppedWordsAreTyped() async throws {
      let dropped = try await drop(["hello" as NSString])
      #expect(dropped.files.isEmpty)
      #expect(dropped.words == "hello")
    }
  }

  @MainActor final class Drag: NSObject, @preconcurrency NSDraggingInfo {
    let draggingPasteboard: NSPasteboard
    let window: NSWindow
    let draggingLocation: NSPoint

    init(pasteboard: NSPasteboard, window: NSWindow, point: NSPoint) {
      draggingPasteboard = pasteboard
      self.window = window
      draggingLocation = point
    }

    var draggingDestinationWindow: NSWindow? { window }
    var draggingSourceOperationMask: NSDragOperation { [.copy, .generic, .link] }
    var draggedImageLocation: NSPoint { draggingLocation }
    var draggedImage: NSImage? { nil }
    var draggingSource: Any? { nil }
    var draggingSequenceNumber: Int { 1 }
    var draggingFormation = NSDraggingFormation.default
    var animatesToDestination = false
    var numberOfValidItemsForDrop = 1
    var springLoadingHighlight: NSSpringLoadingHighlight { .none }
    func slideDraggedImage(to screenPoint: NSPoint) {}
    func resetSpringLoading() {}
    func enumerateDraggingItems(
      options: NSDraggingItemEnumerationOptions, for view: NSView?, classes: [AnyClass],
      searchOptions: [NSPasteboard.ReadingOptionKey: Any], using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void
    ) {}
  }
}
