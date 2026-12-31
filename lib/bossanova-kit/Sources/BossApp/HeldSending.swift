import BossClient
import BossCore
import Foundation
import Sharing

extension AppModel {
  public enum Delivery: Equatable, Sendable {
    case sent
    /// It can go later, without being sent twice.
    case waits(HeldMessage.Reason)
    /// The banner says why.
    case failed
  }

  /// Sends a message, telling one that can wait from one that failed.
  public func deliver(_ text: String, session: Session, chatID: String, uploadIDs: [String] = []) async -> Delivery {
    do {
      try await post(text, sessionID: session.id, chatID: chatID, uploadIDs: uploadIDs)
      return .sent
    } catch {
      if let reason = HeldMessage.Reason(error) { return .waits(reason) }
      sayNotSent(error)
      return .failed
    }
  }

  public func held(in chatID: String) -> [HeldMessage] { held.filter { $0.chatID == chatID } }

  public func hold(_ message: HeldMessage) {
    readHeldStore()
    held.append(message)
  }

  /// Puts the messages on disk ahead of any held since. A file that cannot be read now is left alone
  /// and tried again later.
  func readHeldStore() {
    guard !isHeldStoreRead, let saved = try? heldStore?.load() else { return }
    isHeldStoreRead = true
    held = saved + held
  }

  public func dropHeld(_ id: UUID) { held.removeAll { $0.id == id } }

  /// Forgets every waiting message, for a person who signs out.
  public func forgetHeld() {
    isHeldStoreRead = true
    held = []
    heldStore?.clear()
  }

  /// Sends waiting messages for as long as the task runs, which is while the app is open.
  public func sendHeldMessages(every interval: Duration = .seconds(5)) async {
    @SharedReader(.sessions) var list
    while !Task.isCancelled {
      readHeldStore()
      readDraftStore()
      if !held.isEmpty { await sendHeld(in: list) }
      try? await Task.sleep(for: interval)
    }
  }

  /// Tries the oldest waiting message of each chat, and the rest behind it while they go. One whose
  /// reason seems to have cleared but has not is left for a while before the next try.
  func sendHeld(in list: SessionList, now: Date = Date(), gap: TimeInterval = 15) async {
    var chats: [String] = []
    for m in held where !chats.contains(m.chatID) { chats.append(m.chatID) }
    for chat in chats {
      while let next = held.first(where: { $0.chatID == chat }) {
        guard next.canTry(list.sessions.first { $0.id == next.sessionID }) else {
          heldTries[chat] = nil
          break
        }
        if let last = heldTries[chat], now.timeIntervalSince(last) < gap { break }
        do {
          try await post(next.text, sessionID: next.sessionID, chatID: chat, uploadIDs: next.uploadIDs)
          dropHeld(next.id)
          outbox[chat, default: []].append(ChatOutbox.sentLate(next.entry))
        } catch {
          heldTries[chat] = now
          if let reason = HeldMessage.Reason(error) {
            if let i = held.firstIndex(where: { $0.id == next.id }) { held[i].reason = reason }
          } else {
            // Waiting will not cure this one, so its words go back to the person.
            dropHeld(next.id)
            replyDrafts[chat] = [next.text, replyDrafts[chat] ?? ""].filter { !$0.isEmpty }.joined(separator: "\n\n")
            sayNotSent(error)
          }
          break
        }
      }
    }
  }

  @discardableResult
  func post(_ text: String, sessionID: String, chatID: String, uploadIDs: [String] = []) async throws -> SendOutcome {
    let outcome = try await router.current.sendMessage(sessionID: sessionID, chatID: chatID, text: text, uploadIDs: uploadIDs)
    say(outcome)
    return outcome
  }
}
