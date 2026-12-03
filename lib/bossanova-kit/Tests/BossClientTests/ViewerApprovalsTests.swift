import BossCore
import Foundation
import Testing

@testable import BossClient

@Suite struct ViewerApprovalsTests {
  static let fingerprint = "ABCD-EFGH-IJKL-MNOP"

  func fake(approved: Bool = false, onAccount: Bool = true) -> FakeBackend {
    var w = FakeBackend.World()
    w.localViewerDevices = [LocalViewerDevice(id: "v1", label: "Safari on macOS", fingerprint: Self.fingerprint, isApproved: approved)]
    w.viewerDevices = onAccount ? [ViewerDevice(id: "v1", label: "Safari on macOS")] : []
    return FakeBackend(w)
  }

  /// A wrong fingerprint is refused before the daemon hears of it, and nothing is approved.
  @Test func aWrongFingerprintIsRefusedAndNeverSent() async throws {
    let fake = fake()
    let device = try #require(fake.world.localViewerDevices.first)
    await #expect(throws: ViewerDeviceActions.mismatch) {
      try await ViewerDeviceActions.approve(device, typed: "ABCD-EFGH-IJKL-MNOQ", on: fake)
    }
    await #expect(throws: ViewerDeviceActions.mismatch) {
      try await ViewerDeviceActions.approve(device, typed: "", on: fake)
    }
    #expect(fake.calls.isEmpty)
    #expect(fake.world.localViewerDevices.first?.isApproved == false)
  }

  /// The daemon gets what the person typed, grouped, and checks it again itself.
  @Test func theTypedFingerprintApprovesTheBrowser() async throws {
    let fake = fake()
    let device = try #require(fake.world.localViewerDevices.first)
    try await ViewerDeviceActions.approve(device, typed: "abcdefghijklmnop", on: fake)
    #expect(fake.calls == ["approveViewer v1 \(Self.fingerprint)"])
    #expect(fake.world.localViewerDevices.first?.isApproved == true)
  }

  /// As the web's Remove, and `boss viewer revoke` here: this machine's approval goes first, then
  /// the registration, after which the browser no longer asks.
  @Test func removingAnApprovedBrowserRevokesItHereThenDeletesItsRegistration() async throws {
    let fake = fake(approved: true)
    let row = try #require(try await ViewerDeviceActions.list(on: fake, account: fake).approved.first)
    try await ViewerDeviceActions.remove(row, on: fake, account: fake)
    #expect(fake.calls == ["revokeViewer v1", "deleteViewer v1"])
    #expect(try await ViewerDeviceActions.list(on: fake, account: fake).isEmpty)
  }

  /// A request was never trusted here, so removing it only deletes the registration.
  @Test func removingARequestOnlyDeletesItsRegistration() async throws {
    let fake = fake()
    let row = try #require(try await ViewerDeviceActions.list(on: fake, account: fake).pending.first)
    try await ViewerDeviceActions.remove(row, on: fake, account: fake)
    #expect(fake.calls == ["deleteViewer v1"])
  }

  /// Signed out the account cannot be read, yet this machine's approvals still list and revoke.
  @Test func withoutAnAccountApprovalsStillListAndRevoke() async throws {
    let machine = fake(approved: true, onAccount: false)
    let list = try await ViewerDeviceActions.list(on: machine, account: UnconfiguredBackend())
    let row = try #require(list.approved.first)
    #expect(!row.isOnAccount)
    try await ViewerDeviceActions.remove(row, on: machine, account: UnconfiguredBackend())
    #expect(machine.calls == ["revokeViewer v1"])
  }
}
