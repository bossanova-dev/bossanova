import AppKit
import BossClient
import BossCrash
import BossDaemon
import BossUI
import BossUpdate
import Dependencies
import SwiftUI

@main
struct BossanovaApp: App {
  @NSApplicationDelegateAdaptor private var delegate: BossAppDelegate
  @Environment(\.openWindow) private var openWindow
  @State private var model: AppModel
  @State private var notifier: NeedsYouNotifier
  @State private var deviceJoinNotifier: DeviceJoinNotifier
  @State private var letInNotifier: LetInNotifier
  @State private var supervisor = DaemonSupervisor()
  @State private var sleepReporter = SleepReporter()
  /// Keeps the downloaded app current. TestFlight updates its own copy, and the preview world has
  /// nothing to update.
  @State private var updater: AppUpdater?
  /// The preview world never touches this Mac: no saved snapshot, Spotlight index, dock badge,
  /// notifications or daemon, so a later real launch shows only real sessions.
  private let isFake: Bool

  /// The TestFlight app is sandboxed, which keeps it from bossd's socket, `boss` and tmux, so it
  /// works through Bossanova Cloud alone.
  static let isSandboxed = ProcessInfo.processInfo.environment["APP_SANDBOX_CONTAINER_ID"] != nil

  /// `make macos-dev` relaunches the app behind whatever the person is using: as an accessory it
  /// does not take the front at launch, and it becomes a regular app once its window is up.
  static let launchesInBackground = ProcessInfo.processInfo.environment["BOSS_LAUNCH_IN_BACKGROUND"] == "1"

  init() {
    // UI tests and demos run against the fixed preview world with a pinned clock.
    let fake = ProcessInfo.processInfo.environment["BOSS_FAKE_BACKEND"] != nil
    // First, so that a crash in anything below is reported too.
    if !fake { MainActor.assumeIsolated { CrashReports.start() } }
    KeychainScope.neverAsk()
    if Self.launchesInBackground { MainActor.assumeIsolated { _ = NSApplication.shared.setActivationPolicy(.accessory) } }
    MainActor.assumeIsolated { Palette.paintWindowGrounds() }
    isFake = fake
    if !fake { MainActor.assumeIsolated { LookedAt.shared = LookedAt(.standard) } }
    let account = MainActor.assumeIsolated {
      Self.isSandboxed
        ? AccountModel(local: { UnconfiguredBackend() })
        : AccountModel(local: { LocalDaemonBackend() }, worksSignedOut: true, localDeviceApprover: fake ? nil : LocalDaemonBackend())
    }
    let preview = fake ? FakeBackend.preview() : nil
    let backend = preview ?? MainActor.assumeIsolated { account.initialBackend() }
    if !fake, let snapshot = SessionSnapshot.load() { SessionList.launchValue = snapshot }
    prepareDependencies {
      $0.backend = BackendRouter(backend)
      if fake { $0.date = .constant(FakeBackend.previewNow) }
    }
    let model = AppModel(account: account)
    if !fake { model.sentFiles.directory = SessionSnapshot.url.deletingLastPathComponent().appending(path: "sent-files") }
    // Browsers are approved by this Mac's bossd alone, whichever backend the window reads.
    if let preview { model.thisMachine = preview } else if !Self.isSandboxed { model.thisMachine = LocalDaemonBackend() }
    // This Mac's bossd approves the app's own enrolment when it is a trusted roster device.
    if !fake, !Self.isSandboxed { model.localDeviceApprover = LocalDaemonBackend() }
    model.isCloudOnly = Self.isSandboxed
    _updater = State(initialValue: fake || Self.isSandboxed ? nil : MainActor.assumeIsolated { AppUpdater() })
    _model = State(initialValue: model)
    _notifier = State(initialValue: NeedsYouNotifier(model: model))
    _deviceJoinNotifier = State(initialValue: DeviceJoinNotifier(model: model))
    _letInNotifier = State(initialValue: LetInNotifier(model: model))
  }

  var body: some Scene {
    // One window: every window would show the same selection, so a second one only doubled the
    // terminals attached to a chat, and the menu bar's openWindow brings this one forward rather
    // than opening another.
    Window("Bossanova", id: "main") {
      RootView(model: model)
        .environment(updater)
        .task {
          // Before anything this copy would start, which the one in Applications starts instead.
          if let updater, AppMover.offerMove(updater) { return }
          (delegate.model, delegate.showMain) = (model, { openWindow(id: "main") })
          delegate.willTerminate = { [updater] in updater?.applicationWillTerminate() }
          notifier.showMain = delegate.showMain
          if Self.launchesInBackground { NSApp.setActivationPolicy(.regular) }
          AppIcon.apply(.current)
          if !isFake {
            notifier.start()
            letInNotifier.start()
          }
          if !isFake, !Self.isSandboxed {
            deviceJoinNotifier.start()
            supervisor.start()
            sleepReporter.start()
            startUpdates()
            model.startPollingDeviceJoins()
            model.startRecoveryPhraseCheck()
          }
          if !isFake, !Self.isSandboxed, supervisor.boss != nil {
            model.runBoss = { [supervisor] args in _ = try await supervisor.runBoss(args) }
            model.cloudAccess = LocalCloudAccess(supervisor: supervisor)
          }
          if !isFake, !Self.isSandboxed, supervisor.managesDaemon {
            model.startDaemon = { [supervisor] in supervisor.startAgain() }
          }
          model.startFollowingBackend()
          if !isFake { model.startAutomaticEnrolment() }
          if !isFake { LastPlace.reopen(in: model) }
        }
        .onChange(of: IntentRouter.shared.pending, initial: true) { _, request in
          switch request {
          case .needsYou: model.sidebarSelection = .view(.needs)
          case .newSession: model.isNewSessionShown = true
          case nil: break
          }
          IntentRouter.shared.pending = nil
        }
        // Signing in creates the roster, and finishing the first run ends its own recovery step;
        // either may leave a person who still needs a recovery phrase.
        .onChange(of: model.account?.isSignedIn == true) { _, signedIn in
          if signedIn, !isFake, !Self.isSandboxed { model.startRecoveryPhraseCheck() }
        }
        .onChange(of: model.hasCompletedFirstRun) { _, done in
          if done, !isFake, !Self.isSandboxed { model.startRecoveryPhraseCheck() }
        }
        .onChange(of: supervisor.state, initial: true) { before, state in
          model.daemon = AppModel.DaemonInfo(state, managed: supervisor.managesDaemon)
          // The list read failed while bossd was down; it reads again now rather than at its next try.
          if state == .running, before == .starting { model.router.readAgain() }
        }
    }
    .defaultSize(width: 1440, height: 900)
    // Things' window: no title bar; the panes run to the top edge under the window's buttons.
    .windowStyle(.hiddenTitleBar)
    .commands { BossCommands(app: model, updater: updater) }

    Settings {
      SettingsView(model: model)
        .environment(updater)
    }

    // The dialogs open as windows of their own, sized to what they hold, centred, and never
    // reopened by a relaunch.
    Window("New Session", id: NewSessionWindow.id) {
      NewSessionWindow(model: model)
    }
    .windowResizability(.contentSize)
    .defaultPosition(.center)
    .restorationBehavior(.disabled)

    WindowGroup("New Chat", id: NewChatWindow.id, for: String.self) { $sessionID in
      if let sessionID { NewChatWindow(model: model, sessionID: sessionID) }
    }
    .windowResizability(.contentSize)
    .defaultPosition(.center)
    .restorationBehavior(.disabled)

    MenuBarExtra {
      MenuBarContent(model: model)
        .environment(updater)
    } label: {
      MenuBarLabel()
    }
    .menuBarExtraStyle(.window)
  }

  /// Follows releases of the app, and brings this Mac's bossd up to the app that is running.
  private func startUpdates() {
    guard let updater else { return }
    supervisor.agentsChanged = { [updater] in updater.agents = $0 }
    updater.retryAgents = { [supervisor] in supervisor.updateNow() }
    // None of these is kept by a relaunch.
    updater.isBusy = { [model] in
      model.holdsUnsavedReply || NSApp.modalWindow != nil
        || NSApp.windows.contains { w in w.isVisible && (w.attachedSheet != nil || Self.dialogs.contains { w.identifier?.rawValue.contains($0) == true }) }
    }
    updater.willRelaunch = { [model] in LastPlace.save(model) }
    updater.start()
    supervisor.keepCurrent()
  }

  private static let dialogs = [NewSessionWindow.id, NewChatWindow.id]
}

extension AppModel.DaemonInfo {
  init?(_ state: DaemonSupervisor.State, managed: Bool) {
    switch state {
    case .unknown: return nil
    case .running: self.init(phase: .running, isManagedByApp: managed)
    case .starting: self.init(phase: .starting, isManagedByApp: managed)
    case .stopped(let why): self.init(phase: .stopped(why), isManagedByApp: managed)
    }
  }
}
