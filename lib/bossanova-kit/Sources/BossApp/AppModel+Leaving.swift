import BossClient
import BossCore
import Foundation
import Sharing

/// A session or chat taken off its list by a swipe. Nothing is sent until `undoHold` is over, so
/// Undo has nothing to put right.
struct Leaving {
  let timer: Task<Void, Never>
  let banner: UUID
  let go: @MainActor () async -> Void
}

/// How far a merge started here has come, for the button that started it.
public enum MergeStage: Sendable { case merging, merged }

extension AppModel {
  /// Archives after `undoHold`, with Undo until then. When that would delete files, the session
  /// comes back and the app asks.
  public func archiveWithUndo(_ s: Session) {
    takeOff(s.id, saying: "Archived", undoName: "Archive") { [weak self] in
      await self?.archive(s, discardFiles: false, isAnnounced: false)
    } redo: { [weak self] in
      self?.archiveWithUndo(s)
    }
  }

  /// Deletes the chat after `undoHold`, with Undo until then. One whose agent is working asks
  /// first, since deleting it stops the work.
  public func deleteChatWithUndo(_ s: Session, _ chat: Chat) {
    guard chat.status != .working else { return askDeleteChat(s, chat) }
    takeOff(chat.id, saying: "Chat deleted", undoName: "Delete Chat") { [weak self] in
      guard let self else { return }
      do {
        try await router.current.deleteChat(sessionID: s.id, chatID: chat.id)
        // The list has to lose the chat before it stops being hidden, or its row flashes back.
        try? await SharedReader(.chats(s.id)).load()
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    } redo: { [weak self] in
      self?.deleteChatWithUndo(s, chat)
    }
  }

  /// Does everything still waiting for Undo now, as when the person leaves the app.
  public func finishLeaving() async {
    let ids = Array(leavings.keys)
    for id in ids { leavings[id]?.timer.cancel() }
    await withTaskGroup(of: Void.self) { group in
      for id in ids { group.addTask { await self.finishLeaving(id) } }
    }
  }

  /// Signed out, nothing waiting for Undo may go: it would run as whoever signs in next.
  public func forgetLeaving() {
    for l in leavings.values { l.timer.cancel() }
    (leavings, leaving) = ([:], [])
  }

  private func takeOff(
    _ id: String, saying words: String, undoName: String, _ go: @escaping @MainActor () async -> Void,
    redo: @escaping @MainActor @Sendable () -> Void
  ) {
    guard leaving.insert(id).inserted else { return }
    var said = Banner(text: words, isError: false) { [weak self] in
      guard let self, let l = leavings.removeValue(forKey: id) else { return }
      l.timer.cancel()
      leaving.remove(id)
    }
    let timer = Task { [weak self, undoHold] in
      do { try await Task.sleep(for: undoHold) } catch { return }
      await self?.finishLeaving(id)
    }
    (said.undoName, said.redo) = (undoName, redo)
    leavings[id] = Leaving(timer: timer, banner: said.id, go: go)
    banner = said
  }

  private func finishLeaving(_ id: String) async {
    guard let l = leavings.removeValue(forKey: id) else { return }
    if banner?.id == l.banner { banner = nil }
    await l.go()
    leaving.remove(id)
  }
}
