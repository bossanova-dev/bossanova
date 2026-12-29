import BossApp
import BossClient
import Dependencies
import Foundation
import Testing

@testable import BossUI

@MainActor
@Suite struct LetInNotifierTests {
  static func device(_ id: String, _ label: String, addedBy: String = "") -> DeviceList.Device {
    DeviceList.Device(id: id, kind: .browser, label: label, fingerprint: "2SKD-EGZR-YBO6-MFTQ", addedAt: .distantPast, addedBy: addedBy)
  }

  @Test("says once that a device was let in, and nothing of those from before @device-roster.AC561205")
  func aLetInDeviceIsToldOnce() async {
    await withDependencies {
      $0.backend = BackendRouter(FakeBackend.preview())
    } operation: {
      let model = AppModel()
      let preferences = UserDefaults(suiteName: "let-in-\(UUID())")!
      var told: [LetInNotifier.Delivery] = []
      let notifier = LetInNotifier(model: model, preferences: preferences) { told.append($0) }
      let before = Self.device("old", "Safari on Mac")
      model.previewDevices = DeviceList(preview: [before], newDevices: NewDevices(letsIn: true), letIn: ["old"])
      await notifier.check()
      #expect(told.isEmpty)

      let computer = DeviceList.Device(id: "dev-alpha", kind: .daemon, label: "alpha", fingerprint: "", addedAt: .distantPast)
      let new = Self.device("new", "Chrome on Windows", addedBy: "dev-alpha")
      model.previewDevices = DeviceList(preview: [before, computer, new], newDevices: NewDevices(letsIn: true), letIn: ["old", "new"])
      await notifier.check()
      await notifier.check()
      #expect(told == [.init(deviceID: "new", body: "Somebody signed in on Chrome on Windows, and alpha let it in. If it wasn’t you, remove it.")])
    }
  }
}
