import BossCore
import Sharing
import SwiftUI

/// Escape closes a dialog window as it closed the sheet the dialog used to be: a hidden button on
/// the cancel shortcut, which a text field passes on.
struct CloseOnEscape: View {
  let close: () -> Void

  var body: some View {
    Button("Close", action: close)
      .keyboardShortcut(.cancelAction)
      .opacity(0)
      .frame(width: 0, height: 0)
      .accessibilityHidden(true)
  }
}

/// A dialog window is one surface, title bar included, as the web's dialog is one card; the system's
/// toolbar band would otherwise take the desktop's tint.
extension View {
  func dialogWindowSurface() -> some View {
    toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
      .containerBackground(Palette.content, for: .window)
  }
}

/// New session in a window of its own, as Settings is, named by its title bar.
public struct NewSessionWindow: View {
  public static let id = "new-session"
  let model: AppModel

  public init(model: AppModel) { self.model = model }

  public var body: some View {
    NewSessionView(model: model, isInWindow: true)
      .navigationTitle("New Session")
      .dialogWindowSurface()
  }
}

/// New chat for one session in a window of its own; the title bar names the session.
public struct NewChatWindow: View {
  public static let id = "new-chat"
  let model: AppModel
  let sessionID: String
  @SharedReader(.sessions) var list

  public init(model: AppModel, sessionID: String) {
    self.model = model
    self.sessionID = sessionID
  }

  public var body: some View {
    content.dialogWindowSurface()
  }

  @ViewBuilder var content: some View {
    if let session = list.sessions.first(where: { $0.id == sessionID }) {
      if model.capabilities.contains(.machineContent) {
        NewChatView(
          session: session, message: model.draft(.newChat(session.id)),
          start: { message, agent in model.newChat(session, message: message, agent: agent) }, isInWindow: true)
          .navigationTitle("New Chat")
          .navigationSubtitle(session.displayTitle)
      } else {
        DeviceNotVerifiedNotice(model: model, session: session)
          .frame(width: 480, height: 280)
          .navigationTitle("New Chat")
          .navigationSubtitle(session.displayTitle)
      }
    } else {
      EmptyState(title: "This session is gone")
        .frame(width: 400, height: 200)
        .navigationTitle("New Chat")
    }
  }
}
