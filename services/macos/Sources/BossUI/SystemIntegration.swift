import AppKit
import BossClient
import BossCore
import Combine
import CoreSpotlight
import Dependencies
import Observation
import os
import Sharing
import SwiftUI
import UserNotifications

/// macOS asks the person once whether an app may send notifications. Bossanova asks when they start
/// their first task, or else just before its first notification: never as it opens, before they can
/// tell what it would send.
public enum NotificationPermission {
  public static func ask() { Task { await asked() } }

  @discardableResult
  static func asked() async -> Bool {
    (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
  }
}

/// Posts a notification when a session starts needing the operator and for each new question, and
/// keeps the Dock badge at the needs-you count. Clicking a notification opens that session, and its buttons answer from
/// where the person is.
@MainActor
public final class NeedsYouNotifier: NSObject, UNUserNotificationCenterDelegate {
  @ObservationIgnored @SharedReader(.sessions) var list
  @ObservationIgnored @Dependency(\.backend) var router
  let model: AppModel
  var cancellable: AnyCancellable?
  var backends: Task<Void, Never>?
  var needs = NewNeeds()
  /// The ids of what is needed now, as a notice can take a while to be made.
  private var needing: Set<String> = []
  /// Opens the main window, or brings it forward.
  public var showMain: () -> Void = {}
  let deliver: @MainActor (NeedsYouNotice) async -> Void
  private var posting: Task<Void, Never>?
  /// How long a notification waits for its question before it goes without.
  let questionWait: Duration

  public convenience init(model: AppModel) {
    self.init(model: model, questionWait: .seconds(5)) { await $0.post() }
  }

  init(model: AppModel, questionWait: Duration, deliver: @escaping @MainActor (NeedsYouNotice) async -> Void) {
    (self.model, self.questionWait, self.deliver) = (model, questionWait, deliver)
  }

  public func start() {
    guard cancellable == nil else { return }
    UNUserNotificationCenter.current().delegate = self
    cancellable = $list.publisher.receive(on: DispatchQueue.main).sink { [weak self] list in
      MainActor.assumeIsolated { self?.update(list.sessions) }
    }
    // Another backend's list is a new world, not a rising edge: signing in must not announce every
    // session that already needed you on other machines.
    backends = Task { [weak self, router] in
      for await _ in router.values().dropFirst() { self?.needs.forget() }
    }
  }

  func update(_ sessions: [Session]) {
    if $list.loadError == nil, !$list.isLoading, !list.isAwaitingAnswer {
      SessionSnapshot.save(list)
      SpotlightIndex.update(SessionGrouping.listed(sessions))
    }
    let now = SessionGrouping.listed(sessions).filter { $0.need != nil }
    let ids = Set(now.map(\.id))
    let waiting = ids.subtracting(model.leaving).count
    NSApp.dockTile.badgeLabel = waiting == 0 ? nil : "\(waiting)"
    // A backend change clears the list before the new backend answers; an empty list is no
    // baseline, or the first real answer would announce every session already needing you.
    if !needs.hasBaseline && sessions.isEmpty { return }
    let (new, gone) = needs.take(now)
    needing = Set(now.needIDs)
    guard model.notifyWhenNeeded else { return }
    // Its buttons would act on what has been dealt with since.
    if !list.isAwaitingAnswer, !gone.isEmpty {
      UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: gone.map(NeedsYouNotice.identifier))
    }
    for need in new {
      guard let s = now.first(where: { $0.id == need.sessionID }), model.notifies(about: s) else { continue }
      Task {
        let notice = if let task = need.task { NeedsYouNotice(task, of: s) } else { await notice(about: s) }
        if needing.contains(need.id) { post(notice) }
      }
    }
  }

  /// One at a time, as each adds its buttons to the set macOS keeps.
  func post(_ notice: NeedsYouNotice) {
    let last = posting
    posting = Task {
      await last?.value
      await deliver(notice)
    }
  }

  public nonisolated func userNotificationCenter(
    _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse
  ) async {
    let userInfo = response.notification.request.content.userInfo
    if let deviceJoinID = userInfo[DeviceJoinNotifier.requestIDKey] as? String, !deviceJoinID.isEmpty {
      await MainActor.run {
        _ = DeviceJoinNotifier.handleNotification(userInfo: [DeviceJoinNotifier.requestIDKey: deviceJoinID], model: model)
      }
      return
    }
    if userInfo[LetInNotifier.screenKey] != nil {
      await MainActor.run {
        showMain()
        LetInNotifier.open(in: model)
      }
      return
    }
    let info = userInfo.reduce(into: [String: String]()) { if let key = $1.key as? String { $0[key] = $1.value as? String } }
    await act(response.actionIdentifier, reply: (response as? UNTextInputNotificationResponse)?.userText, info: info)
  }

  public nonisolated func userNotificationCenter(
    _ center: UNUserNotificationCenter, willPresent notification: UNNotification
  ) async -> UNNotificationPresentationOptions {
    [.banner, .sound]
  }
}

@MainActor
public final class DeviceJoinNotifier {
  public nonisolated static let requestIDKey = "deviceJoinID"

  public struct Delivery: Equatable, Sendable {
    public var identifier: String
    public var title: String
    public var body: String
    public var requestID: String

    public init(identifier: String, title: String, body: String, requestID: String) {
      self.identifier = identifier
      self.title = title
      self.body = body
      self.requestID = requestID
    }
  }

  private final class WakeBox: Sendable {
    private let state = OSAllocatedUnfairLock<(continuation: CheckedContinuation<Void, Never>?, done: Bool)>(
      initialState: (nil, false)
    )

    func store(_ continuation: CheckedContinuation<Void, Never>) -> Bool {
      state.withLock { box in
        if box.done { return true }
        box.continuation = continuation
        return false
      }
    }

    func wake() {
      let continuation = state.withLock { box -> CheckedContinuation<Void, Never>? in
        if box.done { return nil }
        box.done = true
        let c = box.continuation
        box.continuation = nil
        return c
      }
      continuation?.resume()
    }
  }

  let model: AppModel
  let deliver: @MainActor (Delivery) -> Void
  var notifiedIDs: Set<String> = []
  var observerTask: Task<Void, Never>?

  public init(
    model: AppModel,
    deliver: (@MainActor (Delivery) -> Void)? = nil
  ) {
    self.model = model
    self.deliver = deliver ?? Self.defaultDeliver
  }

  public static func notificationTitle(for request: PendingDeviceJoin) -> String {
    let name = DisplayText.clean(request.requesterName)
    let email = DisplayText.clean(request.requesterEmail)
    let label = DisplayText.clean(request.deviceLabel)
    let who =
      switch (name.isEmpty, email.isEmpty) {
      case (true, true): "Someone"
      case (true, false): email
      case (false, true): name
      case (false, false): name == email ? name : "\(name) (\(email))"
      }
    let device = label.isEmpty ? "a new device" : label
    return "\(who) wants to add \(device)"
  }

  public static func notificationBody(for request: PendingDeviceJoin) -> String {
    request.location?.nearLabel ?? "Open Bossanova to review this request."
  }

  public func start() {
    guard observerTask == nil else { return }
    handle(model.pendingDeviceJoins)
    observerTask = Task { [weak self] in
      while !Task.isCancelled {
        guard let self else { return }
        await self.waitForChange()
        guard !Task.isCancelled else { return }
        self.handle(self.model.pendingDeviceJoins)
      }
    }
  }

  public func stop() {
    observerTask?.cancel()
    observerTask = nil
  }

  public func handle(_ requests: [PendingDeviceJoin]) {
    for request in requests {
      guard notifiedIDs.insert(request.id).inserted else { continue }
      let delivery = Delivery(
        identifier: "device-join-\(request.id)",
        title: Self.notificationTitle(for: request),
        body: Self.notificationBody(for: request),
        requestID: request.id
      )
      deliver(delivery)
    }
  }

  @discardableResult
  public static func handleNotification(
    userInfo: [AnyHashable: Any],
    model: AppModel,
    activate: @MainActor () -> Void = { NSApp?.activate() }
  ) -> Bool {
    guard let id = userInfo[requestIDKey] as? String, !id.isEmpty else { return false }
    model.openDeviceJoin(id: id)
    activate()
    return true
  }

  private func waitForChange() async {
    let box = WakeBox()
    await withTaskCancellationHandler {
      await withCheckedContinuation { continuation in
        if box.store(continuation) {
          continuation.resume()
          return
        }
        withObservationTracking {
          _ = model.pendingDeviceJoins
        } onChange: {
          box.wake()
        }
      }
    } onCancel: {
      box.wake()
    }
  }

  private static func defaultDeliver(_ delivery: Delivery) {
    let content = UNMutableNotificationContent()
    content.title = delivery.title
    content.body = delivery.body
    content.userInfo = [requestIDKey: delivery.requestID]
    content.sound = .default
    let request = UNNotificationRequest(identifier: delivery.identifier, content: content, trigger: nil)
    Task {
      await NotificationPermission.asked()
      try? await UNUserNotificationCenter.current().add(request)
    }
  }
}

/// The menu bar item: Bossanova's mark, red while a session has a problem to unblock, orange while
/// an agent waits on an answer, and otherwise tinted as the bar's other items are.
public struct MenuBarLabel: View {
  @SharedReader(.sessions) var list

  public init() {}

  public var body: some View {
    let signal = MenuBarSignal(list.sessions)
    Image(nsImage: BrandMarkImage.menuBar(signal)).accessibilityLabel(Self.spoken(signal))
  }

  static func spoken(_ signal: MenuBarSignal) -> String {
    switch signal {
    case .problem: "Bossanova, a session has a problem"
    case .question: "Bossanova, an agent asks a question"
    case .quiet: "Bossanova"
    }
  }
}

/// Bossanova's mark for the menu bar: the square with its "b" cut out, so the bar shows through
/// the letter. Quiet, it is a template the bar tints like its other items; signalling, it is drawn
/// in the signal's colour.
@MainActor
enum BrandMarkImage {
  private static var cache: [MenuBarSignal: NSImage] = [:]

  static func menuBar(_ signal: MenuBarSignal) -> NSImage {
    if let image = cache[signal] { return image }
    let image: NSImage
    switch signal {
    case .quiet: image = template
    case .problem: image = tinted(Palette.menuBarProblem)
    case .question: image = tinted(Palette.menuBarQuestion)
    }
    cache[signal] = image
    return image
  }

  static let template: NSImage = {
    let image = NSImage(size: NSSize(width: 16, height: 16), flipped: true) { rect in
      guard let cg = NSGraphicsContext.current?.cgContext else { return false }
      cg.addPath(BrandShape().path(in: rect).cgPath)
      cg.setFillColor(Palette.templateInk)
      cg.fillPath(using: .evenOdd)
      return true
    }
    image.isTemplate = true
    image.accessibilityDescription = "Bossanova"
    return image
  }()

  static func tinted(_ color: Color) -> NSImage {
    let renderer = ImageRenderer(content: BrandShape().fill(color, style: FillStyle(eoFill: true)).frame(width: 16, height: 16))
    renderer.scale = 2
    let image = renderer.nsImage ?? template
    image.isTemplate = false
    return image
  }
}

/// Sessions in Spotlight: title, repository and PR, opening the session when chosen.
public enum SpotlightIndex {
  public static let domain = "dev.bossanova.sessions"
  nonisolated(unsafe) static var last: [String: String] = [:]

  static func update(_ sessions: [Session]) {
    let fingerprint = Dictionary(sessions.map { ($0.id, "\($0.title)|\($0.reference)|\($0.status.text)") }, uniquingKeysWith: { a, _ in a })
    guard fingerprint != last else { return }
    last = fingerprint
    let items = sessions.map { s -> CSSearchableItem in
      let attrs = CSSearchableItemAttributeSet(contentType: .text)
      attrs.title = s.displayTitle
      attrs.contentDescription = [s.reference, s.status.text, s.attention.sentence].filter { !$0.isEmpty }.joined(separator: " · ")
      attrs.keywords = [s.repoDisplayName, s.trackerID ?? "", s.prNumber.map { "#\($0)" } ?? ""].filter { !$0.isEmpty }
      return CSSearchableItem(uniqueIdentifier: s.id, domainIdentifier: domain, attributeSet: attrs)
    }
    let index = CSSearchableIndex.default()
    index.deleteSearchableItems(withDomainIdentifiers: [domain]) { _ in
      index.indexSearchableItems(items)
    }
  }

  /// The session a Spotlight result names, if this activity is one.
  public static func sessionID(from activity: NSUserActivity) -> String? {
    guard activity.activityType == CSSearchableItemActionType else { return nil }
    return activity.userInfo?[CSSearchableItemActivityIdentifier] as? String
  }
}
