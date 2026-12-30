import BossApp
import BossCore
import BossProto
import Dependencies
import Foundation
import Testing

@testable import BossClient

/// Answers to the offers leave signed for the computer they are for, and one answer counts for the
/// person's other computers.
@Suite struct OfferBackendTests {
  let repo = Repository(id: "web", displayName: "web", originURL: "", machineRepoIDs: ["dmn_test": "r1"])

  @Test func lookingAfterIsSignedForTheComputer() async throws {
    let mac = try SignedMac()
    try await mac.backend.setLookAfter(repo, machineID: "dmn_test", LookAfter(choice: .chosen, chosenNumbers: [671]))
    let request = try mac.request("ProxyUpdateRepo")
    let statement = try mac.statement(of: request)
    #expect(statement.daemonID == "dmn_test")
    #expect(statement.command == ViewerCommand.updateRepo(try mac.sent(Bossanova_V1_ProxyUpdateRepoRequest.self, request)))
    #expect(statement.command.updateRepo.lookAfterPrs.choice == .chosen && statement.command.updateRepo.lookAfterPrs.chosenPrNumbers == [671])
  }

  @Test func aRuleChangeIsSignedForTheComputer() async throws {
    let mac = try SignedMac()
    try await mac.backend.changeMergeRules(repo, machineID: "dmn_test", .alwaysAsk(["billing/**"]))
    let change = try mac.statement(of: try mac.request("ProxyUpdateRepo")).command.updateRepo.mergeRuleChange
    #expect(change.kind == .alwaysAsk && change.alwaysAskPaths == ["billing/**"])
  }

  @MainActor func model(_ fake: FakeBackend, _ body: (AppModel) async throws -> Void) async throws {
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: { try await body(AppModel()) }
  }

  @Test("A yes builds what fits, and the other computers stop asking @sessions.AC563802") @MainActor func aYesBuildsWhatFitsAndTheOtherComputersStopAsking() async throws {
    let fake = FakeBackend.preview()
    fake.update { $0.makeOffers(now: Date()) }
    let id = fake.world.machines[0].id
    let account = try #require(fake.world.agentAccounts[id]?.first { $0.planLeft != nil })
    var offer = try #require(PlanLeftOffer.all([.init(machineID: id, account: account)], now: Date()).first)
    offer.others = [.init(machineID: "other", account: account)]
    try await model(fake) { m in
      #expect(await m.answer(offer, shouldBuild: true))
      #expect(fake.calls.contains("plan left \(id) left [\"ACM-231\", \"ACM-228\"]"))
      #expect(fake.calls.contains("plan left other left []"))
      #expect(m.planLeftOffers([offer.source], now: Date()).isEmpty)
    }
  }

  @Test("A suggested rule ends the pass that began @sessions.AC563803") @MainActor func aSuggestedRuleEndsThePassThatBegan() async throws {
    let fake = FakeBackend.preview()
    fake.update { $0.makeOffers(now: Date()) }
    try await model(fake) { m in
      m.beginCatchUp(["s1"])
      for _ in 0..<200 where m.ruleOffer == nil { try? await Task.sleep(for: .milliseconds(10)) }
      let offer = try #require(m.ruleOffer)
      #expect(m.catchUp?.ids == ["s1", offer.id])
      await m.answer(offer, isYes: true)
      #expect(m.catchUp?.outcomes[offer.id] == .answered)
      #expect(fake.calls.contains { $0.hasPrefix("rules ") && $0.contains("accept") })
    }
  }
}
