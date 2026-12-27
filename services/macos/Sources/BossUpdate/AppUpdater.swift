import AppKit
import Foundation
import Observation

/// How far the part of Bossanova that runs agents on this Mac has got with an app update.
public enum AgentsUpdate: Equatable, Sendable {
  case current
  /// Background runs a restart would cut off, which finish first.
  case waiting(Int)
  case updating
  case failed
}

/// Keeps the downloaded Mac app current: looks for a release a few times a day, downloads and
/// checks it quietly, and puts it in place when the app quits, the person clicks Relaunch, or they
/// have been away for half an hour. It never opens a window over their work.
@MainActor
@Observable
public final class AppUpdater {
  public enum Phase: Equatable, Sendable {
    case idle
    case checking
    case downloading(UpdateOffer, received: Int64)
    case ready(UpdateOffer)
    case failed(UpdateProblem)
  }

  /// When a downloaded update goes in.
  public enum Timing: String, CaseIterable, Sendable {
    case whileAway, onRelaunch

    public var label: String { self == .whileAway ? "While I’m away" : "When I relaunch" }
    public var note: String {
      self == .whileAway ? "After 30 minutes without you, or when you click Relaunch" : "Only when you quit or click Relaunch"
    }
  }

  public private(set) var phase: Phase
  public private(set) var checkedAt: Date?
  public let version: String
  /// Signed by Bossanova for download. A development build shows its version and changes nothing.
  public let isRelease: Bool
  public let home: AppHome
  public var timing: Timing { didSet { defaults.set(timing.rawValue, forKey: Key.timing) } }
  public var agents = AgentsUpdate.current
  /// What the running version brought, kept from the update that installed it.
  public private(set) var notes: [String]
  /// The version this launch is the first of, until the app has said so.
  public private(set) var justUpdatedTo: String?
  /// Shows what the running version brought.
  public var isWhatsNewShown = false

  /// Whether something is open that a relaunch would lose, such as a half-written new session.
  @ObservationIgnored public var isBusy: @MainActor () -> Bool = { false }
  /// Told before the app quits to reopen, to keep the person's place.
  @ObservationIgnored public var willRelaunch: @MainActor () -> Void = {}
  @ObservationIgnored public var retryAgents: @MainActor () -> Void = {}
  @ObservationIgnored var isAway: @MainActor () -> Bool = { AppUpdater.personIsAway() }
  @ObservationIgnored var quit: @MainActor () -> Void = { AppUpdater.quitPastSheets() }

  @ObservationIgnored private let app: URL
  @ObservationIgnored private let source: UpdateSource
  @ObservationIgnored private let defaults: UserDefaults
  @ObservationIgnored private var staged: URL?
  @ObservationIgnored private var work: Task<Void, Never>?
  @ObservationIgnored private var watch: Task<Void, Never>?
  @ObservationIgnored private var reopens: Reopening?
  /// A version that failed to go in is not tried again on its own.
  @ObservationIgnored private var refused: String?

  private enum Reopening { case infront, background }
  private enum Key {
    static let timing = "update.timing"
    static let attempt = "update.attempt"
    static let notes = "update.notes"
    static let checked = "update.checkedAt"
  }

  static let checkEvery: TimeInterval = 4 * 3600

  public convenience init(bundle: Bundle = .main) {
    let version = bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
    let isRelease = bundle.bundleIdentifier == UpdateInstaller.bundleID && UpdateInstaller.isSigned(bundle.bundleURL, as: UpdateInstaller.ours, deeply: false)
    self.init(
      version: version, app: bundle.bundleURL, isRelease: isRelease, home: .of(bundle.bundleURL),
      source: .releases(replacing: bundle.bundleURL), defaults: .standard)
  }

  init(version: String, app: URL, isRelease: Bool, home: AppHome, source: UpdateSource, defaults: UserDefaults) {
    self.version = version
    self.app = app
    self.isRelease = isRelease
    self.home = home
    self.source = source
    self.defaults = defaults
    timing = defaults.string(forKey: Key.timing).flatMap(Timing.init) ?? .whileAway
    checkedAt = defaults.object(forKey: Key.checked) as? Date
    phase = .idle
    let attempt = defaults.string(forKey: Key.attempt)
    let kept = defaults.dictionary(forKey: Key.notes)
    notes = kept?["version"] as? String == version ? kept?["notes"] as? [String] ?? [] : []
    if attempt == version {
      justUpdatedTo = version
    } else if let attempt {
      refused = attempt
      phase = .failed(.notInstalled(attempt))
    }
    defaults.removeObject(forKey: Key.attempt)
  }

  /// A drawing of one state, for previews and screenshots.
  public static func preview(
    _ phase: Phase = .idle, version: String = "1.236.0", home: AppHome = .updatable, agents: AgentsUpdate = .current, checkedAt: Date? = nil,
    justUpdatedNotes: [String]? = nil
  ) -> AppUpdater {
    let nothing = UpdateSource(latest: { throw UpdateProblem.offline }, download: { _, _ in throw UpdateProblem.offline }, unpack: { _, _ in throw UpdateProblem.offline })
    let u = AppUpdater(
      version: version, app: URL(fileURLWithPath: "/nowhere"), isRelease: true, home: home, source: nothing,
      defaults: UserDefaults(suiteName: "preview-\(UUID().uuidString)")!)
    (u.phase, u.agents, u.checkedAt) = (phase, agents, checkedAt)
    if let justUpdatedNotes { (u.justUpdatedTo, u.notes) = (version, justUpdatedNotes) }
    return u
  }

  public var ready: UpdateOffer? { if case .ready(let offer) = phase { offer } else { nil } }

  /// Looks for updates from now on.
  public func start() {
    guard isRelease, watch == nil else { return }
    if case .movable = home { return }
    watch = Task { [weak self] in
      // The launch's own work goes first.
      try? await Task.sleep(for: .seconds(10))
      while !Task.isCancelled {
        self?.tick()
        try? await Task.sleep(for: .seconds(60))
      }
    }
  }

  func tick(now: Date = Date()) {
    if let ready, timing == .whileAway, ready.version != refused, isAway(), !isBusy() { return relaunch(inBackground: true) }
    // A clock set back must not stop the checks.
    if work == nil, checkedAt.map({ abs(now.timeIntervalSince($0)) >= Self.checkEvery }) ?? true { look(asked: false) }
  }

  /// Looks now, because the person asked.
  public func check() {
    guard isRelease, work == nil else { return }
    if case .movable = home { return }
    refused = nil
    look(asked: true)
  }

  /// Looks for a newer release and makes it ready. One the person did not ask for says nothing when
  /// it cannot reach the internet, and leaves an update that is already waiting alone.
  private func look(asked: Bool) {
    let before = phase
    if ready == nil, asked { phase = .checking }
    work = Task {
      await find(before: before, asked: asked)
      work = nil
    }
  }

  func finishWork() async { await work?.value }

  private func find(before: Phase, asked: Bool) async {
    let offer: UpdateOffer
    do {
      offer = try await source.latest()
    } catch {
      if ready == nil { phase = asked ? .failed(Self.isOffline(error) ? .offline : .unreachable) : before }
      // Not asked again for a while either way, but sooner than after an answer.
      if !asked { checkedAt = Date().addingTimeInterval(-Self.checkEvery + 900) }
      return
    }
    checkedAt = Date()
    defaults.set(checkedAt, forKey: Key.checked)
    guard let new = AppVersion(offer.version), let own = AppVersion(version), new > own else {
      if ready == nil { phase = .idle }
      return
    }
    if ready?.version == offer.version { return }
    if offer.version == refused {
      phase = .failed(.notInstalled(offer.version))
      return
    }
    guard offer.runs(on: ProcessInfo.processInfo.operatingSystemVersion) else {
      phase = .failed(.needsSystem(version: offer.version, system: offer.minimumSystem))
      return
    }
    if home == .locked {
      phase = .failed(.locked(offer.version))
      return
    }
    // One that is ready stays on offer until the newer one is.
    let waiting = ready != nil
    if !waiting { phase = .downloading(offer, received: 0) }
    do {
      let zip = try await source.download(offer) { bytes in
        Task { @MainActor [weak self] in self?.received(bytes, of: offer) }
      }
      let app = try await source.unpack(offer, zip)
      if let old = staged { try? FileManager.default.removeItem(at: old.deletingLastPathComponent()) }
      staged = app
      phase = .ready(offer)
    } catch {
      if !waiting { phase = .failed(error as? UpdateProblem ?? .interrupted(offer.version)) }
    }
  }

  private func received(_ bytes: Int64, of offer: UpdateOffer) {
    if case .downloading(offer, let before) = phase, bytes > before { phase = .downloading(offer, received: bytes) }
  }

  static func isOffline(_ error: Error) -> Bool {
    [.notConnectedToInternet, .networkConnectionLost, .cannotFindHost, .dnsLookupFailed, .dataNotAllowed].contains((error as? URLError)?.code)
  }

  /// Quits, puts the update in place and opens the app again, behind other apps when nobody asked.
  public func relaunch(inBackground: Bool = false) {
    guard ready != nil else { return }
    reopens = inBackground ? .background : .infront
    willRelaunch()
    quit()
    // Only a quit that was called off comes back here.
    reopens = nil
  }

  /// Puts a waiting update in place as the app quits, however it came to.
  public func applicationWillTerminate() {
    guard let offer = ready, let staged else { return }
    defaults.set(offer.version, forKey: Key.attempt)
    defaults.set(["version": offer.version, "notes": offer.notes], forKey: Key.notes)
    try? UpdateInstaller.swap(staged, with: app)
    // Read back by the next launch, whose version says whether it worked.
    defaults.synchronize()
    if let reopens { UpdateInstaller.openAfterExit(app, inBackground: reopens == .background) }
  }

  /// Called once the app has said which version it is now.
  public func announced() { justUpdatedTo = nil }

  /// Half an hour with no key, click or movement anywhere, or with this app behind others and none
  /// of its windows open.
  static func personIsAway(after limit: TimeInterval = 1800) -> Bool {
    let anyInput = CGEventType(rawValue: ~0)!
    if CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: anyInput) >= limit { return true }
    let hasWindow = NSApp.windows.contains { $0.isVisible && $0.canBecomeMain }
    guard !NSApp.isActive, !hasWindow else {
      unseenSince = nil
      return false
    }
    let since = unseenSince ?? Date()
    unseenSince = since
    return Date().timeIntervalSince(since) >= limit
  }
  private static var unseenSince: Date?

  /// A sheet would otherwise refuse the quit that Relaunch, in another window, asked for.
  static func quitPastSheets() {
    for window in NSApp.windows { window.preventsApplicationTerminationWhenModal = false }
    NSApp.terminate(nil)
  }
}
