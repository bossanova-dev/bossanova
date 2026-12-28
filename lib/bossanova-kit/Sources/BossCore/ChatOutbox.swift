import Foundation

/// A file a reply carries, as the composer can name it again.
public enum ReplyFile: Sendable, Equatable {
  /// A file on this Mac, typed into the agent as its path.
  case path(String)
  /// A file the cloud already holds.
  case upload(id: String, name: String)
  /// A file its machine no longer has, which only a person can attach again.
  case missing(name: String)

  public var name: String {
    switch self {
    case .path(let path): URL(fileURLWithPath: path).lastPathComponent
    case .upload(_, let name), .missing(let name): name
    }
  }
}

/// A reply the chat shows that its transcript does not have yet, as the web's `chatOutbox.ts`: one
/// sent from here, or one the daemon holds. The agent records a reply only when it takes it up,
/// which can be after it finishes its turn, so the reply shows from the moment it is sent.
public struct OutboxEntry: Sendable, Equatable, Identifiable {
  public enum Stage: Sendable, Equatable {
    /// The send has not answered.
    case sending
    /// The agent has it, or may have.
    case sent
    /// The daemon keeps it.
    case held(HeldReply)
    /// The person is taking it back.
    case takingBack(HeldReply)
    /// The daemon no longer lists it: delivered, or taken back on another device.
    case released(HeldReply)
    /// Nobody can say whether the agent has it: an answer was lost, or it left the queue without
    /// showing as a turn. Nil for a send that never learned its held id.
    case unaccounted(HeldReply?)
    /// It left the queue of a chat that has stopped: moved with an account switch, taken back
    /// elsewhere, or typed into an agent then stopped by hand, which nothing here can tell apart.
    case left(HeldReply)
    /// Not drawn: its turn shows, or its words went back to the composer. Remembered so a read asked
    /// for earlier does not bring it back.
    case gone(String)
  }

  /// What this device put in the composer, which a take back returns whole.
  public struct Original: Sendable, Equatable {
    public var words: String
    public var files: [ReplyFile]

    public init(words: String, files: [ReplyFile] = []) {
      self.words = words
      self.files = files
    }
  }

  public let id: UUID
  public private(set) var text: String
  /// The uploads that went with it; nil when some did and the sender did not say which.
  public private(set) var attachments: [HeldReply.Attachment]?
  /// The person's turns with these words that are not this reply, so the same words sent twice each
  /// wait for their own turn.
  var seen: Set<String>
  /// When the newest message known to come before this reply was written, by its computer's clock;
  /// nil until a read says. A turn written later came after it.
  var since: Date?
  public private(set) var stage: Stage = .sending
  /// When what `stage` says was learned. A read asked for before then says nothing about it.
  public private(set) var asOf: ContinuousClock.Instant
  /// When the send began, or a read first listed a reply that is not from here. A read asked for
  /// since then may list it however late its answer comes. One asked for before may too, because the
  /// daemon reads its queue last, but it cannot tell this reply from an earlier one with the same words.
  private let sentAt: ContinuousClock.Instant
  /// Nil for a reply first seen in the daemon's queue.
  public let original: Original?
  /// The person asked for its words and the daemon no longer had them.
  fileprivate(set) var isAskedBack = false

  public init(text: String, hasFiles: Bool, messages: [ChatMessage], original: Original? = nil) {
    id = UUID()
    self.text = text
    let named = (original?.files ?? []).compactMap { file -> HeldReply.Attachment? in
      if case .upload(let id, let name) = file { .init(uploadID: id, name: name) } else { nil }
    }
    attachments = hasFiles && named.isEmpty ? nil : named
    self.original = original ?? Original(words: text)
    sentAt = .now
    asOf = sentAt
    seen = []
    seen = Set(turns(in: messages).map(\.mark))
    since = Self.newest(messages)
  }

  init(adopting reply: HeldReply, messages: [ChatMessage], askedAt: ContinuousClock.Instant) {
    id = UUID()
    text = reply.text
    attachments = reply.attachments
    original = nil
    stage = .held(reply)
    sentAt = askedAt
    asOf = askedAt
    seen = []
    // A turn recorded after the reply was accepted may be this one, so it is not counted as seen.
    let earlier = messages.filter { message in
      guard let created = reply.createdAt, let said = TranscriptFolding.time(message.timestamp) else { return true }
      return said < created
    }
    seen = Set(turns(in: earlier).map(\.mark))
    since = reply.createdAt ?? Self.newest(earlier)
  }

  static func newest(_ messages: some Sequence<ChatMessage>) -> Date? {
    messages.compactMap { TranscriptFolding.time($0.timestamp) }.max()
  }

  /// Whether the reply came before what the person said at `time`. One still to be typed did not.
  func isOvertaken(by time: Date) -> Bool {
    let hasLeft =
      switch stage {
      case .sent, .released, .unaccounted, .left: true
      case .held(let reply): reply.state == .unconfirmed
      case .sending, .takingBack, .gone: false
      }
    return hasLeft && since.map { time > $0 } ?? false
  }

  public var heldReplyID: String? {
    switch stage {
    case .sending, .sent: nil
    case .held(let reply), .takingBack(let reply), .released(let reply), .left(let reply): reply.id
    case .unaccounted(let reply): reply?.id
    case .gone(let id): id
    }
  }

  public var isShown: Bool { if case .gone = stage { false } else { true } }

  /// Any other reply has the better claim to a turn or a listing with the same words.
  public var isUnaccounted: Bool {
    switch stage {
    case .unaccounted, .left: true
    default: false
    }
  }

  /// Only a reply first seen in the queue can be one: this device cannot open its sealed words.
  var isUnreadable: Bool { original == nil && text.isEmpty && attachments?.isEmpty == true }

  func moved(to next: Stage, asOf: ContinuousClock.Instant = .now) -> OutboxEntry {
    var moved = self
    moved.stage = next
    moved.isAskedBack = false
    moved.asOf = asOf
    if original == nil, case .held(let reply) = next { (moved.text, moved.attachments) = (reply.text, reply.attachments) }
    return moved
  }

  /// The daemon typed it without queueing it, so a reply any read lists with these words is another.
  func answeredSent() -> OutboxEntry { moved(to: .sent, asOf: sentAt) }

  /// A message this device kept back and has sent now, after all that was said since it was written.
  func sentLate() -> OutboxEntry {
    var sent = answeredSent()
    sent.since = nil
    return sent
  }

  /// The turns with this reply's words. A turn is marked by when it was said, because the transcript
  /// drops its oldest turns as new ones come; one that does not say is marked by its place.
  func turns(in messages: [ChatMessage]) -> [(offset: Int, mark: String)] {
    messages.enumerated()
      .filter { $0.element.role == .user && RecordedReply.matches($0.element.text, words: text, attachments: attachments) }
      .enumerated()
      .map { ($1.offset, $1.element.timestamp.isEmpty ? "\($0)" : $1.element.timestamp) }
  }

  /// Whether a new turn with these words would be this reply. `listed` is what the read that brought
  /// the turn says of the queue: a turn that shows while the reply still waits, or has failed, was
  /// typed by someone else. Nil when that read was asked for too early to say, or could not see the queue.
  func isAwaitingTurn(listed: [HeldReply]?, askedAt: ContinuousClock.Instant) -> Bool? {
    switch stage {
    case .sending, .unaccounted(nil): askedAt < sentAt ? nil : true
    case .sent, .released, .unaccounted, .left: true
    case .held(let reply), .takingBack(let reply):
      if let listed, askedAt >= asOf { listed.first { $0.id == reply.id }.map { $0.state == .delivering } ?? true } else { nil }
    case .gone: false
    }
  }

  /// The entry after a read asked for at `askedAt` that lists its reply as `listing`, or does not
  /// list it; nil when it is to be forgotten.
  func after(_ listing: HeldReply?, askedAt: ContinuousClock.Instant) -> OutboxEntry? {
    guard askedAt > asOf else { return self }
    let next: Stage
    switch (stage, listing) {
    case (.gone, nil):
      return askedAt > asOf.advanced(by: ChatOutbox.longestRead) ? nil : self
    case (.gone, let reply?):
      // The turn it was taken for was someone else's: the daemon has not typed it.
      guard reply.state == .waiting || reply.state == .failed else { return self }
      next = .held(reply)
    case (.takingBack(let was), let reply?): next = .takingBack(reply.keepingWords(of: was))
    case (.held(let was), let reply?), (.released(let was), let reply?), (.unaccounted(let was?), let reply?), (.left(let was), let reply?):
      next = .held(reply.keepingWords(of: was))
    case (.held(let was), nil): next = Self.unlisted(was)
    default: return self
    }
    if original == nil, case .unaccounted = next { return nil }
    return next == stage ? self : moved(to: next, asOf: askedAt)
  }

  /// Where a reply the daemon no longer has stands. It never sends one that failed or that it could
  /// not confirm, so that one was not delivered since: it was taken back or dismissed elsewhere.
  static func unlisted(_ reply: HeldReply) -> Stage {
    switch reply.state {
    case .waiting, .delivering: .released(reply)
    case .failed, .unconfirmed: .unaccounted(reply)
    }
  }

  /// Whether a read asked for at `askedAt` that lists `reply` shows it to be this one, whose held id
  /// no answer has said. Nil when that read was asked for too early to say.
  func isSending(_ reply: HeldReply, askedAt: ContinuousClock.Instant) -> Bool? {
    switch stage {
    case .sending, .unaccounted(nil): break
    // Its turn showed in a read asked for at `asOf`. Only one asked for earlier can still list it.
    case .sent where askedAt < asOf: break
    default: return false
    }
    guard attachments.map({ $0.map(\.uploadID) == reply.attachments.map(\.uploadID) }) ?? !reply.attachments.isEmpty,
      text.trimmingCharacters(in: .whitespacesAndNewlines) == reply.text.trimmingCharacters(in: .whitespacesAndNewlines)
    else { return false }
    return askedAt > sentAt ? true : nil
  }
}

/// As the iPhone keeps it on disk inside a `HeldMessage`, which was never sent, so there is no stage
/// to save. Earlier versions kept a count in `seen`, which says nothing about which turns those were.
extension OutboxEntry: Codable {
  private enum CodingKeys: String, CodingKey { case id, text, hasFiles, seen }

  public init(from decoder: any Decoder) throws {
    let saved = try decoder.container(keyedBy: CodingKeys.self)
    id = try saved.decode(UUID.self, forKey: .id)
    text = try saved.decode(String.self, forKey: .text)
    attachments = try saved.decode(Bool.self, forKey: .hasFiles) ? nil : []
    seen = (try? saved.decode(Set<String>.self, forKey: .seen)) ?? []
    sentAt = .now
    asOf = sentAt
    original = Original(words: text)
  }

  public func encode(to encoder: any Encoder) throws {
    var saved = encoder.container(keyedBy: CodingKeys.self)
    try saved.encode(id, forKey: .id)
    try saved.encode(text, forKey: .text)
    try saved.encode(attachments != [], forKey: .hasFiles)
    try saved.encode(seen, forKey: .seen)
  }
}

public enum ChatOutbox {
  /// How long a reply that left the queue may take to show as a turn before it is taken to have
  /// been taken back elsewhere.
  public static let releasedGrace: Duration = .seconds(20)
  /// No read of a transcript takes longer to answer.
  static let longestRead: Duration = .seconds(60)

  /// The replies to draw with `transcript`, which was asked for at `askedAt`.
  public static func read(
    _ outbox: [OutboxEntry], _ transcript: Transcript, askedAt: ContinuousClock.Instant
  ) -> [OutboxEntry] {
    guard !transcript.isAwaitingAnswer else { return outbox }
    return settle(
      queue(outbox, transcript, askedAt: askedAt), with: transcript.messages, listed: transcript.queue, askedAt: askedAt)
  }

  /// `read` for a transcript the chat does not show yet: a reply whose turn has come is drawn until
  /// the chat shows that turn, and one nobody could account for is then known to be sent.
  public static func track(
    _ outbox: [OutboxEntry], _ transcript: Transcript, askedAt: ContinuousClock.Instant
  ) -> [OutboxEntry] {
    let queued = queue(outbox, transcript, askedAt: askedAt)
    let waiting = Set(
      settle(queued, with: transcript.messages, listed: transcript.queue, askedAt: askedAt).filter(\.isShown).map(\.id))
    return queued.map { entry in
      switch entry.stage {
      case .sending, .unaccounted, .left: waiting.contains(entry.id) ? entry : entry.moved(to: .sent, asOf: askedAt)
      default: entry
      }
    }
  }

  /// Where each reply stands in the queue that `transcript` lists.
  private static func queue(
    _ outbox: [OutboxEntry], _ transcript: Transcript, askedAt: ContinuousClock.Instant
  ) -> [OutboxEntry] {
    guard let replies = transcript.queue else { return outbox }
    let known = Set(outbox.compactMap(\.heldReplyID))
    var out = outbox.compactMap { entry in
      entry.heldReplyID == nil ? entry : entry.after(replies.first { $0.id == entry.heldReplyID }, askedAt: askedAt)
    }
    for reply in replies where !known.contains(reply.id) {
      let claims = out.indices.filter { out[$0].isSending(reply, askedAt: askedAt) == true }
      if let at = claims.first(where: { !out[$0].isUnaccounted }) ?? claims.first {
        // A read can list a reply before its send has answered with the id.
        out[at] = out[at].moved(to: .held(reply), asOf: askedAt)
      } else if !out.contains(where: { $0.isSending(reply, askedAt: askedAt) == nil }) {
        // The next read says whether a reply that could be one sent from here is another.
        out.append(OutboxEntry(adopting: reply, messages: transcript.messages, askedAt: askedAt))
      }
    }
    return out
  }

  /// Where to draw `replies` among `blocks`. A reply waits at the end until something the person said
  /// after it shows, and then stands above that block: an agent can record a reply in words nothing
  /// here knows for its own, and it must not stay under all that is said later.
  public static func placed(
    _ replies: [OutboxEntry], among blocks: [TranscriptBlock]
  ) -> (above: [TranscriptBlock.ID: [OutboxEntry]], atEnd: [OutboxEntry]) {
    guard !replies.isEmpty else { return ([:], []) }
    let turns = TranscriptFolding.turns(blocks)
    var above: [TranscriptBlock.ID: [OutboxEntry]] = [:]
    var atEnd: [OutboxEntry] = []
    for reply in replies {
      if let next = turns.first(where: { $0.at.map(reply.isOvertaken) ?? false }) {
        above[next.key, default: []].append(reply)
      } else {
        atEnd.append(reply)
      }
    }
    return (above, atEnd)
  }

  /// The replies the transcript still has to show, for a chat whose replies are never held.
  public static func reconcile(_ outbox: [OutboxEntry], with messages: [ChatMessage]) -> [OutboxEntry] {
    settle(outbox, with: messages, listed: [], askedAt: .now)
  }

  /// Gives each new turn to the oldest reply waiting for it, which leaves; one nobody can account
  /// for takes only a turn that no other reply is waiting for. Every other turn that a
  /// reply left behind could be mistaken for counts as seen, so settling again changes nothing.
  private static func settle(
    _ outbox: [OutboxEntry], with messages: [ChatMessage], listed: [HeldReply]?, askedAt: ContinuousClock.Instant
  ) -> [OutboxEntry] {
    var taken: Set<Int> = []
    var settled: [UUID: Date?] = [:]
    for entry in outbox.filter({ !$0.isUnaccounted }) + outbox.filter(\.isUnaccounted) {
      guard entry.isAwaitingTurn(listed: listed, askedAt: askedAt) == true,
        let turn = entry.turns(in: messages).first(where: { !entry.seen.contains($0.mark) && !taken.contains($0.offset) })
      else { continue }
      taken.insert(turn.offset)
      settled[entry.id] = .some(TranscriptFolding.time(messages[turn.offset].timestamp))
    }
    let newest = OutboxEntry.newest(messages)
    var sentBefore: Date?
    return outbox.compactMap { entry in
      var kept = entry
      if let own = settled[entry.id] {
        sentBefore = [sentBefore, own].compactMap(\.self).max()
        guard let id = entry.heldReplyID else { return nil }
        kept = entry.moved(to: .gone(id))
      }
      let isAnothers = kept.isAwaitingTurn(listed: listed, askedAt: askedAt) == false
      kept.since = [entry.since ?? newest, sentBefore, isAnothers ? newest : nil].compactMap(\.self).max()
      kept.seen.formUnion(entry.turns(in: messages).filter { isAnothers || taken.contains($0.offset) }.map(\.mark))
      return kept
    }
  }

  /// The send answered that the daemon keeps the reply as `heldID`.
  public static func held(_ outbox: [OutboxEntry], entry id: UUID, as heldID: String) -> [OutboxEntry] {
    // A read may have listed it first, as a reply of its own or as a lost one with the same words.
    // That reading moves to this entry, and the lost one is lost again.
    let listed = outbox.first { $0.id != id && $0.heldReplyID == heldID }?.stage
    return outbox.compactMap { entry in
      guard entry.id == id else {
        guard entry.heldReplyID == heldID else { return entry }
        return entry.original == nil ? nil : entry.moved(to: .unaccounted(nil))
      }
      if let listed { return entry.moved(to: listed) }
      return entry.heldReplyID == heldID ? entry : entry.moved(to: .held(HeldReply(id: heldID, text: entry.text)))
    }
  }

  /// The send answered that the agent has the reply, which was never queued.
  public static func sent(_ outbox: [OutboxEntry], entry id: UUID) -> [OutboxEntry] {
    outbox.map { $0.id == id ? $0.answeredSent() : $0 }
  }

  /// A message the iPhone kept back and has sent now.
  public static func sentLate(_ entry: OutboxEntry) -> OutboxEntry { entry.sentLate() }

  public static func takingBack(_ outbox: [OutboxEntry], entry id: UUID) -> [OutboxEntry] {
    moving(outbox, id) { stage in
      switch stage {
      case .held(let reply), .unaccounted(let reply?): .takingBack(reply)
      default: stage
      }
    }
  }

  /// The withdrawal found nothing: the reply had already left the queue, delivered or taken back
  /// elsewhere, so the next turns or the grace settle it.
  public static func withdrewNothing(_ outbox: [OutboxEntry], entry id: UUID) -> [OutboxEntry] {
    outbox.map { entry in
      guard entry.id == id, case .takingBack(let reply) = entry.stage else { return entry }
      var gone = entry.moved(to: OutboxEntry.unlisted(reply))
      gone.isAskedBack = true
      return gone
    }
  }

  /// The withdrawal was refused, so the reply stands where `entry` had it before.
  public static func refusedWithdrawal(_ outbox: [OutboxEntry], of entry: OutboxEntry) -> [OutboxEntry] {
    moving(outbox, entry.id) { stage in
      if case .takingBack = stage { entry.stage } else { stage }
    }
  }

  /// The send's answer was lost. A read that has already claimed the reply knows better.
  public static func lostSend(_ outbox: [OutboxEntry], entry id: UUID) -> [OutboxEntry] {
    moving(outbox, id) { stage in
      if case .sending = stage { .unaccounted(nil) } else { stage }
    }
  }

  /// The withdrawal's answer was lost, or it found nothing of a reply already in doubt.
  public static func lostWithdrawal(_ outbox: [OutboxEntry], entry id: UUID) -> [OutboxEntry] {
    moving(outbox, id) { stage in
      if case .takingBack(let reply) = stage { .unaccounted(reply) } else { stage }
    }
  }

  /// The replies that left the queue and never showed as turns. One this device sent stays, saying
  /// nobody can tell; one only ever seen in the queue is dropped, and a later listing brings it back.
  /// A chat that has stopped cannot be sending, so there each says it is no longer waiting, unless it
  /// is from here and the daemon had begun to type it or its words were asked back.
  public static func forget(_ outbox: [OutboxEntry], released ids: Set<String>, hasStopped: Bool = false) -> [OutboxEntry] {
    outbox.compactMap { entry in
      guard case .released(let reply) = entry.stage, ids.contains(reply.id) else { return entry }
      if hasStopped, entry.original == nil || (reply.state == .waiting && !entry.isAskedBack) { return entry.moved(to: .left(reply)) }
      return entry.original == nil ? nil : entry.moved(to: .unaccounted(reply))
    }
  }

  /// The reply's words went back to the composer, or the person dismissed it.
  public static func removing(_ outbox: [OutboxEntry], entry id: UUID) -> [OutboxEntry] {
    outbox.compactMap { entry in
      guard entry.id == id else { return entry }
      return entry.heldReplyID.map { entry.moved(to: .gone($0)) }
    }
  }

  private static func moving(
    _ outbox: [OutboxEntry], _ id: UUID, _ next: (OutboxEntry.Stage) -> OutboxEntry.Stage
  ) -> [OutboxEntry] {
    outbox.map { entry in
      guard entry.id == id else { return entry }
      let moved = next(entry.stage)
      return moved == entry.stage ? entry : entry.moved(to: moved)
    }
  }

  /// A one-line account switch is the daemon's to act on, never to hold
  /// (`chatcontrol.ParseSwitch`).
  public static func isSwitchCommand(_ text: String) -> Bool {
    let line = text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !line.contains(where: \.isNewline) else { return false }
    let words = line.split(whereSeparator: \.isWhitespace)
    return words.first == "/switch" || words.prefix(2) == ["/boss", "switch"]
  }
}
