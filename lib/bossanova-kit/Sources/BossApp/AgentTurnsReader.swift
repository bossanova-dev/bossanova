import BossClient
import BossCore
import Observation
import SwiftUI

/// Reads what is inside the stretches between agents of one chat.
public struct AgentTurnsReader: Equatable {
  let model: AppModel
  let sessionID: String
  let chatID: String

  public init(model: AppModel, sessionID: String, chatID: String) {
    (self.model, self.sessionID, self.chatID) = (model, sessionID, chatID)
  }

  nonisolated public static func == (a: Self, b: Self) -> Bool { a.model === b.model && a.sessionID == b.sessionID && a.chatID == b.chatID }

  @MainActor func read(_ id: String) async throws -> Transcript {
    try await model.router.current.agentTurns(sessionID: sessionID, chatID: chatID, id: id)
  }
}

extension EnvironmentValues {
  @Entry public var readAgentTurns: AgentTurnsReader?
  @Entry public var rowResizing: RowResizing?
}

/// Holds the page where it is while a row of the conversation opens or closes: at the end of the chat
/// a row that opens would push its own first line off the page. An object, so that it is the same one
/// each time the page is drawn.
@MainActor public final class RowResizing {
  private var page: (isAway: Binding<Bool>, isShort: () -> Bool)?
  /// A row opened whose content is still being read.
  private var isReading = false

  public init() {}

  /// `isShort` says whether the page shows less than its end. Neither may hold the view itself, which
  /// keeps this: a chat left behind would go on being read.
  public func watch(isAway: Binding<Bool>, isShort: @escaping () -> Bool) { page = (isAway, isShort) }
  public func stop() { page = nil }

  /// With `isReading` the row gets its size only once what it holds is read: `didRead` says so.
  public func willResize(isReading: Bool = false) {
    guard let page else { return }
    page.isAway.wrappedValue = true
    self.isReading = isReading
    if !isReading { settle() }
  }

  public func didRead() {
    guard isReading else { return }
    isReading = false
    settle()
  }

  private func settle() {
    Task {
      try? await Task.sleep(for: .milliseconds(150))
      guard let page, !isReading else { return }
      page.isAway.wrappedValue = page.isShort()
    }
  }
}

/// Where the person's own messages are on the page, for the steps between them. Not observed: it
/// changes as the page is laid out.
@MainActor public final class OwnMessagePlaces {
  /// From the top of the conversation.
  public var tops: [TranscriptBlock.ID: CGFloat] = [:]
  /// Where the last step went, until the person scrolls by hand.
  public var last: TranscriptBlock.ID?

  public init() {}

  public func step(_ own: [TranscriptBlock.ID], pageTop: CGFloat, isAtEnd: Bool, isNext: Bool) -> OwnMessageStep? {
    OwnMessageStep.from(last: last, own: own, places: tops.mapValues { Double($0 - pageTop) }, isAtEnd: isAtEnd, isNext: isNext)
  }

  /// Once a message that was not drawn before is laid out.
  public func top(of id: TranscriptBlock.ID) async -> CGFloat? {
    for _ in 0..<100 where tops[id] == nil { try? await Task.sleep(for: .milliseconds(20)) }
    return tops[id]
  }
}

extension View {
  /// Keeps where this row is, when it is the person's own message.
  public func keepsPlace(of block: TranscriptBlock, in places: OwnMessagePlaces) -> some View {
    background {
      if case .user(let id, _) = block {
        Color.clear.onGeometryChange(for: CGFloat.self, of: { $0.frame(in: .named(OwnMessagePlaces.space)).minY }) { places.tops[id] = $0 }
      }
    }
  }
}

extension OwnMessagePlaces {
  /// The name of the whole conversation's coordinate space.
  public nonisolated static let space = "conversation"
}

/// What is inside one stretch between agents, read once it is opened and again as it grows.
@MainActor @Observable public final class AgentTurnsInside {
  /// How many of its blocks show, and how many more at a time: the page lays out all it has.
  static let page = 40

  /// Nil until a read answers.
  public private(set) var blocks: [TranscriptBlock]?
  public private(set) var error: String?
  /// The chat's computer has more than a read gives.
  public private(set) var isCut = false
  private var most = page
  private var messages: [ChatMessage] = []
  private var asked = 0
  private var answered = 0

  public init() {}

  public var shown: ArraySlice<TranscriptBlock> { (blocks ?? []).suffix(most) }
  public var hasEarlier: Bool { (blocks?.count ?? 0) > most }
  public func showEarlier() { most += Self.page }

  /// A stretch can grow faster than it is read, so an older answer shows until a newer one is there.
  /// What shows stays as it grows, or the reader's place in it would move.
  public func read(_ id: String, with reader: AgentTurnsReader?) async {
    guard let reader else { return }
    asked += 1
    let turn = asked
    do {
      let inside = try await reader.read(id)
      guard turn > answered else { return }
      answered = turn
      error = inside.messages.isEmpty && !inside.reason.isEmpty ? inside.reason : nil
      messages = KeptEarlier.keep(messages, over: inside.messages)
      let now = TranscriptFolding.blocks(messages, role: .person)
      if let blocks { most = max(most, now.count - max(0, blocks.count - most)) }
      blocks = now
      isCut = inside.messages.count >= Transcript.readLimit
    } catch {
      if turn > answered { self.error = error.localizedDescription }
    }
  }
}
