import Testing

@testable import BossCore

struct FreeTierTests {
  @Test func refusalSaysWhatToDoWithoutACommand() {
    #expect(
      FreeTier.refusedMessage(maxMachineCount: 2)
        == "Free covers 2 computers. Start Cloud ($9 a month per seat) to add this one, or remove one of your computers in the web app.")
  }
}
