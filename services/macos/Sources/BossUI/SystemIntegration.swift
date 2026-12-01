import AppKit
import BossClient
import BossCore
import Combine
import CoreSpotlight
import Dependencies
import Sharing
import SwiftUI
import UserNotifications

/// Posts a notification when a session starts needing the operator, and keeps the Dock badge at
/// the needs-you count. Clicking a notification opens that session.
@MainActor
public final class NeedsYouNotifier: NSObject, UNUserNotificationCenterDelegate {
  @ObservationIgnored @SharedReader(.sessions) var list
  @ObservationIgnored @Dependency(\.backend) var router
  let model: AppModel
  var cancellable: AnyCancellable?
  var backends: Task<Void, Never>?
  /// Sessions already needing the operator, so only a rising edge notifies.
  var needing: Set<String>?

  public init(model: AppModel) {
    self.model = model
  }

  public func start() {
    guard cancellable == nil else { return }
    let center = UNUserNotificationCenter.current()
    center.delegate = self
    center.requestAuthorization(options: [.alert, .sound, .badge]) { _, _ in }
    cancellable = $list.publisher.receive(on: DispatchQueue.main).sink { [weak self] list in
      MainActor.assumeIsolated { self?.update(list.sessions) }
    }
    // Another backend's list is a new world, not a rising edge: signing in must not announce every
    // session that already needed you on other machines.
    backends = Task { [weak self, router] in
      for await _ in router.values().dropFirst() { self?.needing = nil }
    }
  }

  func update(_ sessions: [Session]) {
    if $list.loadError == nil, !$list.isLoading, !list.isAwaitingAnswer {
      SessionSnapshot.save(list)
      SpotlightIndex.update(SessionGrouping.listed(sessions))
    }
    let now = SessionGrouping.listed(sessions).filter { $0.group == .needs }
    let ids = Set(now.map(\.id))
    NSApp.dockTile.badgeLabel = ids.isEmpty ? nil : "\(ids.count)"
    // A backend change clears the list before the new backend answers; an empty list is no
    // baseline, or the first real answer would announce every session already needing you.
    if needing == nil && sessions.isEmpty { return }
    defer { needing = ids }
    guard let before = needing, model.notifyWhenNeeded else { return }
    for s in now where !before.contains(s.id) && model.notifies(about: s) {
      let content = UNMutableNotificationContent()
      content.title = s.need.map { "\($0.label): \(s.displayTitle)" } ?? s.displayTitle
      content.body = s.attention.sentence.isEmpty ? s.reference : s.attention.sentence
      content.userInfo = ["sessionID": s.id]
      content.threadIdentifier = s.id
      content.sound = .default
      UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "needs-\(s.id)", content: content, trigger: nil))
    }
  }

  public nonisolated func userNotificationCenter(
    _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse
  ) async {
    guard let id = response.notification.request.content.userInfo["sessionID"] as? String else { return }
    await MainActor.run {
      model.sidebarSelection = .view(.all)
      model.selectedSessionID = id
      NSApp.activate()
    }
  }

  public nonisolated func userNotificationCenter(
    _ center: UNUserNotificationCenter, willPresent notification: UNNotification
  ) async -> UNNotificationPresentationOptions {
    [.banner, .sound]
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

/// The menu bar window: the daemon's state, the sessions that need you, and New session.
public struct MenuBarContent: View {
  let model: AppModel
  @SharedReader(.sessions) var list
  @SharedReader(.machines) var machines
  @Environment(\.openWindow) var openWindow

  public init(model: AppModel) {
    self.model = model
  }

  var connected: Bool { model.daemon?.isRunning ?? ($list.loadError == nil) }

  var statusLine: String {
    if let d = model.daemon, !d.isRunning { return d.detail }
    return $list.loadError == nil ? "Connected to \(machines.first?.hostname ?? "bossd")" : "bossd unreachable"
  }

  var top: [Session] {
    Array(SessionGrouping.groups(list.sessions, showIdle: false).flatMap(\.sessions).prefix(8))
  }

  public var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      HStack {
        Circle().fill(connected ? Color.bossSuccess : Color.bossDanger).frame(width: 7, height: 7)
        Text(statusLine)
          .font(Typography.rowSecondary)
          .foregroundStyle(Palette.secondary)
          .lineLimit(2)
        Spacer()
      }
      .padding(.horizontal, 12)
      .padding(.vertical, 8)
      Divider()
      if top.isEmpty {
        Text("Nothing needs you").foregroundStyle(Palette.secondary).padding(12)
      }
      ForEach(top) { s in
        Button {
          open(s)
        } label: {
          HStack(spacing: 8) {
            Text(s.displayTitle).lineLimit(1)
            Spacer(minLength: 8)
            StatusPill(status: s.status).fixedSize()
          }
          .frame(height: Metrics.listRowHeight)
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 12)
      }
      Divider()
      HStack {
        Button("New Session") {
          model.isNewSessionShown = true
          openWindow(id: "main")
          NSApp.activate()
        }
        Spacer()
        Button("Open Bossanova") {
          openWindow(id: "main")
          NSApp.activate()
        }
      }
      .padding(12)
    }
    .frame(width: 360)
  }

  func open(_ s: Session) {
    model.selectedSessionID = s.id
    openWindow(id: "main")
    NSApp.activate()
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
