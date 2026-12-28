import BossClient
import BossCore
import Dependencies
import SwiftUI

extension View {
  /// Keeps a chat's waiting replies in step with its transcript. The chat view applies it where it
  /// reads the transcript.
  public func tracksReplies(
    _ transcript: Transcript, sessionID: String, chatID: String, status: ChatStatus, model: AppModel
  ) -> some View {
    modifier(RepliesTracking(transcript: transcript, sessionID: sessionID, chatID: chatID, status: status, model: model))
  }
}

private struct RepliesTracking: ViewModifier {
  let transcript: Transcript
  let sessionID: String
  let chatID: String
  let status: ChatStatus
  let model: AppModel
  @State private var lastAnswer: Date?
  @Dependency(\.continuousClock) var clock

  private struct Released: Equatable {
    var ids: Set<String>
    var isAgentWorking: Bool
    var hasStopped: Bool
  }

  private var released: Released {
    Released(
      ids: Set((model.outbox[chatID] ?? []).compactMap { if case .released(let reply) = $0.stage { reply.id } else { nil } }),
      isAgentWorking: status == .working, hasStopped: status == .stopped)
  }

  /// Applies the latest read once the chat shows it, so a reply gives way to its turn and never
  /// leaves before it.
  private func apply() {
    guard let read = model.router.latest(.transcript(sessionID, chatID), as: Transcript.self), read.value == transcript
    else { return }
    model.readReplies(transcript, chatID: chatID, askedAt: read.askedAt)
  }

  func body(content: Content) -> some View {
    content
      .onChange(of: transcript, initial: true) { apply() }
      // A read asked for earlier says nothing of a reply's latest step, and may be held for a while.
      .onChange(of: model.outbox[chatID]?.map(\.asOf).max()) { _, latest in
        let id = ResourceID.transcript(sessionID, chatID)
        guard let latest, let read = model.router.latest(id, as: Transcript.self), read.askedAt < latest else { return }
        model.router.readAgain(id)
      }
      // A read that changes nothing still settles a reply this Mac has lost track of.
      .onChange(of: lastAnswer) { apply() }
      .task(id: chatID) {
        for await health in model.router.health(of: .transcript(sessionID, chatID)) { lastAnswer = health.lastAnswer }
      }
      // A working agent may have queued the reply behind its turn, so only an idle one's silence
      // says it was taken back.
      .task(id: released) {
        let waited = released
        guard !waited.isAgentWorking, !waited.ids.isEmpty else { return }
        if !waited.hasStopped { guard (try? await clock.sleep(for: ChatOutbox.releasedGrace)) != nil else { return } }
        model.forgetReplies(released: waited.ids, chatID: chatID, hasStopped: waited.hasStopped)
      }
  }
}
