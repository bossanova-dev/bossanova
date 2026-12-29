import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

/// What a click can confirm, and what a banner can cover, where the Mac compares a computer.
@MainActor
@Suite(.serialized) struct ConfirmComputerTests {
  static func device(_ trust: ComputerTrust, fingerprint: String = "ROGU-EROG-UERO-GUER") -> DeviceList.Device {
    DeviceList.Device(
      id: "d", kind: .daemon, label: "delta", cloudID: "c", fingerprint: fingerprint, addedAt: Date(timeIntervalSince1970: 0), trust: trust)
  }

  static func window<V: View>(_ view: V, width: CGFloat = 700, height: CGFloat = 400) async throws -> OffscreenWindow {
    let window = OffscreenWindow(width: width, height: height)
    window.contentView = NSHostingView(rootView: view.environment(\.opaqueColumns, true))
    window.orderFront(nil)
    try await Task.sleep(for: .milliseconds(200))
    return window
  }

  /// A press where the pointer is, `x` from the right and `y` from the top.
  static func click(_ window: NSWindow, right x: CGFloat, top y: CGFloat, count: Int = 1) throws {
    let size = try #require(window.contentView).bounds.size
    for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
      let event = try #require(
        NSEvent.mouseEvent(
          with: type, location: CGPoint(x: size.width - x, y: size.height - y), modifierFlags: [],
          timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: count,
          pressure: 1))
      window.sendEvent(event)
    }
  }

  static func picture(_ window: NSWindow) throws -> Data {
    let view = try #require(window.contentView)
    view.layoutSubtreeIfNeeded()
    let rep = try #require(view.bitmapImageRepForCachingDisplay(in: view.bounds))
    view.cacheDisplay(in: view.bounds, to: rep)
    return try #require(rep.tiffRepresentation)
  }

  @Test("no click on the row confirms a computer, twice over Forget old key included @device-roster.AC536103")
  func clickingTheRowTwiceConfirmsNothing() async throws {
    let list = DeviceList(preview: [Self.device(.changed)])
    var opened: [DeviceList.Device] = []
    let window = try await Self.window(
      VStack(spacing: 0) {
        ComputersSection(list: list) { opened.append($0) }
        Spacer(minLength: 0)
      })
    defer { window.close() }
    var y: CGFloat = 60
    while y < 140, list.toCompare.first?.trust == .changed {
      try Self.click(window, right: 50, top: y)
      try await Task.sleep(for: .milliseconds(50))
      y += 5
    }
    try await Task.sleep(for: .milliseconds(200))
    #expect(list.toCompare.first?.trust == .unconfirmed)
    try Self.click(window, right: 50, top: y, count: 2)
    try await Task.sleep(for: .milliseconds(200))
    #expect(list.toCompare.first?.trust == .unconfirmed)
    #expect(opened.map(\.fingerprint) == ["ROGU-EROG-UERO-GUER"])
  }

  /// The sheet with `device` over a list that has `listed`, and a click on **It matches**. Given
  /// `expected`, it clicks until that is so, as the button takes no click until it has settled.
  static func trustAfterAClick(
    comparing device: DeviceList.Device, listed: DeviceList.Device, settling: Duration, until expected: ComputerTrust? = nil
  ) async throws -> ComputerTrust? {
    let list = DeviceList(preview: [listed])
    let sheet = ConfirmComputerView(device: device, list: list, settling: settling)
    let size = NSHostingView(rootView: sheet).fittingSize
    let window = try await Self.window(sheet, width: size.width, height: size.height)
    defer { window.close() }
    for _ in 0..<20 {
      try Self.click(window, right: Scale.sp24 + 30, top: size.height - Scale.sp24 - 12)
      try await Task.sleep(for: .milliseconds(200))
      if expected == nil || list.devices?.first?.trust == expected { break }
    }
    return list.devices?.first?.trust
  }

  @Test("the sheet confirms the fingerprint it shows, but not with the click that opened it @device-roster.AC536102 @device-roster.AC536103")
  func theSheetWaitsOutADoubleClick() async throws {
    let device = Self.device(.unconfirmed)
    #expect(try await Self.trustAfterAClick(comparing: device, listed: device, settling: .seconds(60)) == .unconfirmed)
    #expect(try await Self.trustAfterAClick(comparing: device, listed: device, settling: .zero, until: .trusted) == .trusted)
  }

  @Test("the sheet confirms nothing once its fingerprint left the list @device-roster.AC536105")
  func theSheetStaysWithItsFingerprint() async throws {
    let other = Self.device(.unconfirmed, fingerprint: "2SKD-EGZR-YBO6-MFTQ")
    #expect(try await Self.trustAfterAClick(comparing: Self.device(.unconfirmed), listed: other, settling: .zero) == .unconfirmed)
  }

  @Test("the sheet says why and can be closed after a sign-out in another window @device-roster.AC536105")
  func theSheetOutlivesASignOut() async throws {
    let device = Self.device(.unconfirmed)
    let lists = [nil, DeviceList(preview: []), DeviceList(preview: [device])]
    var pictures: [Data] = []
    for list in lists {
      let window = try await Self.window(ConfirmComputerView(device: device, list: list, settling: .zero))
      defer { window.close() }
      pictures.append(try Self.picture(window))
    }
    #expect(pictures[0] == pictures[1])
    #expect(pictures[0] != pictures[2])
  }

  /// Whether Settings on `page` looks any different for a banner.
  static func showsBanner(on page: SettingsDestination, trust: ComputerTrust) async throws -> Bool {
    try await withDependencies { $0.backend = BackendRouter(FakeBackend.preview()) } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "banner-\(UUID().uuidString)")!)
      model.previewDevices = DeviceList(preview: [device(trust)])
      model.requestedSettingsPage = page
      let window = try await Self.window(SettingsView(model: model), width: 900, height: 700)
      defer { window.close() }
      try await Task.sleep(for: .milliseconds(500))
      let plain = try picture(window)
      model.banner = .init(text: "Fingerprint\nGENU-INEG-ENUI-NEGE", isError: true)
      try await Task.sleep(for: .milliseconds(500))
      return try picture(window) != plain
    }
  }

  @Test("no banner shows over the page of fingerprints to compare @device-roster.AC536101")
  func noBannerCoversAComparison() async throws {
    #expect(try await !Self.showsBanner(on: .security, trust: .unconfirmed))
    #expect(try await !Self.showsBanner(on: .security, trust: .changed))
    #expect(try await !Self.showsBanner(on: .devices, trust: .unconfirmed))
    #expect(try await Self.showsBanner(on: .security, trust: .trusted))
    #expect(try await Self.showsBanner(on: .preferences, trust: .unconfirmed))
  }
}
