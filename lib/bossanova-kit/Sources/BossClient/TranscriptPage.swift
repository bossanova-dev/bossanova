import BossCore
import BossProto
import Synchronization

/// What bossd and bosso both answer a transcript read with.
public protocol TranscriptResponse {
  var messages: [Bossanova_V1_ChatMessage] { get }
  var exists: Bool { get }
  var reason: String { get }
  var heldReplies: [Bossanova_V1_HeldReply] { get }
  var canHoldReplies: Bool { get }
  var hasSealedBody: Bool { get }
  var revision: String { get }
  var droppedMessageCount: Int32 { get }
  var keptMessageCount: Int32 { get }
  var agentOptions: [Bossanova_V1_ChatAgentOption] { get }
  var agentLimit: Bossanova_V1_ChatAgentLimit { get }
  var hasAgentLimit: Bool { get }
  var hasAgentTurns_p: Bool { get }
}

extension Bossanova_V1_GetChatTranscriptResponse: TranscriptResponse {}
extension Bossanova_V1_ProxyGetChatTranscriptResponse: TranscriptResponse {}

/// A chat's transcript with what the next read needs to be sent only what is new.
public struct TranscriptPage: Sendable {
  /// How long the chat's computer may hold a read while nothing is new, as on the web.
  public static let holdMilliseconds: Int32 = 20_000
  static let hold: Duration = .milliseconds(Int(holdMilliseconds))

  public let transcript: Transcript
  /// Names this answer to the chat's computer. Empty when it cannot say what changed since, which is
  /// also so of an answer this device could not open: the whole transcript is then read each time.
  public let revision: String
  /// Other agents write in this chat, and its computer can fold what they say to each other.
  public let hasAgentTurns: Bool
  private let messages: [Bossanova_V1_ChatMessage]

  public init(_ transcript: Transcript) { self.init(transcript, revision: "", hasAgentTurns: false, messages: []) }

  private init(_ transcript: Transcript, revision: String, hasAgentTurns: Bool, messages: [Bossanova_V1_ChatMessage]) {
    (self.transcript, self.revision, self.hasAgentTurns, self.messages) = (transcript, revision, hasAgentTurns, messages)
  }

  /// The transcript once `r`, the answer to a read that named `last`, is added to it.
  public init(_ r: some TranscriptResponse, after last: TranscriptPage? = nil) {
    if r.hasSealedBody {
      self.init(
        Transcript(
          messages: [], exists: false,
          reason: "This transcript is end-to-end encrypted. \(ThisDevice.subject) can read it once it is a verified device."))
      return
    }
    if let last, !last.revision.isEmpty, r.revision == last.revision {
      self = last
      return
    }
    let kept = last?.messages.dropFirst(Int(r.droppedMessageCount)).prefix(Int(r.keptMessageCount)) ?? []
    let messages = kept + r.messages
    var transcript = Transcript(
        messages: messages.enumerated().map { ChatMessage(index: $0.offset, $0.element) }, exists: r.exists,
        reason: PlainErrors.emptyChat(r.reason), heldReplies: r.heldReplies.map { HeldReply($0) },
        canHoldReplies: r.canHoldReplies)
    transcript.agentOptions = r.agentOptions.map(ChatAgentOption.init)
    transcript.agentLimit = r.hasAgentLimit ? ChatAgentLimit(r.agentLimit) : nil
    self.init(transcript, revision: r.revision, hasAgentTurns: r.hasAgentTurns_p, messages: Array(messages))
  }
}

/// The chats other agents write in. Each stretch between agents is asked for folded, but only once an
/// answer said that there are some: the field that asks is signed, and a server that does not know it
/// refuses the signature.
public final class SharedChats: Sendable {
  private let ids = Mutex<Set<String>>([])

  public init() {}

  /// Reads the chat's next page: folded where agents write, and again at once when the answer is the
  /// first to say so.
  public func read(
    _ chatID: String, after last: TranscriptPage?, page: (_ last: TranscriptPage?, _ isFolded: Bool) async throws -> TranscriptPage
  ) async throws -> TranscriptPage {
    let isFolded = ids.withLock { $0.contains(chatID) }
    let answer = try await page(last, isFolded)
    guard answer.hasAgentTurns, !isFolded else { return answer }
    ids.withLock { _ = $0.insert(chatID) }
    return try await page(nil, true)
  }
}
