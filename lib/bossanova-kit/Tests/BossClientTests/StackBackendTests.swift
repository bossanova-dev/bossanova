import BossApp
import BossCore
import BossProto
import Dependencies
import Foundation
import Testing

@testable import BossClient

/// Stacks, the merge order and moves: each call that changes something leaves with a viewer
/// signature over what bosso relays, for the machine it is about.
@Suite struct StackBackendTests {
  @Test func stackChangesAreSignedForTheSessionsMachine() async throws {
    let mac = try SignedMac()
    try await mac.backend.changeStack(sessionID: "sess_1", .unstack)
    let request = try mac.request("ProxyUpdateSession")
    let statement = try mac.statement(of: request)
    #expect(statement.daemonID == "dmn_test")
    #expect(statement.command == ViewerCommand.updateSession(try mac.sent(Bossanova_V1_ProxyUpdateSessionRequest.self, request)))
    // Zero takes it off its stack, so it is sent and signed for, not left out.
    #expect(statement.command.updateSession.hasStackOnPrNumber && statement.command.updateSession.stackOnPrNumber == 0)
  }

  @Test func theSameCodeAnswerIsSigned() async throws {
    let mac = try SignedMac()
    try await mac.backend.changeStack(sessionID: "sess_1", .sameCode(otherSessionID: "sess_2", shouldIgnore: true))
    let answer = try mac.statement(of: try mac.request("ProxyUpdateSession")).command.updateSession.sameCode
    #expect(answer.otherSessionID == "sess_2" && answer.shouldIgnore)
  }

  @Test("A merge run is signed for the commits shown @sessions.AC563602") func aMergeRunIsSignedForTheCommitsShown() async throws {
    let mac = try SignedMac()
    let place = MergePlace(machineID: "dmn_test", repoID: "repo_1", name: "web")
    try await mac.backend.startMerging(place, [MergePick(sessionID: "sess_1", headSHA: "abc123")])
    let request = try mac.request("ProxyRunMergeOrder")
    let statement = try mac.statement(of: request)
    #expect(statement.daemonID == "dmn_test")
    #expect(statement.command == ViewerCommand.runMergeOrder(try mac.sent(Bossanova_V1_ProxyRunMergeOrderRequest.self, request)))
    #expect(statement.command.runMergeOrder.picks.map(\.expectedHeadSha) == ["abc123"])
  }

  @Test func aMoveIsSignedForTheMachineTheSessionLeaves() async throws {
    let mac = try SignedMac()
    var s = Session(id: "sess_1", title: "Fix")
    s.daemonID = "dmn_test"
    try await mac.backend.move(s, to: "dmn_other")
    let statement = try mac.statement(of: try mac.request("TransferSession"))
    #expect(statement.daemonID == "dmn_test")
    #expect(statement.command.transfer.targetDaemonID == "dmn_other")
  }

  @MainActor func model(_ fake: FakeBackend, _ body: (AppModel) async throws -> Void) async throws {
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let m = AppModel()
      m.mergeRunPoll = .milliseconds(5)
      try await body(m)
    }
  }

  func until(_ done: @MainActor () -> Bool) async -> Bool {
    for _ in 0..<200 {
      if await done() { return true }
      try? await Task.sleep(for: .milliseconds(10))
    }
    return false
  }

  @Test("How a merge run ended is told, and stays until it is closed @sessions.AC559704") @MainActor func theEndOfARunIsTold() async throws {
    let fake = FakeBackend.preview()
    let place = MergePlace(machineID: "m", repoID: "r", name: "web")
    let item = MergeOrder.Item(sessionID: "a", prNumber: 1, headSHA: "abc")
    fake.update { $0.mergeOrders[place.id] = MergeOrderReading(order: MergeOrder(groups: [.init(kind: .independent, items: [item])])) }
    try await model(fake) { m in
      m.startMerging(place, [MergePick(sessionID: "a", headSHA: "abc")])
      #expect(await until { fake.world.mergeOrders[place.id]?.order.isRunning == true })
      #expect(m.banner == nil)
      var merged = item
      merged.state = .merged
      fake.update {
        $0.mergeOrders[place.id] = MergeOrderReading(order: MergeOrder(), lastRun: MergeOrder(groups: [.init(kind: .independent, items: [merged])]))
      }
      #expect(await until { m.banner != nil })
      #expect(m.banner?.text == "Merged #1" && m.banner?.isError == false && m.banner?.stays == nil)
    }
  }

  @Test("A computer that can't take the session says why, and nothing starts @sessions.AC563603") @MainActor func aRefusedMove() async throws {
    let fake = FakeBackend.preview()
    let s = try #require(fake.world.sessions.first)
    let other = Machine(id: "other", hostname: "studio", isOnline: true)
    fake.update { $0.moveRefusals[s.id] = "It needs Xcode." }
    try await model(fake) { m in
      let choice = MoveChoice(s, model: m)
      let target = choice.target(among: choice.computers([other], offline: [Machine(id: "off", hostname: "attic", isOnline: false)]))
      #expect(target == other && choice.note(to: target) == "Asking studio…")
      await choice.check(target)
      #expect(choice.note(to: target) == "It needs Xcode.")
      #expect(await !choice.start(to: target))
      fake.update { $0.moveRefusals = [:] }
      await choice.check(target)
      #expect(await choice.start(to: target))
      #expect(fake.calls.contains("move \(s.id) other"))
      #expect(choice.explanation.contains("uncommitted changes"))
      var quick = s
      quick.branchName = ""
      #expect(MoveChoice(quick, model: m).explanation.contains("did not push stays here"))
    }
  }
}
