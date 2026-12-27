import AppKit
import BossClient
import BossDaemon
import BossUI
import Dependencies
import SwiftUI

@main
struct BossanovaApp: App {
  @NSApplicationDelegateAdaptor private var delegate: BossAppDelegate
  @Environment(\.openWindow) private var openWindow
  @State private var model: AppModel
  @State private var notifier: NeedsYouNotifier
  @State private var deviceJoinNotifier: DeviceJoinNotifier
  @State private var supervisor = DaemonSupervisor()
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
    KeychainScope.neverAsk()
    if Self.launchesInBackground { MainActor.assumeIsolated { _ = NSApplication.shared.setActivationPolicy(.accessory) } }
    MainActor.assumeIsolated { Palette.paintWindowGrounds() }
    // UI tests and demos run against the fixed preview world with a pinned clock.
    let fake = ProcessInfo.processInfo.environment["BOSS_FAKE_BACKEND"] != nil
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
    _model = State(initialValue: model)
    _notifier = State(initialValue: NeedsYouNotifier(model: model))
    _deviceJoinNotifier = State(initialValue: DeviceJoinNotifier(model: model))
  }

  var body: some Scene {
    // One window: every window would show the same selection, so a second one only doubled the
    // terminals attached to a chat, and the menu bar's openWindow brings this one forward rather
    // than opening another.
    Window("Bossanova", id: "main") {
      RootView(model: model)
        .task {
          (delegate.model, delegate.showMain) = (model, { openWindow(id: "main") })
          notifier.showMain = delegate.showMain
          if Self.launchesInBackground { NSApp.setActivationPolicy(.regular) }
          AppIcon.apply(.current)
          if !isFake {
            notifier.start()
          }
          if !isFake, !Self.isSandboxed {
            deviceJoinNotifier.start()
            supervisor.start()
            model.startPollingDeviceJoins()
            model.startRecoveryPhraseCheck()
          }
          if !isFake, !Self.isSandboxed, supervisor.boss != nil {
            model.runBoss = { [supervisor] args in try await supervisor.runBoss(args) }
          }
          if !isFake, !Self.isSandboxed, supervisor.managesDaemon {
            model.startDaemon = { [supervisor] in supervisor.startAgain() }
          }
          model.startFollowingBackend()
          if !isFake { model.startAutomaticEnrolment() }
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
    .commands { BossCommands() }

    Settings {
      SettingsView(model: model)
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
    } label: {
      MenuBarLabel()
    }
    .menuBarExtraStyle(.window)
  }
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
