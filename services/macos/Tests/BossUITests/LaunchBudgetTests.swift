import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI
import Testing

@testable import BossUI

/// The epic's budgets: a populated window within 0.5 seconds of launch, and 1,000 sessions in
/// the list without stalling layout. Measured on the real window hierarchy, offscreen, and
/// printed on every run; the budget is enforced with BOSS_ENFORCE_BUDGETS=1, since a shared CI
/// runner's wall clock says little about a Mac's.
@MainActor
@Suite struct LaunchBudgetTests {
  func layoutTime(_ sessions: [Session]) -> Duration {
    SessionList.launchValue = SessionList(sessions: sessions)
    defer { SessionList.launchValue = SessionList() }
    let clock = ContinuousClock()
    let start = clock.now
    let window = NSWindow(
      contentRect: CGRect(x: -20000, y: -20000, width: 1440, height: 900), styleMask: [.titled, .resizable],
      backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    let host = NSHostingView(rootView: RootView(model: AppModel(preferences: UserDefaults(suiteName: "budget-\(UUID())")!), opaqueColumns: true, showsFirstRun: false))
    window.contentView = host
    window.layoutIfNeeded()
    host.layoutSubtreeIfNeeded()
    let t = clock.now - start
    window.close()
    return t
  }

  @Test func aThousandSessionWindowLaysOutWithinBudget() async throws {
    var world = FakeBackend.World.preview
    let base = world.sessions
    world.sessions = (0..<1000).map { i in
      var s = base[i % base.count]
      s.id = "bulk-\(i)"
      s.title = "\(s.title) \(i)"
      return s
    }
    let fake = FakeBackend(world)
    try await withDependencies {
      $0.backend = BackendRouter(fake)
      $0.date = .constant(FakeBackend.previewNow)
    } operation: {
      // Launch draws from the snapshot before the backend answers.
      let cold = layoutTime(FakeBackend.World.preview.sessions)
      let small = layoutTime(FakeBackend.World.preview.sessions)
      let large = layoutTime(world.sessions)
      print("layout: cold \(cold), 8 sessions \(small), 1,000 sessions \(large)")
      if ProcessInfo.processInfo.environment["BOSS_ENFORCE_BUDGETS"] != nil {
        #expect(large < .milliseconds(500), "first layout of 1,000 sessions took \(large)")
        #expect(large < small * 2, "1,000 sessions should lay out about as fast as 8: \(large) vs \(small)")
      }
    }
  }
}
