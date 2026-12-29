import AppKit
import BossClient
import BossCore
import Dependencies
import Foundation
import Sharing
import UserNotifications

/// Says on this Mac, once for each, that a computer let a new device in because somebody signed in on
/// it. The words are the email's, and a click opens the devices.
@MainActor
public final class LetInNotifier {
  struct Delivery: Equatable {
    var deviceID: String
    var body: String
  }

  nonisolated static let screenKey = "screen"
  static let title = "A new device can read your sessions"
  static let interval: Duration = .seconds(60)

  let model: AppModel
  let preferences: UserDefaults
  let deliver: @MainActor (Delivery) -> Void
  @SharedReader(.machines) private var machines
  private var task: Task<Void, Never>?

  public convenience init(model: AppModel) { self.init(model: model, preferences: .standard, deliver: Self.post) }

  init(model: AppModel, preferences: UserDefaults, deliver: @escaping @MainActor (Delivery) -> Void) {
    self.model = model
    self.preferences = preferences
    self.deliver = deliver
  }

  public func start() {
    guard task == nil else { return }
    task = Task { [weak self] in
      while !Task.isCancelled {
        await self?.check()
        try? await Task.sleep(for: Self.interval)
      }
    }
  }

  func check() async {
    guard let list = model.devices else { return }
    let key = "letInTold.\(model.account?.environment?.name ?? "").\(model.account?.accountScope ?? "")"
    await list.refreshLetIn()
    // Nothing is known until the setting has been read, and the account can change meanwhile.
    guard list === model.devices, list.newDevices != nil else { return }
    let known = preferences.stringArray(forKey: key)
    let new = list.letIn.filter { known?.contains($0.id) != true }
    guard known == nil || !new.isEmpty else { return }
    preferences.set((known ?? []) + new.map(\.id), forKey: key)
    // The first look finds the devices from before this Mac could say so.
    guard known != nil else { return }
    for device in new { deliver(Delivery(deviceID: device.id, body: Self.body(device, in: list, machines))) }
  }

  static func body(_ device: DeviceList.Device, in list: DeviceList, _ machines: [Machine]) -> String {
    let computer = list.devices?.first { $0.id == device.addedBy }?.title(machines)
    return "Somebody signed in on \(device.title(machines))\(computer.map { ", and \($0) let it in" } ?? ""). If it wasn’t you, remove it."
  }

  static func open(in model: AppModel) {
    model.requestedSettingsPage = .devices
    model.settingsOpenRequest += 1
    NSApp?.activate()
  }

  private static func post(_ delivery: Delivery) {
    let content = UNMutableNotificationContent()
    (content.title, content.body, content.userInfo) = (title, delivery.body, [screenKey: "devices"])
    content.sound = .default
    let request = UNNotificationRequest(identifier: "let-in-\(delivery.deviceID)", content: content, trigger: nil)
    Task {
      await NotificationPermission.asked()
      try? await UNUserNotificationCenter.current().add(request)
    }
  }
}
