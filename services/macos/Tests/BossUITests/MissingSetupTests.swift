import BossCore
import Testing

@testable import BossUI

@Suite struct MissingSetupTests {
  let docs = Repository(id: "acme/docs", displayName: "docs", originURL: "https://github.com/acme/docs", machineRepoIDs: ["delta": "r-docs"])
  let delta = Machine(id: "delta", hostname: "delta", isOnline: true)
  let alpha = Machine(id: "alpha", hostname: "alpha", isOnline: true)

  @Test("New session asks for a repository, then for a computer that is on @sessions.AC548501")
  func aSessionSaysWhatItNeeds() {
    #expect(MissingSetup.session(repositories: [], repository: nil, machines: [delta], isRead: true) == .repository)
    #expect(MissingSetup.session(repositories: [], repository: nil, machines: [], isRead: false) == nil)
    #expect(MissingSetup.session(repositories: [docs], repository: docs, machines: [delta], isRead: true) == nil)
    let off = Machine(id: "delta", hostname: "delta", isOnline: false)
    #expect(
      MissingSetup.session(repositories: [docs], repository: docs, machines: [off, alpha], isRead: true)
        == .computer("No computer with docs is online. Open Bossanova on delta, then come back."))
  }

  @Test func aScheduleSaysWhatItNeeds() {
    #expect(MissingSetup.schedule(repositories: [], machine: "", machines: [delta], isRead: true) == .repository)
    #expect(MissingSetup.schedule(repositories: [docs], machine: "delta", machines: [delta], isRead: true) == nil)
    #expect(
      MissingSetup.schedule(repositories: [docs], machine: "alpha", machines: [alpha, delta], isRead: true)
        == .computer("alpha has no repository yet. Add one there, or pick another computer."))
  }
}
