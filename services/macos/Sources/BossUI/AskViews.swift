import AppKit
import BossCore
import SwiftUI

/// The kind of ask, in words, led by the kind's own shape and colour; a spinner follows while a
/// chat of the session runs.
struct AskTag: View {
  let kind: AskKind
  var isBusy = false

  var body: some View {
    HStack(spacing: Scale.sp6) {
      StatusGlyph(kind: StatusGlyph.Kind(kind))
      Text(kind.label)
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.body)
        .fixedSize()
      if isBusy {
        ProgressView().controlSize(.mini).accessibilityLabel("Working")
      }
    }
  }
}

/// A Needs you row's one action and the menu of the rest.
struct AskActions: View {
  let session: Session
  let ask: RowAsk
  let model: AppModel
  /// Answers over the list. The menu bar's panel, which has none under it, opens the chat.
  var answersHere = true
  /// Brings forward the window an action shows in; the menu bar panel passes the way to it.
  var present: @MainActor () -> Void = {}

  var body: some View {
    HStack(spacing: Scale.sp4) {
      Button(ask.primary.label) { run(ask.primary) }
        .pillButton(small: true)
        .fixedSize()
        .disabled(!model.canPerform(ask.primary, on: session))
      if !ask.secondary.isEmpty {
        RowMenuButton(label: "More actions") {
          ForEach(ask.secondary, id: \.self) { action in
            Button(action.label) { run(action) }.disabled(!model.canPerform(action, on: session))
          }
        }
      }
    }
  }

  func run(_ action: AskAction) {
    if let url = session.page(for: action) {
      NSWorkspace.shared.open(url)
      return
    }
    LookedAt.shared.did(session.id)
    if action == .answer, answersHere { model.beginAnswer(session) } else { model.perform(action, on: session) }
    present()
  }
}
