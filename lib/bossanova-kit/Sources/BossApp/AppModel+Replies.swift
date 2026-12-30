import BossClient
import BossCore
import Foundation

/// A chat's reply box and the replies its transcript does not show yet, for both apps.
extension AppModel {
  /// A reply that lives only in memory: files not sent yet, or words nobody can say arrived. An app
  /// that quits by itself would lose it, as drafts on disk hold neither.
  public var holdsUnsavedReply: Bool {
    replyFiles.values.contains { !$0.files.items.isEmpty }
      || outbox.values.joined().contains {
        switch $0.stage {
        case .sending, .takingBack, .unaccounted, .left: true
        case .sent, .held, .released, .gone: false
        }
      }
  }

  /// The files in the chat's reply box, the same ones each time it opens.
  public func replyFiles(for session: Session, chatID: String) -> ReplyFiles {
    let kept = replyFiles[chatID]
    if let kept, kept.generation == router.generation, kept.daemonID == session.daemonID { return kept.files }
    let files = ReplyFiles(model: self, sessionID: session.id, chatID: chatID, daemonID: session.daemonID)
    if let kept {
      if kept.generation == router.generation {
        files.move(from: kept.files)
      } else {
        files.restore(kept.files.items.map(kept.files.file))
      }
      kept.files.close()
    }
    replyFiles[chatID] = (router.generation, session.daemonID, files)
    return files
  }

  /// Empties every chat's reply box of files and stops what still uploads, for a person who signs
  /// out: who signs in next must not find them.
  public func forgetReplyFiles() {
    for box in replyFiles.values { box.files.close() }
    replyFiles = [:]
  }

  /// Sends the chat's draft with its finished files and empties the composer; where `transcript`
  /// says the daemon can, it holds the reply when the terminal cannot take it. A refused send gives
  /// the words and files back, ahead of anything typed meanwhile. Nil when there is nothing to send,
  /// or when a file in the box has to be attached again, which the banner says; else a task that
  /// ends when the send has answered. `compose` builds the review page's message
  /// from the typed words, `record` records its chat before the first send,
  /// and `delivered` runs once the agent has the reply, and not for one the daemon holds.
  public func sendReply(
    session: Session, chatID: String, transcript: Transcript,
    compose: ((String) -> (message: String, giveBack: () -> Void))? = nil,
    record: (() async -> Bool)? = nil,
    delivered: (() async -> Void)? = nil
  ) -> Task<Void, Never>? {
    let text = replyDrafts[chatID, default: ""].trimmingCharacters(in: .whitespacesAndNewlines)
    let files = replyFiles(for: session, chatID: chatID)
    guard !files.isUploading else { return nil }
    if let missing = files.items.first(where: { if case .failed = $0.phase { true } else { false } }) {
      banner = Banner(text: "“\(missing.name)” is not attached. Attach it again or remove it, then send", isError: true)
      return nil
    }
    let taken = files.take()
    let ready = taken.compactMap { if case .ready(let value) = $0.phase { value } else { nil } }
    let composed = compose?(text) ?? (message: text, giveBack: {})
    guard !composed.message.isEmpty || !ready.isEmpty else { return nil }
    replyDrafts[chatID] = nil
    let message = files.sendsPaths ? LocalAttachments.message(paths: ready, text: composed.message) : composed.message
    let uploads = files.sendsPaths ? [] : ready
    let sent = taken.map(files.file)
    let entry = OutboxEntry(
      text: message, hasFiles: !uploads.isEmpty, messages: transcript.messages,
      original: OutboxEntry.Original(words: composed.message, files: sent))
    outbox[chatID, default: []].append(entry)
    sentFiles.keep(taken.map(\.url), of: entry.id, words: message, chatID: chatID, typed: files.sendsPaths)
    let holds = transcript.canHoldReplies && !ChatOutbox.isSwitchCommand(message)
    let refused = {
      self.outbox[chatID]?.removeAll { $0.id == entry.id }
      self.sentFiles.forget(entry.id)
      self.putBack(OutboxEntry.Original(words: text, files: sent), session: session, chatID: chatID)
      composed.giveBack()
    }
    return Task {
      guard await record?() ?? true else { return refused() }
      do {
        let outcome = try await router.current.sendMessage(
          sessionID: session.id, chatID: chatID, text: message, uploadIDs: uploads, shouldHoldIfBlocked: holds)
        switch outcome {
        case .held(let id):
          outbox[chatID] = ChatOutbox.held(outbox[chatID] ?? [], entry: entry.id, as: id)
          // The answer names the reply and no more; why it waits, or that it has gone, takes a read.
          Task { await readAgain(sessionID: session.id, chatID: chatID) }
        case .unconfirmed:
          await lostSend(entry.id, sessionID: session.id, chatID: chatID)
        case .delivered, .handled:
          say(outcome)
          outbox[chatID] = ChatOutbox.sent(outbox[chatID] ?? [], entry: entry.id)
          await delivered?()
        }
      } catch where holds && Self.isAnswerLost(error) {
        await lostSend(entry.id, sessionID: session.id, chatID: chatID)
      } catch {
        sayNotSent(error)
        refused()
      }
    }
  }

  /// The daemon may hold the reply or have typed it, so its words stay in the bubble.
  private func lostSend(_ entryID: UUID, sessionID: String, chatID: String) async {
    await readAgain(sessionID: sessionID, chatID: chatID)
    outbox[chatID] = ChatOutbox.lostSend(outbox[chatID] ?? [], entry: entryID)
  }

  /// Whether a failed call may still have reached the daemon, as one that timed out does.
  static func isAnswerLost(_ error: any Error) -> Bool {
    // What the iPhone would hold to send again was never delivered.
    guard HeldMessage.Reason(error) == nil else { return false }
    guard let error = error as? BackendError else { return true }
    return (error.kind == .offline || error.kind == .indefinite) && !UndeliveredReason.isCertain(error.message)
  }

  /// Returns words and files to a chat's composer, ahead of anything already there.
  private func putBack(_ original: OutboxEntry.Original, session: Session, chatID: String) {
    let joined = [original.words, replyDrafts[chatID, default: ""]].filter { !$0.isEmpty }.joined(separator: "\n\n")
    replyDrafts[chatID] = joined.isEmpty ? nil : joined
    guard let kept = replyFiles[chatID], kept.generation == router.generation, kept.daemonID != session.daemonID else {
      return replyFiles(for: session, chatID: chatID).restore(original.files)
    }
    // The session moved while the reply was out, and its uploads are on the machine it left.
    kept.files.restore(original.files.map { .missing(name: $0.name) })
  }

  /// Reads the transcript for where the chat's replies stand; false when the read failed. The chat
  /// shows only the transcripts it polls, so a reply whose turn this one has stays drawn until a
  /// poll brings that turn.
  @discardableResult
  private func readAgain(sessionID: String, chatID: String) async -> Bool {
    let askedAt = ContinuousClock.now
    guard let transcript = try? await router.current.transcript(sessionID: sessionID, chatID: chatID) else { return false }
    outbox[chatID] = ChatOutbox.track(outbox[chatID] ?? [], transcript, askedAt: askedAt)
    return true
  }

  /// Applies the transcript the chat shows, which was asked for at `askedAt`.
  public func readReplies(_ transcript: Transcript, chatID: String, askedAt: ContinuousClock.Instant) {
    let before = outbox[chatID] ?? []
    let after = ChatOutbox.read(before, transcript, askedAt: askedAt)
    if after != before { outbox[chatID] = after }
  }

  /// Settles the replies that left the daemon's queue and never showed as turns.
  public func forgetReplies(released: Set<String>, chatID: String, hasStopped: Bool = false) {
    outbox[chatID] = ChatOutbox.forget(outbox[chatID] ?? [], released: released, hasStopped: hasStopped)
  }

  /// The replies to draw under the transcript.
  public func shownReplies(_ chatID: String) -> [OutboxEntry] { (outbox[chatID] ?? []).filter(\.isShown) }

  private func reply(_ entryID: UUID, _ chatID: String) -> OutboxEntry? {
    outbox[chatID]?.first { $0.id == entryID && $0.isShown }
  }

  /// Takes back a held reply, or settles one nobody can account for. Take back and edit return its
  /// words and files to the composer; dismiss only clears it. A reply first seen in the queue may
  /// carry a teammate's files, which only they can send again, so taking it asks first.
  public func perform(
    _ action: ReplyNote.Action, on entryID: UUID, session: Session, chatID: String, isConfirmed: Bool = false
  ) async {
    guard let entry = reply(entryID, chatID) else { return }
    let held: HeldReply?
    switch entry.stage {
    case .held(let reply): held = reply
    case .unaccounted(let reply): held = reply
    case .left: return settle(entry, action, withdrawn: nil, session: session, chatID: chatID)
    default: return
    }
    if action != .dismiss, !isConfirmed, entry.original == nil, held?.attachments.isEmpty == false {
      confirm = Confirmation(
        title: "Take back this reply?",
        message: "Files someone else attached can\u{2019}t be sent again from here.", actionTitle: "Take back",
        isDestructive: true, isCancelDefault: true
      ) { [weak self] in
        await self?.perform(action, on: entryID, session: session, chatID: chatID, isConfirmed: true)
      }
      return
    }
    if let held {
      outbox[chatID] = ChatOutbox.takingBack(outbox[chatID] ?? [], entry: entryID)
      do {
        let withdrawn = try await router.current.withdrawHeldReply(sessionID: session.id, chatID: chatID, replyID: held.id)
        if withdrawn != nil || action == .dismiss {
          return settle(entry, action, withdrawn: withdrawn, session: session, chatID: chatID)
        }
      } catch {
        outbox[chatID] =
          Self.isAnswerLost(error)
          ? ChatOutbox.lostWithdrawal(outbox[chatID] ?? [], entry: entryID)
          : ChatOutbox.refusedWithdrawal(outbox[chatID] ?? [], of: entry)
        let isRead = await readAgain(sessionID: session.id, chatID: chatID)
        guard let now = reply(entryID, chatID) else { return }
        if isRead, action == .dismiss, now.isUnaccounted {
          return settle(now, action, withdrawn: nil, session: session, chatID: chatID)
        }
        return banner = Banner(text: error.localizedDescription, isError: true)
      }
      // It was not there. Words already in doubt are what the person asked for, so they are not
      // left to the transcript.
      guard entry.isUnaccounted else {
        return outbox[chatID] = ChatOutbox.withdrewNothing(outbox[chatID] ?? [], entry: entryID)
      }
      outbox[chatID] = ChatOutbox.lostWithdrawal(outbox[chatID] ?? [], entry: entryID)
    }
    let isRead = await readAgain(sessionID: session.id, chatID: chatID)
    guard let now = reply(entryID, chatID), now.isUnaccounted else { return }
    if action != .dismiss {
      guard isRead else { return banner = Banner(text: "Could not check the chat. Try again", isError: true) }
      // An agent at work records a reply it has queued only when it takes it up.
      guard !isAgentWorking(session.id, chatID) else {
        return banner = Banner(text: "The agent is working and may already have this reply. Try again when it is done", isError: true)
      }
    }
    settle(now, action, withdrawn: nil, session: session, chatID: chatID)
  }

  private func isAgentWorking(_ sessionID: String, _ chatID: String) -> Bool {
    let list = router.latest(.chats(sessionID), as: ChatList.self)?.value
    return list?.chats.first { $0.id == chatID }?.status == .working
  }

  /// Clears the bubble, and unless dismissed returns its words and files to the composer.
  /// `withdrawn` is the daemon's answer, which lists only the files it could make sendable again.
  private func settle(
    _ entry: OutboxEntry, _ action: ReplyNote.Action, withdrawn: HeldReply?, session: Session, chatID: String
  ) {
    outbox[chatID] = ChatOutbox.removing(outbox[chatID] ?? [], entry: entry.id)
    guard action != .dismiss else { return }
    sentFiles.forget(entry.id)
    var original =
      entry.original
      ?? OutboxEntry.Original(
        words: withdrawn.flatMap { $0.text.isEmpty ? nil : $0.text } ?? entry.text,
        files: (entry.attachments ?? []).map { .upload(id: $0.uploadID, name: $0.name) })
    if let withdrawn, !withdrawn.isSealed {
      let kept = Set(withdrawn.attachments.map(\.uploadID))
      original.files = original.files.map { file in
        if case .upload(let id, let name) = file, !kept.contains(id) { .missing(name: name) } else { file }
      }
    }
    putBack(original, session: session, chatID: chatID)
  }
}
