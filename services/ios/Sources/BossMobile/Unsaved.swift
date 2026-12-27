import BossApp
import BossCore
import SwiftUI

// What was typed on a sheet or a settings page is never lost to a slide or a tap: the page asks
// first, as Apple's own do. A message to an agent is kept as a draft instead, so it never asks.

extension View {
  /// A sheet's own: while there is something to lose, sliding it down asks as × does.
  @ViewBuilder func asksBeforeClosing(_ isUnsaved: Bool?, isAsking: Binding<Bool>) -> some View {
    if let isUnsaved {
      interactiveDismissDisabled(isUnsaved)
        .background { SlideDownAttempt { if isUnsaved { isAsking.wrappedValue = true } }.accessibilityHidden(true) }
    } else {
      self
    }
  }

  func discardDialog(isAsking: Binding<Bool>, title: String, discard: @escaping () -> Void) -> some View {
    confirmationDialog(title, isPresented: isAsking, titleVisibility: .visible) {
      Button("Discard", role: .destructive, action: discard)
      Button("Keep editing", role: .cancel) {}
    }
  }

  /// A settings page's: going back asks while there are changes that have not been saved.
  func asksBeforeLeaving(_ isUnsaved: Bool, discard: @escaping () -> Void) -> some View {
    modifier(UnsavedPage(isUnsaved: isUnsaved, discard: discard))
  }
}

private struct UnsavedPage: ViewModifier {
  let isUnsaved: Bool
  let discard: () -> Void
  @State private var isAsking = false
  @Environment(\.dismiss) private var dismiss

  func body(content: Content) -> some View {
    content
      .navigationBarBackButtonHidden(isUnsaved)
      .toolbar {
        if isUnsaved {
          ToolbarItem(placement: .topBarLeading) {
            Button { isAsking = true } label: { Image(systemName: "chevron.backward") }
              .accessibilityLabel("Back")
              .discardDialog(isAsking: $isAsking, title: "Discard your changes?") {
                discard()
                dismiss()
              }
          }
        }
      }
      .asksBeforeClosing(isUnsaved, isAsking: $isAsking)
  }
}

/// Hears a slide down that `interactiveDismissDisabled` refused, which SwiftUI keeps to itself.
private struct SlideDownAttempt: UIViewControllerRepresentable {
  let attempted: () -> Void

  func makeUIViewController(context: Context) -> Finder { Finder() }

  func updateUIViewController(_ finder: Finder, context: Context) {
    finder.listener.attempted = attempted
    finder.listen()
  }

  final class Finder: UIViewController {
    let listener = Listener()

    override func viewDidLoad() {
      super.viewDidLoad()
      view.isUserInteractionEnabled = false
      view.backgroundColor = .clear
    }

    override func viewIsAppearing(_ animated: Bool) {
      super.viewIsAppearing(animated)
      listen()
    }

    override func viewWillDisappear(_ animated: Bool) {
      super.viewWillDisappear(animated)
      if let sheet, sheet.delegate === listener { sheet.delegate = listener.swiftUI }
    }

    /// The sheet this view is in. Only the controller that was presented has it: one inside answers
    /// with a new one of its own.
    private var sheet: UIPresentationController? {
      var top: UIViewController = self
      while let parent = top.parent { top = parent }
      return top.presentingViewController == nil ? nil : top.presentationController
    }

    /// SwiftUI is the sheet's delegate, and goes on being told everything.
    func listen() {
      guard view.window != nil, let sheet, sheet.delegate !== listener else { return }
      listener.swiftUI = sheet.delegate
      sheet.delegate = listener
    }
  }

  final class Listener: NSObject, UIAdaptivePresentationControllerDelegate {
    var attempted: () -> Void = {}
    nonisolated(unsafe) weak var swiftUI: (any UIAdaptivePresentationControllerDelegate)?

    func presentationControllerDidAttemptToDismiss(_ sheet: UIPresentationController) {
      attempted()
      swiftUI?.presentationControllerDidAttemptToDismiss?(sheet)
    }

    nonisolated override func responds(to selector: Selector!) -> Bool {
      super.responds(to: selector) || swiftUI?.responds(to: selector) == true
    }

    nonisolated override func forwardingTarget(for selector: Selector!) -> Any? { swiftUI }
  }
}

extension AppModel {
  /// The words typed at `place`, for a field that writes them.
  func draft(_ place: DraftPlace) -> Binding<String> {
    Binding(get: { self[draft: place] }, set: { self[draft: place] = $0 })
  }
}
