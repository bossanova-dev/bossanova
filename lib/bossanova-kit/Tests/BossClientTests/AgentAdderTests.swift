import BossApp
import BossClient
import BossCore
import Testing

/// Adding an agent as a person sees it: the download followed to its end, then the agent named,
/// given a key and removed.
@Suite @MainActor struct AgentAdderTests {
  final class Page {
    var changes = 0
    var said: [String] = []
  }

  let fake = FakeBackend.designed()
  let page = Page()
  var machineID: String { fake.world.machines[0].id }

  func adder() -> AgentAdder {
    let (fake, page) = (fake, page)
    return AgentAdder(
      machineID: machineID, pause: .milliseconds(1), backend: { fake }, changed: { page.changes += 1 }, say: { text, _ in page.said.append(text) })
  }

  func eventually(_ holds: () -> Bool) async throws {
    for _ in 0..<2000 where !holds() { try await Task.sleep(for: .milliseconds(1)) }
    #expect(holds())
  }

  @Test func aDownloadIsFollowedUntilTheAgentIsReadyAndTakesAKey() async throws {
    let adder = adder()
    adder.show(.list)
    await adder.load()
    await adder.pick(try #require(adder.agent("goose")))
    let goose = AddedAgent(name: "goose", title: "Goose")
    try await eventually { adder.step == .ready(goose) }
    #expect(page.changes == 1)
    #expect(page.said.isEmpty)

    #expect(await adder.saveKey(for: goose, variable: "", value: "k") == false)
    #expect(adder.error == "Say which variable the key goes in.")
    #expect(await adder.saveKey(for: goose, variable: "OPENAI_API_KEY", value: "k"))
    #expect(try await fake.machineSettings(machineID: machineID).addedAgents == [goose])
  }

  @Test func aDownloadThatEndsAfterTheSheetClosedSaysSo() async throws {
    let adder = adder()
    await adder.load()
    await adder.pick(try #require(adder.agent("goose")))
    adder.step = nil
    try await eventually { page.said == ["Goose is ready"] }
    #expect(adder.step == nil)
  }

  @Test func aDownloadTheMachineForgotFailsInsteadOfHanging() async throws {
    let adder = adder()
    adder.show(.list)
    await adder.load()
    await adder.pick(try #require(adder.agent("goose")))
    try await fake.removeAgent(machineID: machineID, name: "goose")
    try await eventually { adder.agent("goose")?.state == .failed("The download stopped. Try again.") }
    #expect(adder.step == .installing("goose"))
  }

  @Test func oneAddedByItsCommandIsKnownByTheNameTheMachineGaveIt() async throws {
    let adder = adder()
    await adder.add(name: "", command: "my-agent acp")
    #expect(adder.error == "Give the agent a name and a command.")
    await adder.add(name: " My Agent ", command: "my-agent acp")
    let mine = AddedAgent(name: "my-agent", title: "My Agent")
    #expect(adder.step == .ready(mine))
    // A new agent needs no key.
    #expect(await adder.saveKey(for: mine, variable: "", value: ""))

    try await adder.remove(mine)
    #expect(try await fake.machineSettings(machineID: machineID).addedAgents.isEmpty)
    #expect(page.changes == 2)
  }
}
