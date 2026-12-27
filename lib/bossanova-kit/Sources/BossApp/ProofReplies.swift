import BossCore
import Foundation
import Observation

/// What the replies pane and the frame share: the draft, whether the page's highlight helper
/// answered, and the latest notice.
@MainActor
@Observable
public final class ProofReplies {
  public enum Helper { case waiting, ready, missing }

  public init() {}

  public var draft = ReplyDraft()
  public var helper = Helper.waiting
  public var notice: String?
  /// The chat a first Send recorded, until the chat list names it.
  public var recordedChatID: String?
  /// The picture being marked up, which the reader asked for or is editing.
  public var marking: MarkedPicture?
  /// Marked pictures that go with the next Send.
  public var pictures: [MarkedPicture] = []
  @ObservationIgnored public var lastQuote = Date.distantPast
  @ObservationIgnored public var post: (([String: Any]) -> Void)?

  public static let unfocused =
    "Ignored a quote the review page sent while you were not using it. Highlight the text yourself to reply to it."
  public static let burst = "Ignored quotes that arrived faster than anyone can highlight."
  public static let full = "This draft holds \(ReplyDraft.maxQuotes) quotes. Send or remove some first."

  public static let pictureFailed = "That picture could not be opened to mark up."

  public var draftCount: Int { draft.quotes.count + pictures.count }

  /// Keeps a marked picture, in place of itself when it was edited.
  public func add(_ marked: MarkedPicture) {
    if let i = pictures.firstIndex(where: { $0.id == marked.id }) { pictures[i] = marked } else { pictures.append(marked) }
  }

  /// A message from the frame. A quote or a click on a mark counts only while the reader is in the
  /// page, so a page can never pull the keyboard out of a reply by posting on its own.
  public func receive(_ message: ProofFrameMessage, focused: Bool, now: Date = Date()) {
    switch message {
    case .ready:
      helper = .ready
      sendMarks()
    case .open(let id):
      guard focused else { return notice = Self.unfocused }
      draft.activate(id)
    case .quote(let q):
      guard focused else { return notice = Self.unfocused }
      guard now.timeIntervalSince(lastQuote) >= 0.3 else { return notice = Self.burst }
      guard !draft.isFull else { return notice = Self.full }
      lastQuote = now
      draft.highlight(q)
      sendMarks()
    case .picture(let p):
      guard focused, marking == nil else { return }
      marking = MarkedPicture(picture: p, markup: Markup(), file: URL(fileURLWithPath: ""))
    case .pictureFailed:
      if focused { notice = Self.pictureFailed }
    }
  }

  public func loaded() {
    helper = .waiting
    Task {
      try? await Task.sleep(for: .seconds(3))
      if helper == .waiting { helper = .missing }
    }
  }

  public func sendMarks() {
    post?([
      "type": "proof:quote:marks", "v": 1,
      "marks": draft.marks.map { m -> [String: Any] in
        var d: [String: Any] = ["id": m.id, "state": m.state]
        if let n = m.n { d["n"] = n }
        return d
      },
    ])
  }

  public func focus(_ id: String, at: Double = 0.3) {
    post?(["type": "proof:quote:focus", "v": 1, "id": id, "at": at])
  }
}
