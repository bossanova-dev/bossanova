import AppKit
import SwiftUI

/// Puts what a banner's Undo takes back in the window's undo stack too, so Edit names it ("Undo
/// Archive") and ⌘Z does it, with Redo after. It stays there as long as Undo can still work.
@MainActor
final class ActionUndo {
  static let shared = ActionUndo()

  private final class Entry {
    weak var manager: UndoManager?
    var end: Task<Void, Never>?
    init(_ manager: UndoManager) { self.manager = manager }
  }

  private var entries: [UUID: Entry] = [:]
  /// As long as an archived session waits before it goes (`AppModel.undoHold`).
  var hold: Duration = .seconds(5)

  func offer(_ banner: AppModel.Banner, in manager: UndoManager?, of model: AppModel) {
    guard let manager, let undo = banner.undo, !banner.undoName.isEmpty, entries[banner.id] == nil else { return }
    let entry = Entry(manager)
    entries[banner.id] = entry
    manager.registerUndo(withTarget: entry) { [weak self, weak model] entry in
      MainActor.assumeIsolated {
        undo()
        if model?.banner?.id == banner.id { model?.banner = nil }
        guard let self, let redo = banner.redo else { return }
        manager.registerUndo(withTarget: entry) { _ in MainActor.assumeIsolated { redo() } }
        manager.setActionName(banner.undoName)
        self.keep(entry, banner.id)
      }
    }
    manager.setActionName(banner.undoName)
    keep(entry, banner.id)
  }

  /// The banner's own button took it back, so the menu has nothing left to undo.
  func drop(_ id: UUID) {
    guard let entry = entries.removeValue(forKey: id) else { return }
    entry.end?.cancel()
    entry.manager?.removeAllActions(withTarget: entry)
  }

  private func keep(_ entry: Entry, _ id: UUID) {
    entry.end?.cancel()
    entry.end = Task { [weak self, hold] in
      do { try await Task.sleep(for: hold) } catch { return }
      self?.drop(id)
    }
  }
}
