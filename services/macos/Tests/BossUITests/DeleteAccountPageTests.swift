import AppKit
import BossClient
import Dependencies
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

@MainActor @Suite struct DeleteAccountPageTests {
  @Test("Once the account is gone, Settings moves to the page that says so @onboarding-auth.AC545501")
  func anAccountThatIsGoneLeavesItsPage() async throws {
    let backend = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(backend) } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(CloudTokens(accessToken: "a", refreshToken: "r", email: "dave@example.com", environment: .production))),
        local: { backend }, enrolmentStore: MemoryDeviceEnrolmentStore(), deviceKeyStore: { _ in MemoryDeviceKeyStore() },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(), enrolmentRefresher: { _, _ in .empty })
      _ = account.initialBackend()
      var opened: [SettingsView.Page] = []
      var isShown = false
      let window = OffscreenWindow(width: 700, height: 600)
      defer { window.close() }
      window.contentView = NSHostingView(
        rootView: NavigationStack { DeleteAccountPage(account: account).onAppear { isShown = true } }
          .environment(\.openSettingsPage) { opened.append($0) })
      window.orderFront(nil)
      for _ in 0..<500 where !isShown { try await Task.sleep(for: .milliseconds(20)) }
      try await Task.sleep(for: .milliseconds(100))
      account.forgetDeletedAccount()
      for _ in 0..<500 where opened.isEmpty { try await Task.sleep(for: .milliseconds(20)) }
      #expect(opened == [.account])
    }
  }
}
