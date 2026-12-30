import Foundation
import Testing

@testable import BossCore

// The web's usage meters (services/web/src/features/accounts/accountUsage.test.ts).
@Suite struct AccountUsageBarsTests {
  let now = Date(timeIntervalSince1970: 1_767_268_800)
  let hour: TimeInterval = 3600

  func account(_ usage: AccountUsage?) -> AgentAccountInfo { AgentAccountInfo(id: "acc", provider: "claude", label: "", usage: usage) }

  func usage(
    _ util5h: Double = 0, _ util7d: Double = 0, reset5h: TimeInterval? = nil, reset7d: TimeInterval? = nil,
    status: String = "RATE_LIMIT_PLAN_STATUS_ACTIVE", probed: Bool = true
  ) -> AccountUsage {
    AccountUsage(
      util5h: util5h, util7d: util7d, reset5h: reset5h.map { now + $0 }, reset7d: reset7d.map { now + $0 }, status: status,
      fetchedAt: probed ? now - 240 : nil)
  }

  @Test func percentagesRoundHalvesToEvenAsGoDoes() {
    #expect(AgentAccountInfo.pct(0) == "0%")
    #expect(AgentAccountInfo.pct(0.04) == "4%")
    #expect(AgentAccountInfo.pct(1) == "100%")
    #expect(AgentAccountInfo.pct(0.125) == "12%")
    #expect(AgentAccountInfo.pct(0.885) == "88%")
    #expect(AgentAccountInfo.pct(0.135) == "14%")
    #expect(AgentAccountInfo.pct(0.115) == "12%")
    #expect(AgentAccountInfo.pct(0.145) == "14%")
  }

  @Test func bothWindowsCarryTheirCountdownsAndSeverity() throws {
    let bars = try #require(account(usage(0.125, 0.9, reset5h: 4.5 * hour)).usageBars(now: now))
    #expect(bars.map(\.id) == ["5h", "7d"])
    #expect(bars.map(\.longLabel) == ["5-hour window", "7-day window"])
    #expect(bars.map(\.percent) == ["12%", "90%"])
    #expect(bars.map(\.severity) == [.ok, .critical])
    #expect(bars.map(\.resetsIn) == ["4h", ""])
    #expect(bars.map(\.resetsAt) == [now + 4.5 * hour, nil])
  }

  @Test(arguments: [(0.699, UsageBar.Severity.ok), (0.7, .warn), (0.899, .warn), (0.9, .critical)])
  func severityBands(_ fraction: Double, _ severity: UsageBar.Severity) {
    #expect(account(usage(fraction)).usageBars(now: now)?.first?.severity == severity)
  }

  @Test func fractionsClampAndPastResetsDrop() throws {
    let bars = try #require(account(usage(-0.1, 1.2, reset5h: -hour)).usageBars(now: now))
    #expect(bars.map(\.fraction) == [0, 1])
    #expect(bars.map(\.percent) == ["0%", "100%"])
    #expect(bars.map(\.resetsIn) == ["", ""])
  }

  @Test func aWindowNobodyHasUsedCountsDown() {
    let bars = account(usage(0, 0.004, reset5h: 4.5 * hour, reset7d: 84 * hour)).usageBars(now: now)
    #expect(bars?.map(\.resetsIn) == ["4h", "3d"])
  }

  @Test func onlyModelWindowsWithUseShowInNameOrder() throws {
    var u = usage()
    u.modelWindows = [
      .init(name: "Opus", util: 0), .init(name: "Sonnet", util: 0.4), .init(name: "Fable", util: 0.92, resetsAt: now + hour),
    ]
    let a = account(u)
    let bars = try #require(a.usageBars(now: now))
    #expect(a.accountWindows(now: now)?.map(\.id) == ["5h", "7d"])
    #expect(bars.dropFirst(2).map(\.label) == ["Fable", "Sonnet"])
    #expect(bars.dropFirst(2).map(\.severity) == [.critical, .ok])
    #expect(a.usageTitle(now: now).contains("Fable weekly window 92% used, resets in 1h"))
    #expect(!a.usageTitle(now: now).contains("Opus"))
  }

  @Test func theTitleSpellsOutEveryWindow() {
    #expect(
      account(usage(0.04, 0.88, reset5h: 4.5 * hour, reset7d: 84 * hour)).usageTitle(now: now)
        == "5-hour window 4% used, resets in 4h; 7-day window 88% used, resets in 3d")
    #expect(account(usage(0.04, 0.88, reset7d: -hour)).usageTitle(now: now) == "5-hour window 4% used; 7-day window 88% used")
    #expect(account(nil).usageTitle(now: now) == "Usage unavailable")
  }

  @Test(arguments: [
    "RATE_LIMIT_PLAN_STATUS_UNSUPPORTED", "RATE_LIMIT_PLAN_STATUS_UNSPECIFIED", "unsupported", " Unspecified ",
  ])
  func aPlanTheProbeCannotReadShowsNoMeters(_ status: String) {
    let a = account(usage(0.04, reset5h: 4.5 * hour, status: status))
    #expect(a.usageBars(now: now) == nil)
    #expect(a.usageTitle(now: now) == "Usage unavailable")
  }

  @Test func aSnapshotNeverProbedShowsNoMetersButAnEmptyStatusDoes() {
    #expect(account(usage(0.04, 0.88, probed: false)).usageBars(now: now) == nil)
    #expect(account(usage(0.04, 0.88, status: "")).usageBars(now: now)?.map(\.percent) == ["4%", "88%"])
  }
}
