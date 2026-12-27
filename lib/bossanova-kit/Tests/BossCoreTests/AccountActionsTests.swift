import Foundation
import Testing

@testable import BossCore

// The web's account actions: which link suggestions show and what Link keeps
// (components/AccountSuggestions.tsx), what Remove and Test say (lib/useAccountMutations.ts and
// AccountsSettings.tsx), and what the edit form sends (lib/accountEditRequest.ts).
@Suite struct AccountActionsTests {
  let machines = [Machine(id: "d1", hostname: "delta", isOnline: true), Machine(id: "d2", hostname: "cloud", isOnline: false)]

  func account(_ id: String, label: String, status: String = "active", priority: Int = 0, members: [String] = ["d1"]) -> SyncedAgentAccount {
    SyncedAgentAccount(
      id: id, provider: "claude", label: label, desiredStatus: status, priority: priority,
      members: members.map { .init(machineID: $0, localAccountID: "\(id)-\($0)") })
  }

  // MARK: Suggestions

  @Test func onlySuggestionsWhoseAccountsBothStillExistShow() {
    let registry = SyncedAccounts(
      accounts: [account("a", label: "First"), account("b", label: "Second")],
      suggestions: [.init(firstID: "a", secondID: "b"), .init(firstID: "a", secondID: "gone")])
    #expect(registry.shownSuggestions.map(\.id) == ["a:b"])
  }

  @Test func linkKeepsTheAccountOnMoreDaemonsElseTheLowerID() {
    let wide = account("z", label: "Wide", members: ["d1", "d2"])
    #expect(AccountSuggestion(first: account("a", label: "A"), second: wide).preferred.id == "z")
    #expect(AccountSuggestion(first: account("b", label: "B"), second: account("a", label: "A")).preferred.id == "a")
  }

  @Test func linkAsksWhichSettingsToKeepOnlyWhenTheyDiffer() {
    #expect(!AccountSuggestion(first: account("a", label: "A"), second: account("b", label: "B")).settingsDiffer)
    #expect(AccountSuggestion(first: account("a", label: "A"), second: account("b", label: "B", status: "disabled")).settingsDiffer)
    #expect(AccountSuggestion(first: account("a", label: "A"), second: account("b", label: "B", priority: 9)).settingsDiffer)
  }

  @Test func eachAccountIsNamedWithItsDaemonsAndSettings() {
    let a = account("a", label: "Second", status: "disabled", members: ["d1", "d9"])
    #expect(AccountSuggestion.name(a, machines) == "Second on delta, d9")
    #expect(AccountSuggestion.settings(a) == "Status: disabled · Priority: 0 · Sync scope: All computers")
  }

  // MARK: Remove and Test

  func syncedRow(online: [String]) -> AccountDisplayRow {
    let registry = SyncedAccounts(accounts: [account("s", label: "team", members: ["d1", "d2"])])
    let rows = online.map { AccountRow(account: AgentAccountInfo(id: "s-\($0)", provider: "claude", label: "team"), machineID: $0, machineName: $0 == "d1" ? "delta" : "cloud") }
    return AccountDisplayRow.merge(rows, registry: registry)[0]
  }

  @Test func removeNamesEveryDaemonItDeletesFromAndWhoKeepsACopy() {
    #expect(
      syncedRow(online: ["d1"]).removeMessage(machines)
        == "Remove team (claude) from delta? The credential is deleted from the computer keyring. cloud is offline and keeps its copy.")
    #expect(
      syncedRow(online: ["d1", "d2"]).removeMessage(machines)
        == "Remove team (claude) from delta and cloud? The credential is deleted from each computer’s keyring.")
    #expect(AccountDisplayRow.joinNames(["a", "b", "c"]) == "a, b and c")
  }

  @Test func aSyncedTestOffersEachMemberAndAnOfflineOneCannotBeChosen() {
    let choices = syncedRow(online: ["d1"]).testChoices(machines)
    #expect(choices.map(\.label) == ["Test on delta", "Test on cloud (offline)"])
    #expect(choices.map { $0.row != nil } == [true, false])
  }

  @Test func aSyncedAccountIsEditedThroughAMemberInItsScope() {
    var registry = SyncedAccounts(accounts: [account("s", label: "team", members: ["d1", "d2"])])
    registry.accounts[0].syncScope = SyncedAgentAccount.selectedDaemons
    registry.accounts[0].members[0].isSelected = false
    let rows = ["d1", "d2"].map { AccountRow(account: AgentAccountInfo(id: "s-\($0)", provider: "claude", label: "team"), machineID: $0, machineName: $0) }
    #expect(AccountDisplayRow.merge(rows, registry: registry)[0].editable?.machineID == "d2")
  }

  func result(liveSmokeRan: Bool = true, detail: String, outcome: String = "", error: String = "") -> AccountTestResult {
    AccountTestResult(
      account: AgentAccountInfo(id: "a", provider: "claude", label: "", lastTestError: error, checkOutcome: outcome),
      liveSmokeRan: liveSmokeRan, detail: detail)
  }

  @Test func aTestThatReachedNoVerdictWarnsRatherThanPassingOrFailing() {
    #expect(result(detail: "Account tested").notice == AccountNotice("Account tested", .success))
    #expect(result(detail: "provider rejected", error: "401").notice == AccountNotice("provider rejected", .danger))
    #expect(
      result(liveSmokeRan: false, detail: "provider verification unavailable", error: "x").notice
        == AccountNotice("Not verified: provider verification unavailable", .warning))
    #expect(result(detail: "provider returned 503", outcome: "transient", error: "503").notice.intent == .warning)
    #expect(result(detail: "").notice == AccountNotice("Account tested", .success))
  }

  // MARK: Edits

  let stored = AgentAccountInfo(id: "a", provider: "claude", label: "work", status: "active", priority: 1, allowedModels: ["opus"])

  @Test func aLocalEditSendsOnlyWhatChanged() {
    #expect(AgentAccountEdit.local(stored, isSynced: false, label: " work ", priority: "1", status: "active", allowedModels: "").isEmpty)
    let edit = AgentAccountEdit.local(stored, isSynced: false, label: "home", priority: "3", status: "disabled", allowedModels: "opus, sonnet")
    #expect(edit == AgentAccountEdit(label: "home", priority: 3, status: "disabled", allowedModels: ["opus", "sonnet"]))
  }

  @Test func aSyncedAccountsPriorityAndStatusStayOutOfTheLocalEdit() {
    let edit = AgentAccountEdit.local(stored, isSynced: true, label: "work", priority: "7", status: "disabled", allowedModels: "opus")
    #expect(edit.isEmpty)
  }

  @Test func aBlankOrUnreadablePriorityIsZero() {
    #expect(AgentAccountEdit.parsePriority("") == 0)
    #expect(AgentAccountEdit.parsePriority("abc") == 0)
    #expect(AgentAccountEdit.parsePriority("12") == 12)
    #expect(AgentAccountEdit.parsePriority("-2") == -2)
  }

  @Test func aSyncedEditChangesOnlyWhenASharedSettingDoes() {
    let a = account("s", label: "team", priority: 2, members: ["d1", "d2"])
    #expect(!SyncedAccountEdit(status: "active", priority: 2, scope: SyncedAgentAccount.allDaemons, selected: ["d1", "d2"]).changes(a))
    #expect(SyncedAccountEdit(status: "active", priority: 3, scope: SyncedAgentAccount.allDaemons, selected: ["d1", "d2"]).changes(a))
    #expect(SyncedAccountEdit(status: "active", priority: 2, scope: SyncedAgentAccount.selectedDaemons, selected: ["d1"]).changes(a))
  }
}
