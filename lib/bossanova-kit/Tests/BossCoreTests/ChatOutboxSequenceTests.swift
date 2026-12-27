import Foundation
import Testing

@testable import BossCore

/// Random orders of sends, holds, take backs, lost answers and late reads, each checked against
/// where the replies really are.
@Suite struct ChatOutboxSequenceTests {
  /// `CHAT_OUTBOX_SEQUENCES` runs more of them.
  static let sequences = ProcessInfo.processInfo.environment["CHAT_OUTBOX_SEQUENCES"].flatMap(Int.init) ?? 2_000

  @Test("Every reply is in one place whatever order answers and reads come in @chat.AC536004")
  func everyReplyIsInOnePlace() {
    var failures: [String] = []
    for seed in 0..<Self.sequences {
      var chat = SimulatedChat(seed: UInt64(seed))
      for _ in 0..<60 where chat.problem == nil { chat.step() }
      if chat.problem == nil { chat.settle() }
      if let problem = chat.problem { failures.append("seed \(seed): \(problem)\n  \(chat.log.joined(separator: "; "))") }
    }
    #expect(failures.isEmpty, "\(failures.count) of \(Self.sequences) went wrong, first \(failures.first ?? "")")
  }
}

/// One daemon and one Mac that sends four replies with different words.
private struct SimulatedChat {
  /// Where a sent reply really is.
  enum Place { case typed, held(String), refused, neverArrived, takenBack }

  struct Sent {
    let entry: UUID
    let words: String
    let isAnswerLost: Bool
    /// Nil until it arrives.
    var place: Place?
    /// What the daemon answers, fixed when it arrives.
    var answer: Place?
    var isAnswered = false
  }

  struct Withdrawal {
    let entry: OutboxEntry
    let id: String
    let taken: HeldReply?
    let isRefused, isAnswerLost: Bool
  }

  private var random: SplitMix
  private var clock = Date(timeIntervalSince1970: 1_800_000_000)
  private var turns: [ChatMessage] = []
  /// Typed, and not recorded as turns yet.
  private var typed: [String] = []
  private var queue: [HeldReply] = []
  private var heldCount = 0
  private var sent: [Sent] = []
  /// The daemon reads the queue after the messages, so it can list a reply sent since the read was asked for.
  private var reads: [(messages: [ChatMessage], queue: [HeldReply]?, askedAt: ContinuousClock.Instant)] = []
  private var withdrawal: Withdrawal?

  private var shown = Transcript(canHoldReplies: true)
  private var outbox: [OutboxEntry] = []
  private var composer: [String] = []
  private(set) var log: [String] = []
  private(set) var problem: String?

  init(seed: UInt64) { random = SplitMix(state: seed) }

  private var truth: Transcript { Transcript(messages: turns, heldReplies: queue, canHoldReplies: true) }

  private mutating func isOne(in count: Int) -> Bool { Int.random(in: 0..<count, using: &random) == 0 }

  mutating func step() {
    switch Int.random(in: 0..<13, using: &random) {
    case 0: send()
    case 1, 2: if let next = sent.firstIndex(where: { $0.place == nil }) { arrive(next) }
    case 3:
      let open = sent.indices.filter { !sent[$0].isAnswered && sent[$0].place != nil }
      if let next = open.randomElement(using: &random) { answer(next) }
    case 4:
      reads.append((turns, nil, .now))
      log.append("ask")
    case 5, 6: if !reads.isEmpty { land() }
    case 7: record()
    case 8, 9: deliver()
    case 10: takeBack()
    case 11: listQueue()
    default: finishTakeBack()
    }
    for reply in sent where outbox.count(where: { $0.isShown && $0.text == reply.words }) > 1 {
      problem = "\(reply.words) is drawn twice"
    }
  }

  private mutating func send() {
    guard sent.count < 4, sent.allSatisfy(\.isAnswered) else { return }
    let words = ["a", "b", "c", "d"][sent.count]
    let entry = OutboxEntry(text: words, hasFiles: false, messages: shown.messages)
    outbox.append(entry)
    let isLost = isOne(in: 3)
    let neverArrives = isLost && isOne(in: 2)
    sent.append(Sent(entry: entry.id, words: words, isAnswerLost: isLost, place: neverArrives ? .neverArrived : nil))
    log.append("send \(words)")
  }

  private mutating func arrive(_ at: Int) {
    let words = sent[at].words
    if queue.contains(where: { $0.state != .failed }) || isOne(in: 2) {
      clock += 1
      heldCount += 1
      let id = "h\(heldCount)"
      queue.append(HeldReply(id: id, text: words, reason: "The agent is waiting on a prompt", createdAt: clock))
      sent[at].place = .held(id)
    } else if !sent[at].isAnswerLost, isOne(in: 5) {
      sent[at].place = .refused
    } else {
      typed.append(words)
      sent[at].place = .typed
    }
    sent[at].answer = sent[at].place
    log.append("arrive \(words) \(sent[at].place!)")
  }

  private mutating func answer(_ at: Int) {
    let reply = sent[at]
    sent[at].isAnswered = true
    log.append("answer \(reply.words)\(reply.isAnswerLost ? " lost" : "")")
    guard !reply.isAnswerLost else {
      readAgain()
      return outbox = ChatOutbox.lostSend(outbox, entry: reply.entry)
    }
    switch reply.answer {
    case .typed: outbox = ChatOutbox.sent(outbox, entry: reply.entry)
    case .held(let id):
      outbox = ChatOutbox.held(outbox, entry: reply.entry, as: id)
      readAgain()
    default:
      outbox.removeAll { $0.id == reply.entry }
      composer.append(reply.words)
    }
  }

  private mutating func readAgain() { outbox = ChatOutbox.track(outbox, truth, askedAt: .now) }

  private mutating func land() {
    let read = reads.removeFirst()
    shown = Transcript(messages: read.messages, heldReplies: read.queue ?? queue, canHoldReplies: true)
    outbox = ChatOutbox.read(outbox, shown, askedAt: read.askedAt)
    log.append("land")
  }

  private mutating func listQueue() {
    guard let next = reads.firstIndex(where: { $0.queue == nil }) else { return }
    reads[next].queue = queue
    log.append("list")
  }

  private mutating func record() {
    guard !typed.isEmpty else { return }
    clock += 1
    let words = typed.removeFirst()
    turns.append(ChatMessage(id: turns.count, role: .user, text: words, timestamp: clock.formatted(.iso8601)))
    log.append("turn \(words)")
  }

  /// Takes the oldest reply in the queue one step on.
  private mutating func deliver() {
    guard let at = queue.firstIndex(where: { $0.state != .failed }) else { return }
    if queue[at].state == .waiting {
      queue[at].state = .delivering
    } else if isOne(in: 6) {
      queue[at].state = .failed
    } else {
      let reply = queue.remove(at: at)
      typed.append(reply.text)
      move(reply.id, to: .typed)
      return log.append("typed \(reply.id)")
    }
    log.append("\(queue[at].state) \(queue[at].id)")
  }

  private mutating func move(_ id: String, to place: Place) {
    for at in sent.indices { if case .held(id) = sent[at].place { sent[at].place = place } }
  }

  private mutating func takeBack() {
    let offered = outbox.first {
      if case .held(let reply) = $0.stage { reply.state == .waiting || reply.state == .failed } else { false }
    }
    guard withdrawal == nil, let entry = offered, let id = entry.heldReplyID else { return }
    outbox = ChatOutbox.takingBack(outbox, entry: entry.id)
    let at = queue.firstIndex { $0.id == id }
    let isRefused = at.map { queue[$0].state == .delivering } ?? false
    var taken: HeldReply?
    if let at, !isRefused {
      taken = queue.remove(at: at)
      move(id, to: .takenBack)
    }
    withdrawal = Withdrawal(entry: entry, id: id, taken: taken, isRefused: isRefused, isAnswerLost: isOne(in: 4))
    log.append("take back \(id)")
  }

  private mutating func finishTakeBack() {
    guard let done = withdrawal else { return }
    withdrawal = nil
    log.append("answer take back \(done.id)\(done.isAnswerLost ? " lost" : "")")
    let entry = done.entry.id
    if done.isAnswerLost {
      outbox = ChatOutbox.lostWithdrawal(outbox, entry: entry)
    } else if done.isRefused {
      outbox = ChatOutbox.refusedWithdrawal(outbox, of: done.entry)
    } else if let taken = done.taken {
      composer.append(taken.text)
      return outbox = ChatOutbox.removing(outbox, entry: entry)
    } else {
      outbox = ChatOutbox.withdrewNothing(outbox, entry: entry)
    }
    readAgain()
  }

  /// Lets everything under way finish, then says what is wrong with what is drawn.
  mutating func settle() {
    for at in sent.indices where sent[at].place == nil { arrive(at) }
    for at in sent.indices where !sent[at].isAnswered { answer(at) }
    finishTakeBack()
    while !typed.isEmpty { record() }
    while !reads.isEmpty { land() }
    for _ in 0..<2 {
      outbox = ChatOutbox.read(outbox, truth, askedAt: .now)
      let released = outbox.compactMap { if case .released(let reply) = $0.stage { reply.id } else { nil } }
      outbox = ChatOutbox.forget(outbox, released: Set(released))
    }
    for reply in sent {
      let drawn = outbox.filter { $0.isShown && $0.text == reply.words }
      let isWaiting = drawn.contains { if case .held = $0.stage { true } else { false } }
      switch reply.place {
      case .held where drawn.count == 1 && isWaiting, .neverArrived where drawn.count == 1 && !isWaiting: continue
      case .typed where drawn.isEmpty, .refused where drawn.isEmpty: continue
      // Its words are in the composer, or in the chat when nobody heard that they were taken back.
      case .takenBack where drawn.count + composer.count(where: { $0 == reply.words }) == 1 && !isWaiting: continue
      default: problem = "\(reply.words) is \(reply.place!) and drawn as \(drawn.map(\.stage))"
      }
    }
  }
}

private struct SplitMix: RandomNumberGenerator {
  var state: UInt64

  mutating func next() -> UInt64 {
    state &+= 0x9E37_79B9_7F4A_7C15
    var mixed = state
    mixed = (mixed ^ (mixed >> 30)) &* 0xBF58_476D_1CE4_E5B9
    mixed = (mixed ^ (mixed >> 27)) &* 0x94D0_49BB_1331_11EB
    return mixed ^ (mixed >> 31)
  }
}
