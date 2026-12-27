import Foundation
import Testing

@testable import BossCore

// The web's account rows (services/web/src/features/accounts/lib/accountList.test.ts,
// syncedRows.test.ts and accountRows.test.ts): how accounts fold into rows, what each row says,
// and the one status word it ends on.
@Suite struct AccountRowsTests {
  var calendar: Calendar {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = TimeZone(identifier: "Asia/Tokyo")!
    c.locale = Locale(identifier: "en_US")
    return c
  }
  var now: Date { calendar.date(from: DateComponents(year: 2026, month: 11, day: 19, hour: 14))! }
  let minute: TimeInterval = 60

  let machines = [
    Machine(id: "d1", hostname: "delta", isOnline: true), Machine(id: "d2", hostname: "cloud", isOnline: false),
  ]

  func row(_ id: String, _ machine: String, _ change: (inout AgentAccountInfo) -> Void = { _ in }) -> AccountRow {
    var a = AgentAccountInfo(id: id, provider: "claude", label: "\(id)@example.com")
    change(&a)
    return AccountRow(account: a, machineID: machine, machineName: machine == "d1" ? "delta" : "cloud")
  }

  func local(_ change: (inout AgentAccountInfo) -> Void = { _ in }) -> AccountDisplayRow {
    AccountDisplayRow.merge([row("solo", "d1", change)], registry: nil)[0]
  }

  func synced(_ scope: String, quarantined: Bool = false) -> AccountDisplayRow {
    let registry = SyncedAccounts(accounts: [
      SyncedAgentAccount(
        id: "shared", provider: "claude", label: "team@example.com", priority: 2, syncScope: scope, isQuarantined: quarantined,
        members: [.init(machineID: "d1", localAccountID: "a"), .init(machineID: "d2", localAccountID: "b")])
    ])
    return AccountDisplayRow.merge([row("a", "d1"), row("b", "d2")], registry: registry)[0]
  }

  // MARK: Rows

  @Test func syncedAndLocalAccountsGoToTheirOwnGroups() {
    let groups = AccountGroups(AccountDisplayRow.merge([row("solo", "d1")], registry: nil) + [synced(SyncedAgentAccount.allDaemons)])
    #expect(groups.synced.map(\.id) == ["synced:shared"])
    #expect(groups.local.map(\.id) == ["d1:solo"])
  }

  @Test func theTitleNamesThePlanOrElseTheProvider() {
    #expect(local { $0.tier = "Claude Max" }.title == "solo@example.com · Claude Max")
    #expect(local { $0.provider = "codex" }.title == "solo@example.com · Codex")
  }

  @Test func theDescriptionSaysWhereItAppliesAndItsPriority() {
    #expect(local { $0.priority = 3 }.description(machines, inUse: 0, status: .active) == "Only on delta · priority 3")
    #expect(synced(SyncedAgentAccount.allDaemons).description(machines, inUse: 0, status: .active) == "All your computers · priority 2")
    #expect(synced(SyncedAgentAccount.selectedDaemons).description(machines, inUse: 0, status: .active) == "delta, cloud (offline) · priority 2")
  }

  @Test func inUseCountsEveryMembersLiveSessions() {
    let s = synced(SyncedAgentAccount.allDaemons)
    let count = s.inUse(["a": 1, "b": 1])
    #expect(count == 2)
    #expect(s.description(machines, inUse: count, status: .active) == "All your computers · priority 2 · in use by 2 sessions")
    #expect(local().description(machines, inUse: 1, status: .active).hasSuffix("in use by 1 session"))
  }

  @Test func liveBoundSessionsCountTowardTheirAccount() {
    var bound = Session(id: "s1", title: "")
    bound.accountID = "a"
    var archived = bound
    archived.archivedAt = now
    #expect([bound, bound, archived, Session(id: "s2", title: "")].accountUseCounts == ["a": 2])
  }

  // MARK: Synced rows

  let first = AccountRow(
    account: AgentAccountInfo(id: "local-a", provider: "claude", label: "Work", usage: AccountUsage(util5h: 0.2, fetchedAt: Date(timeIntervalSince1970: 10))),
    machineID: "a", machineName: "Alpha")
  let second = AccountRow(
    account: AgentAccountInfo(
      id: "local-b", provider: "claude", label: "", health: "failed", usage: AccountUsage(util5h: 0.8, fetchedAt: Date(timeIntervalSince1970: 20))),
    machineID: "b", machineName: "Alpha")
  let registry = SyncedAccounts(accounts: [
    SyncedAgentAccount(
      id: "sync", provider: "claude", label: "Work",
      members: [.init(machineID: "a", localAccountID: "local-a"), .init(machineID: "b", localAccountID: "local-b")])
  ])

  @Test func membersFoldIntoOneRowAndUnregisteredOnesStay() {
    let other = AccountRow(account: AgentAccountInfo(id: "other", provider: "claude", label: ""), machineID: "a", machineName: "Alpha")
    let rows = AccountDisplayRow.merge([first, second, other], registry: registry)
    #expect(rows.map(\.id) == ["synced:sync", "a:other"])
    #expect(rows[0].members == [first, second])
    #expect(!rows[1].isSynced)
  }

  @Test func aSyncedRowShowsTheFreshestUsageAndWorstInScopeHealth() {
    let row = AccountDisplayRow.merge([first, second], registry: registry)[0]
    #expect(row.row.account.usage?.util5h == 0.8)
    #expect(registry.accounts[0].health([first, second]).text == "failed")
    var selected = registry.accounts[0]
    selected.syncScope = SyncedAgentAccount.selectedDaemons
    selected.members[1].isSelected = false
    #expect(!selected.isInScope(selected.members[1]))
    #expect(selected.health([first, second]).text == "unchecked")
  }

  @Test func aRegistryAccountNoMachineReportedStaysWithoutUsageOrHealth() {
    let row = AccountDisplayRow.merge([], registry: registry)[0]
    #expect(row.isSynced && row.members.isEmpty && row.row.account.label == "Work")
    #expect(row.row.account.usage == nil)
    #expect(registry.accounts[0].health([]).text == "unavailable")
  }

  @Test func removedMembersHideWhileTheRegistryStillListsThem() {
    let rows = AccountDisplayRow.merge([second], registry: registry, removed: ["a:local-a"])
    #expect(rows.count == 1)
    #expect(rows[0].members == [second])
    #expect(rows[0].synced?.members.map(\.machineID) == ["b"])
    #expect(AccountDisplayRow.merge([first, second], registry: registry, removed: ["a:local-a", "b:local-b"]).isEmpty)
  }

  @Test func quarantineOutranksEveryMembersHealth() {
    var q = registry.accounts[0]
    q.isQuarantined = true
    #expect(q.health([first]) == AccountStatus("quarantined", .danger))
  }

  // MARK: Health

  func checked(_ outcome: String, _ failureClass: String = "", health: String = "ok") -> AgentAccountInfo {
    AgentAccountInfo(id: "a", provider: "claude", label: "", health: health, checkOutcome: outcome, checkFailureClass: failureClass)
  }

  @Test func checkSeverityTellsNeverCheckedFromCleanAndNeverAccusesTheUnknown() {
    #expect(checked("").checkSeverity == .none)
    #expect(checked("healthy").checkSeverity == .ok)
    #expect(checked("auth_invalid").checkSeverity == .invalid)
    #expect(checked("transient").checkSeverity == .undetermined)
    #expect(checked("unavailable").checkSeverity == .undetermined)
    #expect(checked("refresh_chain_unproven").checkSeverity == .undetermined)
    #expect(checked("some_future_outcome").checkSeverity == .undetermined)
  }

  @Test func healthFoldsTheCheckIntoOneWordPerState() {
    #expect(checked("auth_invalid").healthStatus == AccountStatus("failed", .danger))
    #expect(checked("unavailable").healthStatus == AccountStatus("unverified", .warning))
    #expect(checked("").healthStatus == AccountStatus("unchecked", .success))
    #expect(checked("healthy", "credential_superseded").healthStatus == AccountStatus("reauth needed", .warning))
    #expect(checked("healthy", "some_future_class").healthStatus == AccountStatus("OK", .success))
    #expect(checked("", health: "failed").healthStatus.intent == .danger)
    let words = ["", "healthy", "unavailable", "auth_invalid"].map { checked($0).healthStatus.text }
      + [checked("healthy", "credential_superseded").healthStatus.text]
    #expect(Set(words).count == words.count)
  }

  // MARK: Status

  var spent: AccountUsage {
    AccountUsage(util5h: 1, util7d: 0.4, reset5h: now + 20 * minute, reset7d: now + 3 * 1440 * minute, fetchedAt: now)
  }

  @Test func aUsableAccountIsActiveWhetherOrNotItWasChecked() {
    #expect(local().status(now: now, calendar: calendar) == AccountStatus("Active", .success))
    #expect(local { $0.checkOutcome = "healthy" }.status(now: now, calendar: calendar) == AccountStatus("Active", .success))
  }

  @Test func aSpentWindowIsRateLimitedUntilItResets() {
    let s = spent
    #expect(local { $0.usage = s }.status(now: now, calendar: calendar) == AccountStatus("Rate limited until 14:20", .warning))
  }

  @Test func theDaemonsCooldownWinsAndALapsedOneIsIgnored() {
    let at = now + 45 * minute
    #expect(local { $0.cooldownUntil = at }.status(now: now, calendar: calendar).text == "Rate limited until 14:45")
    let lapsed = now - minute
    #expect(local { $0.cooldownUntil = lapsed }.status(now: now, calendar: calendar).text == "Active")
  }

  @Test func disabledOutranksAFailedCredentialWhichOutranksALimitWhichOutranksUnverified() {
    let s = spent
    let failed: (inout AgentAccountInfo) -> Void = {
      $0.health = "failed"
      $0.usage = s
    }
    #expect(local { failed(&$0); $0.status = "disabled" }.status(now: now, calendar: calendar) == AccountStatus("Disabled", .muted))
    #expect(local(failed).status(now: now, calendar: calendar) == AccountStatus("Failed", .danger))
    #expect(local { $0.checkOutcome = "transient"; $0.usage = s }.status(now: now, calendar: calendar).intent == .warning)
    #expect(local { $0.checkOutcome = "transient" }.status(now: now, calendar: calendar) == AccountStatus("Unverified", .warning))
  }

  @Test func aQuarantinedSyncedAccountIsACredentialProblem() {
    #expect(synced(SyncedAgentAccount.allDaemons, quarantined: true).status(now: now, calendar: calendar) == AccountStatus("Quarantined", .danger))
  }

  func described(_ d: AccountDisplayRow, inUse: Int = 0) -> String {
    d.description(machines, inUse: inUse, status: d.status(now: now, calendar: calendar))
  }

  @Test func aRowThatIsNotActiveLeadsWithItsStatusAndDropsThePriority() {
    let at = now + 45 * minute
    #expect(described(local { $0.cooldownUntil = at }, inUse: 1) == "Rate limited until 14:45 · Only on delta · in use by 1 session")
    #expect(described(local { $0.status = "disabled" }) == "Disabled · Only on delta")
  }

  @Test func aRowThatIsNotActiveNamesMachinesOnlyWhenItIsNotOnAllOfThem() {
    #expect(described(synced(SyncedAgentAccount.allDaemons, quarantined: true)) == "Quarantined")
    #expect(described(synced(SyncedAgentAccount.selectedDaemons, quarantined: true)) == "Quarantined · delta, cloud (offline)")
  }

  @Test func aLimitLiftingOnALaterDayNamesTheDay() {
    #expect(AccountDisplayRow.resetClock(now + 20 * minute, now: now, calendar: calendar) == "14:20")
    #expect(AccountDisplayRow.resetClock(now + 1440 * minute, now: now, calendar: calendar) == "Fri 14:00")
  }

  // MARK: The Synced group's note

  @Test func theSyncedNoteSaysWhatTheListKnows() {
    #expect(AccountGroups.note(isLoaded: false, total: 0, synced: 0, readFailed: false, onlineDaemons: 1) == "Loading accounts")
    #expect(AccountGroups.note(isLoaded: true, total: 3, synced: 1, readFailed: false, onlineDaemons: 1) == "")
    #expect(AccountGroups.note(isLoaded: true, total: 3, synced: 0, readFailed: false, onlineDaemons: 1) == "No synced accounts")
    #expect(AccountGroups.note(isLoaded: true, total: 0, synced: 0, readFailed: true, onlineDaemons: 1) == "")
    #expect(AccountGroups.note(isLoaded: true, total: 0, synced: 0, readFailed: false, onlineDaemons: 1) == "No accounts are registered")
    #expect(
      AccountGroups.note(isLoaded: true, total: 0, synced: 0, readFailed: false, onlineDaemons: 0)
        == "No accounts are registered. Open Bossanova on a computer to add one.")
  }
}
