import BossApp
import BossClient
import BossCore
import BossMobile
import Dependencies
import SwiftUI

@main
struct BossanovaPhoneApp: App {
  @State private var model: AppModel
  /// The preview world, for screenshots and demos: no sign-in, no saved snapshot, a pinned clock.
  private let isFake: Bool

  init() {
    let fake = ProcessInfo.processInfo.environment["BOSS_FAKE_BACKEND"] != nil
    isFake = fake
    // A phone runs no bossd, so signed out there is nothing to read.
    let account = MainActor.assumeIsolated { AccountModel(local: { UnconfiguredBackend() }) }
    let backend: any BossBackend = fake ? FakeBackend.preview() : MainActor.assumeIsolated { account.initialBackend() }
    // The last list shows at once while the first read is on its way.
    if !fake, let snapshot = SessionSnapshot.load() { SessionList.launchValue = snapshot }
    prepareDependencies {
      $0.backend = BackendRouter(backend)
      if fake { $0.date = .constant(FakeBackend.previewNow) }
    }
    let model = MainActor.assumeIsolated { AppModel(account: account) }
    model.setWindowLayout(.compact)
    _model = State(initialValue: model)
  }

  var body: some Scene {
    WindowGroup {
      PhoneRoot(model: model, needsSignIn: !isFake)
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
