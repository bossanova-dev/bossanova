import BossApp
import BossClient
import BossCore
import Dependencies
import SwiftUI
import Testing
import UIKit

@testable import BossMobile

/// What else can show while a person compares a computer's fingerprint, and what the cloud's name
/// for it looks like where they are asked to.
@MainActor
@Suite(.serialized) struct ConfirmComputerTests {
  static func device(_ id: String = "d", trust: ComputerTrust = .unconfirmed, name: String = "delta") -> DeviceList.Device {
    DeviceList.Device(
      id: id, kind: .daemon, label: name, cloudID: "c", fingerprint: "ROGU-EROG-UERO-GUER", addedAt: Date(timeIntervalSince1970: 0), trust: trust)
  }

  static func model(_ devices: [DeviceList.Device]) -> AppModel {
    let model = AppModel(preferences: UserDefaults(suiteName: "compare-\(UUID().uuidString)")!)
    model.previewDevices = DeviceList(preview: devices)
    return model
  }

  @MainActor final class Screen {
    let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 390, height: 844))

    init<V: View>(_ view: V) async throws {
      window.rootViewController = UIHostingController(rootView: view)
      window.isHidden = false
      try await settle()
    }

    func settle() async throws {
      window.layoutIfNeeded()
      try await Task.sleep(for: .milliseconds(900))
    }

    func picture() throws -> Data {
      let image = UIGraphicsImageRenderer(bounds: window.bounds).image { window.layer.render(in: $0.cgContext) }
      return try #require(image.pngData())
    }

    func showsBanner(_ model: AppModel) async throws -> Bool {
      let plain = try picture()
      model.banner = .init(text: "Fingerprint\nGENU-INEG-ENUI-NEGE", isError: true)
      try await settle()
      return try picture() != plain
    }
  }

  @Test("no banner covers the sheet that confirms a computer, and it shows once the sheet is gone @device-roster.AC536101")
  func noBannerCoversTheSheet() async throws {
    let device = Self.device()
    let model = Self.model([device])
    let sheet = try await Screen(ConfirmComputerSheet(device: device, model: model).environment(model))
    #expect(try await !sheet.showsBanner(model))
    #expect(model.visibleBanner == nil)
    let push = PushRegistration(model: model)
    #expect(push.presentation(about: "s") == [.list])

    sheet.window.rootViewController = UIViewController()
    try await sheet.settle()
    #expect(model.visibleBanner != nil)
    #expect(push.presentation(about: "s") == [.banner, .list, .sound])
  }

  @Test("no banner covers the list of computers to compare @device-roster.AC536101", arguments: [ComputerTrust.unconfirmed, .changed, .trusted])
  func noBannerCoversTheRows(_ trust: ComputerTrust) async throws {
    try await withDependencies { $0.backend = BackendRouter(FakeBackend.preview()) } operation: {
      let model = Self.model([Self.device(trust: trust)])
      model.requestedSettingsPage = .devices
      let settings = try await Screen(SettingsScreen(model: model))
      #expect(try await settings.showsBanner(model) == (trust == .trusted))
    }
  }

  @Test("the sheet confirms nothing once its fingerprint left the list @device-roster.AC536105")
  func theSheetStaysWithItsFingerprint() async throws {
    let device = Self.device()
    let here = try await Screen(ConfirmComputerSheet(device: device, model: Self.model([device]))).picture()
    let gone = ConfirmComputerSheet(device: device, model: Self.model([Self.device("other")]))
    #expect(gone.listed == nil)
    #expect(try await Screen(gone).picture() != here)
  }

  @Test("the reply box quotes and cuts the cloud's name for a computer @device-roster.AC536104", arguments: [ComputerTrust.unconfirmed, .changed])
  func theReplyBoxQuotesTheName(_ trust: ComputerTrust) {
    let words = ChatScreen.trustWords(Self.device(trust: trust, name: "GENU-INEG-ENUI-NEGE" + String(repeating: "x", count: 100)), [])
    let quoted = "“GENU-INEG-ENUI-NEGExxxxxxxxxxxxxxxxxxxx…”"
    #expect(words.why.contains(quoted))
    #expect(words.action.hasSuffix("\(quoted)…"))
  }

  /// A cut name draws the same however long it was. Its letters are narrow, so that a whole one
  /// would fit the button too.
  @Test("the terminal and the review page cut the cloud's name for a computer @device-roster.AC536104", arguments: [true, false])
  func theScreensCutTheName(isTerminal: Bool) async throws {
    let backend = FakeBackend.preview()
    backend.update { world in
      world.unconfirmedMachines = ["c"]
      for i in world.sessions.indices { world.sessions[i].daemonID = "c" }
    }
    // The review page asks to confirm the computer once there is no page to show.
    let router = isTerminal ? BackendRouter(backend) : BackendRouter(UnconfiguredBackend())
    try await withDependencies { $0.backend = router } operation: {
      let cut = try await Self.picture(String(repeating: "l", count: 60), isTerminal, backend)
      let shorter = try await Self.picture(String(repeating: "l", count: 45), isTerminal, backend)
      let whole = try await Self.picture("delta", isTerminal, backend)
      #expect(shorter == cut)
      #expect(whole != cut)
    }
  }

  /// The terminal or review page of a computer this iPhone has not confirmed and the cloud calls `name`.
  static func picture(_ name: String, _ isTerminal: Bool, _ backend: FakeBackend) async throws -> Data {
    let session = try #require(backend.world.sessions.first { $0.id == "s-question" })
    let chat = try #require(backend.world.chats[session.id]?.first)
    let model = model([device(name: name)])
    return try await isTerminal
      ? Screen(TerminalScreen(session: session, model: model, chat: chat)).picture()
      : Screen(ReviewScreen(session: session, model: model)).picture()
  }
}
