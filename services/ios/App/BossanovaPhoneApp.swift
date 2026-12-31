import BossApp
import BossClient
import BossCore
import BossCrash
import BossMobile
import Dependencies
import SwiftUI
import UserNotifications

/// Passes on what iOS tells only an app delegate: the token Apple issued, and a push that shows nothing.
final class PhoneAppDelegate: NSObject, UIApplicationDelegate {
  var push: PushRegistration?

  func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken token: Data) {
    Task { await push?.received(token) }
  }

  func application(
    _ application: UIApplication, didReceiveRemoteNotification info: [AnyHashable: Any],
    fetchCompletionHandler done: @escaping (UIBackgroundFetchResult) -> Void
  ) {
    if let gone = info[PushRegistration.goneKey] as? String { return PushRegistration.takeBack(gone) { done(.newData) } }
    guard let push, PushRegistration.saysNothingNeedsYou(info), application.applicationState == .background else { return done(.noData) }
    Task {
      await push.endCard()
      done(.newData)
    }
  }
}

@main
struct BossanovaPhoneApp: App {
  @UIApplicationDelegateAdaptor private var delegate: PhoneAppDelegate
  @State private var model: AppModel
  @State private var push: PushRegistration?
  /// Answers the Apple Watch app, which can start this one with nothing on screen.
  @State private var watch: WatchBridge
  /// The preview world, for screenshots and demos: no sign-in, no saved snapshot, a pinned clock.
  private let isFake: Bool

  init() {
    let fake = ProcessInfo.processInfo.environment["BOSS_FAKE_BACKEND"] != nil
    isFake = fake
    MainActor.assumeIsolated { CrashReports.start() }
    // A phone runs no bossd, so signed out there is nothing to read.
    let account = MainActor.assumeIsolated { AccountModel(local: { UnconfiguredBackend() }) }
    let backend: any BossBackend = fake ? DemoRoute.backend() : MainActor.assumeIsolated { account.initialBackend() }
    // The last list shows at once while the first read is on its way.
    if !fake, let snapshot = SessionSnapshot.load() { SessionList.launchValue = snapshot }
    prepareDependencies {
      $0.backend = BackendRouter(backend)
      if fake { $0.date = .constant(FakeBackend.previewNow) } else { $0.transcriptStore = TranscriptStore() }
    }
    let model = MainActor.assumeIsolated { AppModel(account: account) }
    model.setWindowLayout(.compact)
    if !fake {
      model.heldStore = HeldMessageStore()
      model.draftStore = DraftStore()
    }
    MainActor.assumeIsolated {
      let sent = fake ? URL.temporaryDirectory.appending(path: "sent-\(UUID().uuidString)") : URL.applicationSupportDirectory.appending(path: "sent-files")
      model.sentFiles.directory = sent
    }
    _model = State(initialValue: model)
    let push = fake ? nil : MainActor.assumeIsolated { PushRegistration(model: model) }
    _push = State(initialValue: push)
    _watch = State(initialValue: MainActor.assumeIsolated { WatchBridge.live(model: model, isSignedIn: { fake || account.isSignedIn }) })
    // Before launch ends, or iOS drops the tap that launched the app.
    if let push {
      UNUserNotificationCenter.current().delegate = push
      delegate.push = push
    }
  }

  var body: some Scene {
    WindowGroup {
      PhoneRoot(model: model, needsSignIn: !isFake, push: push, watch: watch)
        .task {
          model.startFollowingBackend()
          if isFake {
            DemoRoute.current?.apply(to: model)
          } else {
            model.startAutomaticEnrolment()
          }
        }
    }
  }
}
