import BossCore
import Observation
import SwiftUI
import WatchKit
import WidgetKit

/// What the watch app shows and does. Its state is the iPhone's; it only remembers the last one, and
/// what was just answered.
@MainActor
@Observable
final class WatchModel {
  static let shared = WatchModel()

  /// Nil until the iPhone has ever sent one.
  private(set) var state: WatchState?
  private(set) var isInReach = true
  /// Whether a page is open over the list, and which item's.
  var isPageOpen = false
  var page = ""
  /// The answer being given, which covers everything else.
  var exchange: Exchange?
  /// A reply asked for before the app knew what about: from Siri, the Action button or a notification.
  @ObservationIgnored private var wantsReply = false
  /// What was answered, until the iPhone's list has caught up.
  @ObservationIgnored private var answered: [WatchState.Answered] = []
  @ObservationIgnored private var latest: WatchState?
  @ObservationIgnored private var isAsking = false
  /// The pages as they were while the open one was still among them, to find the next from.
  @ObservationIgnored private var pages: [String] = []

  private init() {
    take(WatchMemory().load(), isKept: false)
    PhoneLink.shared.received = { [weak self] in self?.take($0) }
    PhoneLink.shared.opened = { [weak self] in Task { await self?.refresh() } }
  }

  // MARK: State

  func take(_ new: WatchState?, isKept: Bool = true) {
    guard let new else { return }
    // Two can cross on the way.
    if let latest, new.asOf < latest.asOf { return }
    latest = new
    // One still listed after a minute did not take, so it comes back.
    answered = answered.filter { Date().timeIntervalSince($0.at) < 60 }
    show(new.leaving(answered), isKept: isKept)
    if wantsReply { replyToFirst() }
  }

  private func show(_ new: WatchState, isKept: Bool = true) {
    let old = state
    if let old, old.needs.contains(where: { $0.id == page }) { pages = old.needs.map(\.id) }
    withAnimation(old == nil ? nil : .snappy) { state = new }
    if !new.isSignedIn { isPageOpen = false }
    guard isKept else { return }
    WatchMemory().save(new)
    if old?.needsCount != new.needsCount || old?.needs.first != new.needs.first || old?.workingCount != new.workingCount || old?.isSignedIn != new.isSignedIn {
      WidgetCenter.shared.reloadAllTimelines()
    }
  }

  /// Asks the iPhone for everything again.
  func refresh() async {
    guard !isAsking else { return }
    isAsking = true
    defer { isAsking = false }
    do {
      let reply = try await PhoneLink.shared.ask(WatchRequest(.refresh))
      isInReach = true
      take(reply.state)
    } catch {
      isInReach = error != .outOfReach
    }
  }

  /// A notification brought `item`, perhaps before the iPhone's list has it.
  func heard(of item: WatchItem) {
    show((state ?? WatchState(asOf: .distantPast)).adding(item).leaving(answered))
  }

  // MARK: Moving about

  /// Opens an item by its id, or the first of a session by the session's.
  func open(_ id: String) {
    exchange = nil
    let item = state?.item(id)
    isPageOpen = item != nil
    if let item { page = item.id }
  }

  func open(_ link: URL) { if let id = LiveCard.sessionID(in: link) { open(id) } }

  /// Goes straight to listening, on the first thing that takes a reply.
  func replyToFirst() {
    wantsReply = false
    if let item = state?.needs.first(where: \.takesWords) { reply(to: item) } else if let first = state?.needs.first { open(first.id) }
  }

  /// As `replyToFirst`, once there is a state to look in.
  func replyWhenReady() {
    if state == nil { wantsReply = true } else { replyToFirst() }
  }

  // MARK: Answering

  func reply(to item: WatchItem) {
    if state?.item(item.id) != nil { open(item.id) }
    exchange = Exchange(item, .listening)
  }

  func askMerge(_ item: WatchItem) { exchange = Exchange(item, .confirming) }

  func send(_ answer: WatchAnswer, to item: WatchItem) {
    let exchange = exchange?.item.id == item.id ? exchange! : Exchange(item, .sending)
    self.exchange = exchange
    WKInterfaceDevice.current().play(.click)
    Task {
      await exchange.send(answer)
      guard exchange.isOver else { return }
      settle(item)
      try? await Task.sleep(for: .seconds(exchange.phase == .sent ? 1.3 : 2.4))
      if self.exchange === exchange { finish(item) }
    }
  }

  func settle(_ item: WatchItem) {
    // Words to an agent at work leave it at work.
    guard item.kind != .working else { return }
    answered.append(.init(item, at: Date()))
  }

  /// Closes the answer and moves to whatever needs the person next, or back to the list.
  func finish(_ item: WatchItem) {
    if let latest { show(latest.leaving(answered)) }
    let left = Set(state?.needs.map(\.id) ?? [])
    // The iPhone may have taken it off the list while the tick was showing.
    if isPageOpen, page == item.id, !left.contains(page), let at = pages.firstIndex(of: page) {
      if let next = (pages[at...] + pages[..<at]).first(where: left.contains) { page = next } else { isPageOpen = false }
    }
    exchange = nil
  }
}

/// One answer on its way: spoken or picked, sent, and what came of it.
@MainActor
@Observable
final class Exchange: Identifiable {
  enum Phase: Equatable {
    case listening, confirming, sending, sent
    /// Kept on the watch until the iPhone is back in reach.
    case waiting
    case movedOn
    case failed(String)
  }

  let item: WatchItem
  private(set) var phase: Phase
  /// What was said or picked, as shown back.
  private(set) var words = ""
  private(set) var answer: WatchAnswer?

  init(_ item: WatchItem, _ phase: Phase) { (self.item, self.phase) = (item, phase) }

  var busyTitle: String { answer == .merge ? "Merging…" : answer == .dismiss ? "Dismissing…" : "Sending…" }
  var doneTitle: String { answer == .merge ? "Merged" : answer == .dismiss ? "Dismissed" : "Sent to \(item.agent)" }
  var quote: String { words.isEmpty ? "" : "“\(words)”" }
  var doneWords: String { answer == .dismiss ? "\(item.agent) won’t wait for it." : quote }

  /// Nothing more to do here.
  var isOver: Bool { [.sent, .waiting, .movedOn].contains(phase) }

  func send(_ answer: WatchAnswer) async {
    self.answer = answer
    words =
      switch answer {
      case .choice(let i): item.choices.first { $0.index == i }?.title ?? ""
      case .choices(let chosen): item.choices.filter { chosen.contains($0.index) }.map(\.title).joined(separator: ", ")
      case .words(let words): words
      case .merge, .dismiss: ""
      }
    phase = .sending
    // A question's words can only be its own, and a merge or a permission given late could surprise.
    let mayWait = item.kind != .permission && answer != .merge
    let request = WatchRequest(.answer(item, answer))
    do {
      switch try await PhoneLink.shared.ask(request).result {
      case .done: phase = .sent
      case .movedOn: phase = .movedOn
      case .failed(let why): phase = .failed(why)
      }
    } catch {
      if mayWait {
        PhoneLink.shared.leave(request)
        phase = .waiting
      } else {
        phase = .failed(error == .outOfReach ? "Your iPhone is out of reach, so nothing was sent." : "Your iPhone didn’t answer. Check there before trying again.")
      }
    }
    let felt: WKHapticType =
      switch phase {
      case .sent: .success
      case .failed: .failure
      default: .directionUp
      }
    WKInterfaceDevice.current().play(felt)
  }
}
