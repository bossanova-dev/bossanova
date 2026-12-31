import ActivityKit
import BossApp
import BossClient
import BossCore
import Foundation

/// Keeps the Lock Screen card, which is there only while something needs the person: starts it while
/// the app is open, updates it from the app's own list, and gives the server the tokens to start,
/// update and end one once the app is closed.
@MainActor
public final class LiveStatus {
  /// The parts of iOS a test stands in for.
  @MainActor
  protocol Cards: AnyObject {
    var isAllowed: Bool { get }
    /// When the card on show was started; nil when there is none.
    var startedAt: Date? { get }
    /// Calls `starting` with each token Apple issues for starting a card on this phone, `came` for each
    /// card, whoever started it, and `updating` with each token for the card on show.
    func follow(
      starting: @escaping @MainActor (Data) -> Void, came: @escaping @MainActor () async -> Void, updating: @escaping @MainActor (Data) -> Void)
    func start(_ card: LiveCard, now: Date)
    func update(_ card: LiveCard) async
    func end() async
  }

  /// iOS stops updating a card after eight hours, so one this old is started afresh on opening.
  static let renewAfter: TimeInterval = 4 * 3600

  private let model: AppModel
  private let cards: any Cards
  private let isSandbox: Bool
  /// Signed in, with the settings on.
  private let isWanted: @MainActor () -> Bool
  private var card: LiveCard?
  /// Set on opening the app and spent by starting a card, so one the person swiped away stays away.
  private var mayStart = false
  private var token: String?
  /// For starting a card while the app is closed; kept also while the setting is off.
  private var startToken: String?

  init(model: AppModel, cards: any Cards = SystemCards(), isSandbox: Bool, isWanted: @escaping @MainActor () -> Bool) {
    (self.model, self.cards, self.isSandbox, self.isWanted) = (model, cards, isSandbox, isWanted)
    cards.follow(
      starting: { [weak self] in self?.mayBeStarted(by: $0) },
      came: { [weak self] in await self?.came() },
      updating: { [weak self] in self?.received($0) })
  }

  /// The person came back to the app, or changed the setting.
  func opened(isOn: Bool, now: Date = Date()) async {
    guard isOn, cards.isAllowed else { return await stop() }
    if let startedAt = cards.startedAt, now.timeIntervalSince(startedAt) > Self.renewAfter { await end() }
    mayStart = true
    if let startToken { register(startToken, for: .liveStatusStart) }
    await show(now: now)
  }

  /// The app's list changed. Nil when it cannot tell what is running.
  func changed(_ card: LiveCard?, now: Date = Date()) async {
    guard card != self.card else { return }
    self.card = card
    await show(now: now)
  }

  /// The server says so while the app is closed. It cannot end a card itself before the person taps
  /// Allow under the first one it started: iOS keeps that card's token back until then.
  func nothingNeedsYou() async { await end() }

  func stop() async {
    mayStart = false
    if let startToken { try? await model.router.current.unregisterPushDevice(token: startToken) }
    await end()
  }

  private func show(now: Date) async {
    guard let card else { return }
    if card.isEmpty {
      // Everything on it is answered, so what comes next is new.
      if cards.startedAt != nil { mayStart = true }
      return await end()
    }
    if cards.startedAt != nil { return await cards.update(card) }
    guard mayStart else { return }
    mayStart = false
    cards.start(card, now: now)
  }

  private func received(_ data: Data) {
    let token = data.hex
    self.token = token
    register(token, for: .liveStatus)
  }

  /// Apple may issue a new one at any time, also when it wakes the app only for that.
  private func mayBeStarted(by data: Data) {
    let (token, backend) = (data.hex, model.router.current)
    startToken = token
    if isWanted() { register(token, for: .liveStatusStart) } else { Task { try? await backend.unregisterPushDevice(token: token) } }
  }

  /// The server still starts cards on a phone that signed out, or turned them off, with no connection
  /// to say so. iOS wakes the app for each, which takes it away.
  private func came() async {
    if !isWanted() { await stop() }
  }

  private func register(_ token: String, for purpose: PushPurpose) {
    let (backend, isSandbox) = (model.router.current, isSandbox)
    Task { try? await backend.registerPushDevice(token: token, isSandbox: isSandbox, purpose: purpose) }
  }

  private func end() async {
    await cards.end()
    guard let token else { return }
    self.token = nil
    try? await model.router.current.unregisterPushDevice(token: token)
  }
}

extension Data {
  /// Lowercase hex, as Apple's push service takes a token.
  var hex: String { map { String(format: "%02x", $0) }.joined() }
}

/// The card iOS keeps for this app.
@MainActor
final class SystemCards: LiveStatus.Cards {
  private typealias Card = Activity<LiveCardAttributes>
  private var following: [Task<Void, Never>] = []

  var isAllowed: Bool { ActivityAuthorizationInfo().areActivitiesEnabled }

  private var shown: Card? { Card.activities.first { $0.activityState == .active || $0.activityState == .stale } }
  var startedAt: Date? { shown?.attributes.startedAt }

  /// Matches the server's (services/bosso/internal/pushnotify/live.go).
  private static func content(_ card: LiveCard) -> ActivityContent<LiveCard> {
    ActivityContent(state: card, staleDate: Date().addingTimeInterval(30 * 60))
  }

  func follow(
    starting: @escaping @MainActor (Data) -> Void, came: @escaping @MainActor () async -> Void, updating: @escaping @MainActor (Data) -> Void
  ) {
    following = [
      Task {
        // iOS may not say again one it gave an earlier launch.
        if let data = Card.pushToStartToken { starting(data) }
        for await data in Card.pushToStartTokenUpdates { starting(data) }
      },
      Task { await Self.followCards(came, updating) },
    ]
  }

  /// Takes a card to the task that reads its tokens. ActivityKit's own class may be used from any.
  private struct Held: @unchecked Sendable {
    let card: Card

    func follow(_ token: @MainActor (Data) -> Void) async {
      // One that came before this began to listen is not said again.
      if let data = card.pushToken { await token(data) }
      for await data in card.pushTokenUpdates { await token(data) }
    }
  }

  /// Reports the tokens of the card on show and of each later one. iOS may hand over a card it does not
  /// list yet, so this never looks one up.
  private nonisolated static func followCards(_ came: @escaping @MainActor () async -> Void, _ token: @escaping @MainActor (Data) -> Void) async {
    await withDiscardingTaskGroup { group in
      var known: Set<String> = []
      for card in Card.activities where known.insert(card.id).inserted {
        let held = Held(card: card)
        group.addTask { await held.follow(token) }
      }
      // The server may have started another while the app was closed.
      if let newest = Card.activities.max(by: { $0.attributes.startedAt < $1.attributes.startedAt }) {
        await endAll(but: newest.id)
        await came()
      }
      for await card in Card.activityUpdates {
        let (id, held) = (card.id, Held(card: card))
        if known.insert(id).inserted {
          group.addTask { await held.follow(token) }
        }
        await endAll(but: id)
        await came()
      }
    }
  }

  func start(_ card: LiveCard, now: Date) {
    // iOS refuses one while the app is in the background, or when the person turned them off.
    _ = try? Card.request(attributes: LiveCardAttributes(startedAt: now), content: Self.content(card), pushType: .token)
  }

  func update(_ card: LiveCard) async { await Self.update(Self.content(card)) }

  // An activity cannot cross actors, so each of these finds its own.
  private nonisolated static func update(_ content: ActivityContent<LiveCard>) async {
    for activity in Card.activities where activity.activityState == .active || activity.activityState == .stale {
      await activity.update(content)
    }
  }

  /// The app and the server may each start one at the same moment: the newest stays.
  private nonisolated static func endAll(but kept: String? = nil) async {
    for activity in Card.activities where activity.id != kept { await activity.end(nil, dismissalPolicy: .immediate) }
  }

  func end() async { await Self.endAll() }
}
