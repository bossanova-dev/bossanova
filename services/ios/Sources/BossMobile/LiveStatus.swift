import ActivityKit
import BossApp
import BossClient
import BossCore
import Foundation

/// Keeps the Lock Screen card: starts it while the app is open, updates it from the app's own list,
/// and gives the server its token, so it goes on updating once the app is closed.
@MainActor
public final class LiveStatus {
  /// The parts of iOS a test stands in for.
  @MainActor
  protocol Cards: AnyObject {
    var isAllowed: Bool { get }
    /// When the card on show was started; nil when there is none.
    var startedAt: Date? { get }
    /// Calls `token` with each token Apple issues for updating the card.
    func start(_ card: LiveCard, now: Date, token: @escaping @MainActor (Data) -> Void)
    func update(_ card: LiveCard) async
    func end() async
  }

  /// iOS stops updating a card after eight hours, so one this old is started afresh on opening.
  static let renewAfter: TimeInterval = 4 * 3600

  private let model: AppModel
  private let cards: any Cards
  private let isSandbox: Bool
  private var card: LiveCard?
  /// Set on opening the app and spent by starting a card, so one the person swiped away stays away.
  private var mayStart = false
  private var token: String?

  init(model: AppModel, cards: any Cards = SystemCards(), isSandbox: Bool) {
    (self.model, self.cards, self.isSandbox) = (model, cards, isSandbox)
  }

  /// The person came back to the app, or changed the setting.
  func opened(isOn: Bool, now: Date = Date()) async {
    guard isOn, cards.isAllowed else { return await stop() }
    if let startedAt = cards.startedAt, now.timeIntervalSince(startedAt) > Self.renewAfter { await end() }
    mayStart = true
    await show(now: now)
  }

  /// The app's list changed. Nil when it cannot tell what is running.
  func changed(_ card: LiveCard?, now: Date = Date()) async {
    guard card != self.card else { return }
    self.card = card
    await show(now: now)
  }

  func stop() async {
    mayStart = false
    await end()
  }

  private func show(now: Date) async {
    guard let card else { return }
    if card.isEmpty { return await end() }
    if cards.startedAt != nil { return await cards.update(card) }
    guard mayStart else { return }
    mayStart = false
    cards.start(card, now: now) { [weak self] in self?.received($0) }
  }

  private func received(_ data: Data) {
    let token = data.hex
    self.token = token
    let (backend, isSandbox) = (model.router.current, isSandbox)
    Task { try? await backend.registerPushDevice(token: token, isSandbox: isSandbox, purpose: .liveStatus) }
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
  private var following: Task<Void, Never>?

  var isAllowed: Bool { ActivityAuthorizationInfo().areActivitiesEnabled }

  private var shown: Card? { Card.activities.first { $0.activityState == .active || $0.activityState == .stale } }
  var startedAt: Date? { shown?.attributes.startedAt }

  /// Matches the server's (services/bosso/internal/pushnotify/live.go).
  private static func content(_ card: LiveCard) -> ActivityContent<LiveCard> {
    ActivityContent(state: card, staleDate: Date().addingTimeInterval(30 * 60))
  }

  func start(_ card: LiveCard, now: Date, token: @escaping @MainActor (Data) -> Void) {
    // iOS refuses one while the app is in the background, or when the person turned them off.
    guard let started = try? Card.request(attributes: LiveCardAttributes(startedAt: now), content: Self.content(card), pushType: .token)
    else { return }
    following?.cancel()
    following = Task { for await data in started.pushTokenUpdates { token(data) } }
  }

  func update(_ card: LiveCard) async { await Self.update(Self.content(card)) }

  // An activity cannot cross actors, so each of these finds its own.
  private nonisolated static func update(_ content: ActivityContent<LiveCard>) async {
    for activity in Card.activities where activity.activityState == .active || activity.activityState == .stale {
      await activity.update(content)
    }
  }

  private nonisolated static func endAll() async {
    for activity in Card.activities { await activity.end(nil, dismissalPolicy: .immediate) }
  }

  func end() async {
    following?.cancel()
    following = nil
    await Self.endAll()
  }
}
