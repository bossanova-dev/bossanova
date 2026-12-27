import Testing

@testable import BossCore

@Suite struct AddedAgentsTests {
  @Test func aFreshReadChangesTheAgentsAndLeavesOtherEditsAlone() {
    let goose = AddedAgent(name: "goose", title: "Goose")
    var edited = MachineSettings(worktreeBaseDir: "/typed", pollIntervalSeconds: 60, defaultAgent: "goose")
    edited.addedAgents = [goose]
    #expect(edited.title(ofAgent: "goose") == "Goose")

    var fresh = MachineSettings(worktreeBaseDir: "/saved", pollIntervalSeconds: 60, defaultAgent: "claude")
    fresh.addedAgents = []
    edited.adoptAgents(of: fresh)
    #expect(edited.addedAgents.isEmpty)
    #expect(edited.defaultAgent == "claude")
    #expect(edited.worktreeBaseDir == "/typed")
  }

  @Test func aSearchReadsTheNameAndWhatItIs() {
    let goose = AddableAgent(name: "goose", title: "Goose", summary: "A local, extensible agent")
    #expect(goose.matches("  GOO "))
    #expect(goose.matches("extensible  agent"))
    #expect(!goose.matches("mistral"))
  }
}

@Test("a computer the cloud may only watch takes no changes @upgrade.AC544803")
func watchedComputerIsReadOnly() {
  #expect(MachineSettings(cloudControl: CloudAccess.full.label).isChangeable)
  #expect(MachineSettings().isChangeable)
  #expect(!MachineSettings(cloudControl: CloudAccess.viewOnly.label).isChangeable)
}
