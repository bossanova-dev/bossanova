import BossApp
import BossClient
import BossCore
import Testing

/// Updating and restarting a computer as a person sees it: followed until it is back, then named.
@Suite @MainActor struct SoftwareUpdaterTests {
  final class Said { var lines: [String] = [] }

  let fake = FakeBackend.designed()
  let said = Said()
  var machineID: String { fake.world.machines[0].id }

  func updater() -> SoftwareUpdater {
    let (fake, said) = (fake, said)
    return SoftwareUpdater(
      machineID: machineID, hostname: "studio", pause: .milliseconds(1), backend: { fake }, say: { text, _ in said.lines.append(text) })
  }

  func untilBack(_ u: SoftwareUpdater) async throws {
    for _ in 0..<2000 where u.isBusy { try await Task.sleep(for: .milliseconds(1)) }
    #expect(!u.isBusy)
  }

  @Test("An update is followed until the computer is back on the new version @upgrade.AC542601")
  func anUpdateIsFollowed() async throws {
    let u = updater()
    await u.load()
    #expect(u.software?.update == "1.237.0")
    await u.update()
    #expect(u.isBusy)
    try await untilBack(u)
    #expect(u.software == MachineSoftware(version: "1.237.0", latest: "1.237.0", state: .current))
    #expect(said.lines == ["studio is on 1.237.0"])
  }

  @Test("A restart keeps the version and says so @upgrade.AC542602")
  func aRestartIsFollowed() async throws {
    let u = updater()
    await u.load()
    #expect(u.software?.restartWarning == "It is offline for a few seconds. Open chats carry on. 1 background run stops.")
    await u.restart()
    try await untilBack(u)
    #expect(u.software?.version == "1.236.0")
    #expect(said.lines == ["studio restarted"])
  }
}
