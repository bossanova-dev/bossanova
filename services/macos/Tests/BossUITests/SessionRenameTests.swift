import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// Renaming the open session as on the web's RenameInput: the title becomes a field holding the
  /// keyboard with its text selected; Return or leaving the field saves, Escape keeps the old title.
  @MainActor
  @Suite struct SessionRenameTests {
    /// Each test opens its own session, so no read one test leaves open answers another.
    func open(_ sessionID: String, _ body: (SessionPageHost) async throws -> Void) async throws {
      try await SessionPageHost.open(sessionID, { s, m in SessionDetailView(model: m, sessionID: s.id) }, body)
    }

    /// The field editor once it holds `text`, or nil if it never does.
    func editor(holding text: String, in window: NSWindow) async throws -> NSTextView? {
      for _ in 0..<40 {
        if let e = SessionPageHost.editor(in: window), e.string == text { return e }
        try await Task.sleep(for: .milliseconds(25))
      }
      return nil
    }

    /// The renames the backend saw, once one arrives or a moment has passed without one.
    func renameCalls(_ fake: FakeBackend) async throws -> [String] {
      let renames = { fake.calls.filter { $0.hasPrefix("rename ") } }
      for _ in 0..<20 where renames().isEmpty { try await Task.sleep(for: .milliseconds(25)) }
      return renames()
    }

    @Test func renameTakesTheKeyboardWithTheTitleSelectedAndEscapeKeepsTheOldTitle() async throws {
      try await open("s-working") { o in
        o.model.perform(.rename, on: o.session)

        let editor = try #require(try await editor(holding: o.session.title, in: o.window), "the title field holds the keyboard")
        #expect(editor.selectedRange == NSRange(location: 0, length: (o.session.title as NSString).length))

        editor.insertText("Retry with backoff", replacementRange: editor.selectedRange)
        editor.doCommand(by: #selector(NSResponder.cancelOperation(_:)))

        #expect(try await renameCalls(o.fake).isEmpty)
        #expect(o.model.renamingSessionID == nil)
      }
    }

    /// Presses Undo on the banner once it shows, and reports whether the backend then saw `call`.
    func undoRename(_ o: SessionPageHost, sends call: String) async throws -> Bool {
      for _ in 0..<40 where o.model.banner?.undo == nil { try await Task.sleep(for: .milliseconds(25)) }
      guard let undo = o.model.banner?.undo else { return false }
      undo()
      for _ in 0..<40 where !o.fake.calls.contains(call) { try await Task.sleep(for: .milliseconds(25)) }
      return o.fake.calls.contains(call)
    }

    @Test func returnSavesTheTypedTitle() async throws {
      try await open("s-merge") { o in
        o.model.perform(.rename, on: o.session)
        let editor = try #require(try await editor(holding: o.session.title, in: o.window))

        editor.insertText("Retry with backoff", replacementRange: editor.selectedRange)
        editor.doCommand(by: #selector(NSResponder.insertNewline(_:)))

        #expect(try await renameCalls(o.fake) == ["rename s-merge Retry with backoff"])
        #expect(o.model.renamingSessionID == nil)

        let old = "rename s-merge \(o.session.title)"
        #expect(try await undoRename(o, sends: old), "Undo gives the old title back")
      }
    }

    @Test func leavingTheFieldSavesTheTypedTitle() async throws {
      try await open("s-fix") { o in
        o.model.perform(.rename, on: o.session)
        let editor = try #require(try await editor(holding: o.session.title, in: o.window))

        editor.insertText("Retry with backoff", replacementRange: editor.selectedRange)
        o.window.makeFirstResponder(nil)

        #expect(try await renameCalls(o.fake) == ["rename s-fix Retry with backoff"])
        #expect(o.model.renamingSessionID == nil)
      }
    }
  }
}
