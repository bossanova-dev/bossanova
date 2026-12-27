import BossApp
import BossCore
import SwiftUI

// The open session on the navigation stack. A chat is a step over its list and a terminal a step over
// its chat, so iOS's own back button and slide go up one level at a time.

/// The stack as it last stood, for the moment between a session being chosen and its place being known.
@MainActor final class LastSteps {
  var steps: [OnePaneStep] = []

  func or(_ now: [OnePaneStep]?) -> [OnePaneStep] {
    if let now { steps = now }
    return steps
  }
}

extension AppModel {
  /// The stack's steps. Nil until the open session has been given the place it opens on, so that it
  /// slides in once, on the right screen, from the list and from another session alike.
  func steps(in sessions: [Session]) -> [OnePaneStep]? {
    guard let id = selectedSessionID else { return [] }
    guard placedSessionID == id else { return nil }
    let known = openChats.flatMap { $0.session.id == id ? $0 : nil }
    guard let session = known?.session ?? sessions.first(where: { $0.id == id }) else { return [.page(sessionID: id)] }
    return steps(of: session)
  }

  func steps(of session: Session) -> [OnePaneStep] {
    guard capabilities.contains(.machineContent) else { return [.page(sessionID: session.id)] }
    return screen(of: session).steps(sessionID: session.id, chatCount: chatCount(of: session))
  }

  /// The screen on top.
  func screen(of session: Session) -> OnePaneScreen {
    // Without the machine's content only Details has anything to show, so Chats says why it doesn't.
    guard capabilities.contains(.machineContent) else { return sessionPlace == .details ? .details : .chatList }
    return onePaneScreen(session, chats: chats(of: session))
  }

  private func chats(of session: Session) -> [Chat] {
    openChats.flatMap { $0.session.id == session.id ? $0.chats : nil } ?? []
  }

  /// How many chats there are, from the session's row until they are read.
  private func chatCount(of session: Session) -> Int {
    let read = chats(of: session)
    return read.isEmpty ? session.chatCount ?? 0 : read.count
  }

  /// Takes the stack back to `steps`, as a slide or the back button does.
  func goBack(to steps: [OnePaneStep], in sessions: [Session]) {
    guard let now = self.steps(in: sessions), steps.count < now.count else { return }
    guard let last = steps.last, let id = selectedSessionID else { return go(nil) }
    guard let session = openChats?.session.id == id ? openChats?.session : sessions.first(where: { $0.id == id }) else { return go(nil) }
    go(screen(of: session).shown(at: last, of: now).place)
  }

  /// Goes to a page that stands beside the open chat. The chat gives way to it at once: sliding back
  /// would look like going up a level.
  func turn(to place: SessionPlace) {
    let isInChat = switch sessionPlace {
    case .chat, .terminal: true
    default: false
    }
    var turn = Transaction()
    turn.disablesAnimations = isInChat
    withTransaction(turn) { go(place) }
  }

  /// Notes the open session's chats as they are read. The steps they add or drop were there all along,
  /// so nothing slides.
  func note(_ chats: [Chat], of session: Session) {
    let read = OpenChats(session: session, chats: chats)
    guard selectedSessionID == session.id, openChats != read else { return }
    var quiet = Transaction()
    quiet.disablesAnimations = true
    withTransaction(quiet) { openChats = read }
  }
}
