import BossApp
import SwiftUI
import UniformTypeIdentifiers

/// A held view tab on its way along the row. The system carries it: a hold shows the tab's menu, and
/// moving the finger then drags the tab, as an icon on the Home Screen.
final class TabDragItem: NSItemProvider, @unchecked Sendable {
  static let type = UTType(importedAs: "dev.bossanova.view-tab")
  private let ended: @MainActor () -> Void

  /// `ended` runs once the system is done with the drag, wherever the finger let go.
  init(_ id: String, ended: @escaping @MainActor () -> Void) {
    self.ended = ended
    super.init()
    registerDataRepresentation(forTypeIdentifier: Self.type.identifier, visibility: .ownProcess) { done in
      done(Data(id.utf8), nil)
      return nil
    }
  }

  deinit {
    let ended = ended
    Task { @MainActor in ended() }
  }
}

/// Follows a held tab over the whole page, so the finger may stray from the row; only how far along
/// the row it is counts.
struct TabDrop: DropDelegate {
  let model: AppModel
  let drag: ViewTabDrag
  /// The tabs' targets, in the order shown.
  let ids: [String]

  func validateDrop(info: DropInfo) -> Bool { drag.held != nil }
  func dropEntered(info: DropInfo) { follow(info) }

  func dropUpdated(info: DropInfo) -> DropProposal? {
    follow(info)
    return DropProposal(operation: .move)
  }

  func performDrop(info: DropInfo) -> Bool {
    model.drop(drag)
    return true
  }

  private func follow(_ info: DropInfo) {
    if let id = drag.held?.id { drag.move(id, of: ids, to: info.location.x) }
  }
}

extension AppModel {
  /// Lets the held tab go where it is.
  func drop(_ drag: ViewTabDrag) {
    drag.held = nil
    if let targets = drag.end() { reorderViewTabs(targets) }
  }
}
