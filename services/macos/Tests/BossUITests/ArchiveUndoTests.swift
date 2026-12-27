import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// Archiving at once is safe only while it can be taken back, and while no key meant for a text
  /// box can do it.
  @MainActor
  @Suite struct ArchiveUndoTests {
    func open(_ body: (SessionPageHost) async throws -> Void) async throws {
      try await SessionPageHost.open("s-question", { _, m in RootView(model: m, showsFirstRun: false) }, body)
    }

    func until(_ done: () -> Bool) async throws -> Bool {
      for _ in 0..<80 where !done() { try await Task.sleep(for: .milliseconds(25)) }
      return done()
    }

    @Test func editUndoesAnArchiveByNameAndDoesItAgain() async throws {
      try await open { page in
        let (model, id) = (page.model, page.session.id)
        let undo = try #require(page.window.undoManager)
        model.archive(page.session)
        #expect(model.selectedSessionID == nil && model.leaving == [id])

        #expect(try await until { undo.undoMenuItemTitle == "Undo Archive" })
        undo.undo()
        #expect(model.leaving.isEmpty && model.banner == nil)
        #expect(undo.redoMenuItemTitle == "Redo Archive")

        undo.redo()
        #expect(model.leaving == [id])
        model.forgetLeaving()
        #expect(!page.fake.calls.contains("archive \(id)"))
      }
    }

    @Test func archivingFromTheListLeavesTheHighlightOnTheNextRow() async throws {
      var world = FakeBackend.World()
      world.sessions = ["a", "b", "c"].map { Session(id: $0, title: $0) }
      try await withDependencies {
        $0.backend = BackendRouter(FakeBackend(world))
        $0.date = .constant(FakeBackend.previewNow)
      } operation: {
        let model = AppModel(preferences: UserDefaults(suiteName: "undo-\(UUID().uuidString)")!)
        model.layout = .list
        let sessions = SharedReader(.sessions)
        let isLoaded = try await until { sessions.wrappedValue.sessions.last?.id == "c" }
        try #require(isLoaded)
        let window = OffscreenWindow(width: 900, height: 600)
        window.contentView = NSHostingView(rootView: SessionListView(model: model))
        window.orderFront(nil)
        defer {
          window.contentView = nil
          window.close()
        }
        window.contentView?.layoutSubtreeIfNeeded()
        model.highlightedSessionID = "b"
        model.archive(world.sessions[1])

        let hasMoved = try await until { model.highlightedSessionID == "c" }
        #expect(hasMoved)
        model.forgetLeaving()
      }
    }

    @Test func commandDeleteInTheReplyBoxDeletesItsWords() async throws {
      try await open { page in
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.insertText("half a thought", replacementRange: editor.selectedRange())
        let event = try #require(
          NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: .command, timestamp: 0, windowNumber: page.window.windowNumber,
            context: nil, characters: "\u{7f}", charactersIgnoringModifiers: "\u{7f}", isARepeat: false, keyCode: 51))

        #expect(DeleteStaysInText.take(event))
        #expect(editor.string.isEmpty && page.model.leaving.isEmpty)
        page.window.makeFirstResponder(nil)
        #expect(!DeleteStaysInText.take(event), "nowhere else, so the menu has it")
      }
    }
  }
}
