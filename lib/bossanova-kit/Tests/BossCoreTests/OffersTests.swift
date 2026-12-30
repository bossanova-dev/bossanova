import Foundation
import Testing

@testable import BossCore

/// The words and choices of the offers: pull requests opened elsewhere, what is left of a weekly
/// limit, and merge rules.
@Suite struct OffersTests {
  let now = Date(timeIntervalSince1970: 1_785_000_000)
  let machines = ["a", "b"].map { Machine(id: $0, hostname: $0, isOnline: true) }

  func repository(_ lookAfter: [String: LookAfter]) -> Repository {
    var r = Repository(id: "github.com/acme/web", displayName: "web", originURL: "", machineRepoIDs: ["a": "r1", "b": "r2", "other": "r3"])
    r.lookAfter = lookAfter
    return r
  }

  @Test("One pull request offer stands for all computers @sessions.AC563801") func onePullRequestOfferStandsForAllComputers() throws {
    let offer = try #require(
      LookAfterOffer.all([repository(["a": LookAfter(waitingCount: 1), "b": LookAfter(waitingCount: 3), "other": LookAfter(waitingCount: 9)])], on: machines)
        .first)
    #expect(offer.title == "You have 3 open pull requests in web")
    #expect(offer.answering(.all) == ["b", "a"] && offer.answering(.chosen) == ["b"])
    #expect(LookAfterOffer.all([repository(["a": LookAfter(choice: .none), "b": LookAfter(waitingCount: 3)])], on: machines).isEmpty)
  }

  func account(_ tickets: [PlanLeft.Ticket], resetsIn hours: Double = 8) -> AgentAccountInfo {
    var a = AgentAccountInfo(id: "1", provider: "claude", label: "Claude Max")
    a.syncedID = "shared"
    a.planLeft = PlanLeft(resetsAt: now.addingTimeInterval(hours * 3600), usedShare: 0.59, keptShare: 0.15, tickets: tickets)
    return a
  }

  @Test func theComputerWithMostTicketsMakesAnAccountsOffer() throws {
    let ticket = PlanLeft.Ticket(ticketID: "ACM-1", repoID: "r", title: "Sort", share: 0.1)
    var big = ticket
    (big.ticketID, big.state) = ("ACM-2", .tooBig)
    let offers = PlanLeftOffer.all(
      [.init(machineID: "a", account: account([big])), .init(machineID: "b", account: account([ticket, big])), .init(machineID: "c", account: account([ticket], resetsIn: -1))],
      now: now)
    let offer = try #require(offers.first)
    #expect(offers.count == 1 && offer.source.machineID == "b" && offer.others.map(\.machineID) == ["a"])
    #expect(offer.title(now: now).hasPrefix("41% of Claude Max expires "))
    #expect(offer.words(now: now) == "1 planned ticket should fit, and still leave 15% for you." && offer.buildWords == "Build 1 ticket")
  }

  @Test func aRuleSaysWhatItMergesAndWhyItStopped() {
    var rule = MergeRules.Rule(id: "1", level: "high", paths: ["docs/**"], sinceDate: "2026-06-02", mergedCount: 14)
    #expect(rule.title == "Changes in docs/, high confidence")
    #expect(rule.history(now: now) == "14 merged since Jun 2. None reverted.")
    (rule.pausedAt, rule.revertedPR) = (now, 652)
    #expect(rule.history(now: now).hasSuffix("after #652 was reverted."))
    #expect(MergeRules.paths(in: "billing/\n\n go.mod ") == ["billing/**", "go.mod"])
  }

  @Test func aSuggestedRuleIsTheLastCardOfAPass() {
    var pass = CatchUp(ids: ["s1"])
    pass.append("rule:r1")
    #expect(pass.ids == ["s1", "rule:r1"])
    pass.finish("s1", .answered)
    #expect(CatchUp.isRule(pass.currentID ?? ""))
    pass.finish("rule:r1", .answered)
    pass.append("rule:r2")
    #expect(pass.isDone)
  }
}
