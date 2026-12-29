import BossApp
import BossClient
import Dependencies
import Foundation
import Testing

@testable import BossMobile

@Test @MainActor func checkingAChangedComputerSendsTheFilesItRefused() async throws {
  let backend = FakeBackend.preview()
  let computer = try #require(backend.world.machines.first)
  backend.update { $0.unconfirmedMachines = [computer.id] }
  let photo = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).png")
  try Data([1]).write(to: photo)
  defer { try? FileManager.default.removeItem(at: photo) }
  let list = DeviceList(
    preview: [
      DeviceList.Device(
        id: "dev-1", kind: .daemon, label: "", cloudID: computer.id, fingerprint: "K7QN-W2FD-6XHB-M4TR", addedAt: Date(), trust: .unconfirmed)
    ],
    trusts: { d in backend.update { $0.unconfirmedMachines.remove(d.cloudID) } })

  let files = ReplyFiles(route: .uploads(try #require(backend.uploadChannel(sessionID: "s", chatID: "c", daemonID: computer.id))))
  files.add([photo])
  while files.isUploading { await Task.yield() }
  #expect(files.failures == [SealedAttachCustodyError.daemonUnconfirmed.localizedDescription])
  let waiting = try #require(list.untrusted(computer.id))
  #expect(waiting.title(backend.world.machines) == computer.hostname)

  try await list.confirm(waiting)
  #expect(list.untrusted(computer.id) == nil)
  files.retry()
  while files.isUploading { await Task.yield() }
  #expect(files.failures.isEmpty && files.take().count == 1)
}
