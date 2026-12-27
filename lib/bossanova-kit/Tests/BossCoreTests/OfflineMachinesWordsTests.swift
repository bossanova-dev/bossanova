import Foundation
import Testing

@testable import BossCore

private let now = Date(timeIntervalSince1970: 1_800_000_000)

private func machine(_ hostname: String, _ ago: TimeInterval?) -> Machine {
  Machine(
    id: "id-\(hostname)", hostname: hostname, isOnline: false,
    lastConnectedAt: ago.map { now.addingTimeInterval(-$0) })
}

private func offline(_ machines: Machine...) -> OfflineMachines {
  OfflineMachines(facts: .known, machines: machines)
}

@Suite struct OfflineMachinesWordsTests {
  @Test("One offline machine is named, with when it last connected @sessions.AC306205")
  func oneMachine() {
    let told = offline(machine("MacBook-Pro", 240))
    #expect(told.title == "MacBook-Pro is offline")
    #expect(told.detail(isFiltered: false, now: now) == "Last connected 4m ago. Its sessions appear here when it reconnects.")
  }

  @Test("Several offline machines are each named, most recently connected first @sessions.AC306205")
  func severalMachines() {
    let told = offline(machine("studio", 172_800), machine("old-mini", nil), machine("MacBook-Pro", 240))
    #expect(told.title == "3 computers are offline")
    #expect(
      told.detail(isFiltered: false, now: now)
        == "MacBook-Pro, last connected 4m ago. studio, last connected 2d ago. old-mini, no connection recorded. "
        + "Their sessions appear here when they reconnect.")
  }

  @Test("A filtered list is promised no sessions @sessions.AC306206")
  func aFilterDropsThePromise() {
    let told = offline(machine("MacBook-Pro", 240))
    #expect(told.detail(isFiltered: true, now: now) == "Last connected 4m ago.")
    #expect(told.line(isFiltered: true, isNoticeShown: false, now: now) == "MacBook-Pro is offline. Last connected 4m ago.")
  }

  @Test("The line beside listed sessions is about the past day only @sessions.AC306206")
  func theLineIsRecent() {
    let told = offline(machine("MacBook-Pro", 240), machine("studio", 90_000), machine("old-mini", nil))
    #expect(
      told.line(isFiltered: false, isNoticeShown: false, now: now)
        == "MacBook-Pro is offline. Last connected 4m ago. Its sessions appear here when it reconnects.")
    #expect(offline(machine("studio", 86_400), machine("old-mini", nil)).line(isFiltered: false, isNoticeShown: false, now: now) == nil)
  }

  @Test("The reconnect notice wins over the line @sessions.AC306206")
  func theNoticeWins() {
    let told = offline(machine("MacBook-Pro", 240))
    #expect(told.line(isFiltered: false, isNoticeShown: true, now: now) == nil)
  }

  @Test("First run waits for the reads to answer @sessions.AC306207")
  func unansweredReadsAreLoading() {
    #expect(OfflineMachines().empty == .loading)
  }

  @Test("A machine whose sessions are on screen is not offline @sessions.AC306207")
  func aListedSessionsMachineIsNotOffline() {
    let told = offline(machine("MacBook-Pro", 240))
    let session = Session(id: "s", title: "Nightly report", daemonID: "id-MacBook-Pro")
    #expect(told.beside([session]).machines.isEmpty)
    #expect(told.beside([]).machines.count == 1)
  }
}
