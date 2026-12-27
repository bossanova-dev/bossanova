import BossApp
import SwiftUI

extension AppModel {
  /// The words typed at `place`, for a field that writes them. They outlive the window they were
  /// typed in, so closing it by mistake loses none.
  func draft(_ place: DraftPlace) -> Binding<String> {
    Binding(get: { self[draft: place] }, set: { self[draft: place] = $0 })
  }

  /// Forgets words once sent, unless others were typed there since.
  func forget(_ place: DraftPlace, sent: String) {
    if self[draft: place] == sent { self[draft: place] = "" }
  }
}
