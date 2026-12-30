import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The agent accounts the caller's daemons rotate through, as the web's Agent accounts page
/// (services/web/src/features/accounts/pages/AccountsSettings.tsx): the registry's link
/// suggestions, then a Synced card and a Local to one daemon card, one row per account: a status
/// dot, `name · plan` over where it applies and its priority or what is wrong with it, and its
/// 5-hour and weekly usage in columns. Each row's menu edits, tests and removes it; Add account
/// and the edit form open as sheets with the web's fields.
/// Signed out, bossd keeps no registry, so every account is this Mac's own.
struct AgentAccountsPage: View {
  let model: AppModel

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      AgentAccountsContentPage(model: model)
    } else {
      DeviceNotVerifiedNotice(model: model, webPath: "settings/accounts")
        .navigationTitle("Agent accounts")
    }
  }
}

private struct AgentAccountsContentPage: View {
  let model: AppModel
  @SharedReader(.machines) var machines
  @SharedReader(.sessions) var sessions
  @State var rows: [AccountRow] = []
  @State var registry: SyncedAccounts?
  @State var registryRead = RegistryRead.unread
  @State var readErrors: [String] = []
  @State var isLoaded = false
  /// The `machine:account` keys removed here, which the registry lists until the daemon reports.
  @State var removed: Set<String> = []
  @State var isRefreshing = false
  @State var isBusy = false
  @State var sheet: Sheet?
  @Dependency(\.date.now) var now

  /// What the registry read said: nothing yet, an answer, a backend with none, or a failure.
  enum RegistryRead { case unread, read, unsupported, failed }

  enum Sheet: Identifiable {
    case add
    case edit(AccountRow, SyncedAgentAccount?)
    case signIn(AccountRow)
    case remove(AccountDisplayRow)
    case test(AccountDisplayRow)
    case link(AccountSuggestion)

    var id: String {
      switch self {
      case .add: "add"
      case .edit(let r, _): "edit:\(r.id)"
      case .signIn(let r): "signIn:\(r.id)"
      case .remove(let d): "remove:\(d.id)"
      case .test(let d): "test:\(d.id)"
      case .link(let s): "link:\(s.id)"
      }
    }
  }

  /// How often the page re-reads, as the web's poll.
  static let pollInterval: Duration = .seconds(30)

  var online: [Machine] { machines.filter(\.isOnline) }
  var display: [AccountDisplayRow] { AccountDisplayRow.merge(rows, registry: registry, removed: removed) }
  var useCounts: [String: Int] { sessions.sessions.accountUseCounts }

  var body: some View {
    let groups = AccountGroups(display)
    SettingsPage("Agent accounts", lede: lede) {
      ForEach(PlanLeftOffer.all(rows.map { .init(machineID: $0.machineID, account: $0.account) }, now: now)) { offer in
        PlanLeftCard(offer: offer, model: model, now: now) { Task { await load(refresh: false) } }
      }
      AccountSuggestionsSection(suggestions: registry?.shownSuggestions ?? [], machines: machines, isBusy: isBusy) { s, link in
        if link && s.settingsDiffer { sheet = .link(s) } else { suggest(s, keep: link ? s.preferred : nil) }
      }
      SettingsSection("Synced", actions: { if !groups.synced.isEmpty { AccountUsageHeads() } }) {
        ForEach(groups.synced) { row($0) }
        SettingsEmptyRow(note: syncedNote(groups)) {
          Button { refreshUsage() } label: { ButtonLabel(title: "Refresh usage", icon: .history) }
            .ghostButton()
            .accessibilityLabel("Refresh account usage")
          Button { sheet = .add } label: { ButtonLabel(title: "Add account", icon: .plus) }
            .ghostButton()
            .disabled(online.isEmpty)
            .help(online.isEmpty ? "Connect a computer to add an account" : "")
        }
      }
      if !groups.local.isEmpty {
        SettingsSection("Local to one computer", actions: { AccountUsageHeads() }) { ForEach(groups.local) { row($0) } }
      }
    }
    .task(id: online.map(\.id)) {
      while !Task.isCancelled {
        await load(refresh: false)
        try? await Task.sleep(for: Self.pollInterval)
      }
    }
    .tokenSheet(item: $sheet) { sheet in content(sheet) }
  }

  /// What could not be read: a daemon's accounts, or the registry.
  var lede: String? {
    let lines = readErrors + (registryRead == .failed ? ["Sync status unavailable"] : [])
    return lines.isEmpty ? nil : lines.joined(separator: "\n")
  }

  func syncedNote(_ groups: AccountGroups) -> String {
    // bossd alone keeps no registry: accounts sync only through Bossanova Cloud.
    if isLoaded, registryRead == .unsupported, groups.synced.isEmpty, !display.isEmpty {
      return "Sign in to Bossanova Cloud to sync accounts across your computers"
    }
    return AccountGroups.note(
      isLoaded: isLoaded, total: display.count, synced: groups.synced.count, readFailed: !readErrors.isEmpty,
      onlineDaemons: online.count)
  }

  func row(_ d: AccountDisplayRow) -> some View {
    let status = d.status(now: now)
    return HStack(spacing: Scale.sp12) {
      StatusMark(intent: status.intent, label: status.isActive ? status.text : nil)
      SettingsRow(d.title, description: d.description(machines, inUse: d.inUse(useCounts), status: status)) {
        HStack(spacing: Scale.sp12) {
          AccountUsageColumns(account: d.row.account, now: now)
          RowMenuButton(label: "Actions for \(d.name)") {
            if let editable = d.editable {
              Button("Edit") { sheet = .edit(editable, d.synced) }
              Button("Sign in again") { sheet = .signIn(editable) }
            }
            Button("Test") { if d.isSynced { sheet = .test(d) } else { test(d.row) } }
            MenuSeparator()
            Button("Remove…", role: .destructive) { sheet = .remove(d) }
          }
          .disabled(isBusy || (d.isSynced && d.members.isEmpty))
        }
      }
    }
  }

  @ViewBuilder func content(_ sheet: Sheet) -> some View {
    switch sheet {
    case .add:
      AddAgentAccountView(model: model, machines: online) { done("Account added") }
    case .edit(let r, let synced):
      EditAgentAccountView(model: model, row: r, synced: synced, machines: machines) { done("Account updated") }
    case .signIn(let r):
      SignInAgainSheet(model: model, row: r) { done("Signed in again") }
    case .remove(let d):
      SettingsConfirmSheet(title: "Remove account", message: d.removeMessage(machines), confirmLabel: "Remove") { await remove(d) }
    case .test(let d):
      TestOnDaemonSheet(choices: d.testChoices(machines), isBusy: isBusy) { test($0) }
    case .link(let s):
      LinkAccountsSheet(suggestion: s, machines: machines) { keep in
        try await model.router.current.linkSyncedAgentAccounts(keepID: keep.id, mergeID: keep.id == s.first.id ? s.second.id : s.first.id)
        await load(refresh: false)
      }
    }
  }

  // MARK: Reading

  func load(refresh: Bool) async {
    let backend = model.router.current
    var read: [AccountRow] = []
    var errors: [String] = []
    for m in online {
      do {
        read += try await backend.agentAccounts(machineID: m.id, refresh: refresh).map {
          AccountRow(account: $0, machineID: m.id, machineName: m.hostname)
        }
      } catch {
        errors.append("\(m.hostname): \(error.localizedDescription)")
      }
    }
    do {
      registry = try await backend.syncedAgentAccounts()
      registryRead = .read
    } catch let e as BackendError where e.kind == .unsupported {
      registry = nil
      registryRead = .unsupported
    } catch {
      registryRead = .failed
    }
    rows = read
    readErrors = errors
    isLoaded = true
  }

  /// Asks every online daemon to probe its accounts' usage; one at a time, as the web's.
  func refreshUsage() {
    guard !isRefreshing else { return }
    isRefreshing = true
    Task {
      await load(refresh: true)
      isRefreshing = false
    }
  }

  // MARK: Actions

  func done(_ message: String) {
    model.banner = .init(text: message, isError: false)
    Task { await load(refresh: false) }
  }

  func test(_ row: AccountRow) {
    guard !isBusy else { return }
    isBusy = true
    Task {
      do {
        let notice = try await model.router.current.testAgentAccount(machineID: row.machineID, id: row.account.id).notice
        model.banner = .init(text: notice.text, isError: notice.intent == .danger)
        await load(refresh: false)
      } catch {
        model.banner = .init(text: error.localizedDescription, isError: true)
      }
      isBusy = false
    }
  }

  /// Removes every member's copy on its own, so one unreachable daemon does not stop the others.
  func remove(_ d: AccountDisplayRow) async {
    isBusy = true
    defer { isBusy = false }
    let targets = d.removeTargets
    var failures: [String] = []
    for t in targets {
      do {
        try await model.router.current.removeAgentAccount(machineID: t.machineID, id: t.account.id)
        removed.insert(t.id)
      } catch {
        failures.append(targets.count > 1 ? "\(t.machineName): \(error.localizedDescription)" : error.localizedDescription)
      }
    }
    model.banner = failures.isEmpty ? .init(text: "Account removed", isError: false) : .init(text: failures.joined(separator: "; "), isError: true)
    if failures.count < targets.count { await load(refresh: false) }
  }

  /// Links the pair keeping `keep`'s settings, or, with none, keeps them separate.
  func suggest(_ s: AccountSuggestion, keep: SyncedAgentAccount?) {
    isBusy = true
    Task {
      do {
        let backend = model.router.current
        if let keep {
          try await backend.linkSyncedAgentAccounts(keepID: keep.id, mergeID: keep.id == s.first.id ? s.second.id : s.first.id)
        } else {
          try await backend.separateSyncedAgentAccounts(firstID: s.first.id, secondID: s.second.id)
        }
        await load(refresh: false)
      } catch {
        model.banner = .init(text: error.localizedDescription, isError: true)
      }
      isBusy = false
    }
  }
}

/// The width of the two usage columns (`.set-acct-cols`), the same in the header band and each row.
private let usageColumnsWidth: CGFloat = 224

/// The usage columns' names, in a card's header band over the rows' meters.
private struct AccountUsageHeads: View {
  var body: some View {
    HStack(spacing: Scale.sp16) {
      Text("5-hour used").frame(maxWidth: .infinity, alignment: .leading)
      Text("Weekly used").frame(maxWidth: .infinity, alignment: .leading)
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.cardSecondary)
    .frame(width: usageColumnsWidth)
    // The band ends 10pt in and a row 16pt in, after its menu and the gap before it.
    .padding(.trailing, Scale.sp16 + Scale.hCtl + Scale.sp12 - Scale.sp10)
  }
}

/// An account's 5-hour and weekly windows, one per column, so the same window lines up from row
/// to row. Per-model windows stay on the account's edit sheet.
private struct AccountUsageColumns: View {
  let account: AgentAccountInfo
  let now: Date

  var body: some View {
    Group {
      if let windows = account.accountWindows(now: now) {
        HStack(spacing: Scale.sp16) { ForEach(windows) { window($0) } }
      } else {
        Text("No usage data").foregroundStyle(Palette.cardSecondary).frame(maxWidth: .infinity, alignment: .leading)
      }
    }
    .font(.system(size: Scale.fsMini).monospacedDigit())
    .frame(width: usageColumnsWidth)
  }

  func window(_ bar: UsageBar) -> some View {
    VStack(spacing: Scale.sp5) {
      HStack(spacing: Scale.sp6) {
        Text(bar.percent).foregroundStyle(Palette.cardBody).accessibilityHidden(true)
        Spacer(minLength: 0)
        if !bar.resetsIn.isEmpty {
          Text(bar.resetsIn).foregroundStyle(Palette.cardSecondary).accessibilityLabel("resets in \(bar.resetsIn)")
        }
      }
      UsageMeter(bar: bar)
    }
    .help(Self.title(bar, now: now))
  }

  static func title(_ bar: UsageBar, now: Date) -> String {
    let used = "\(bar.id == "5h" ? "5-hour" : "Weekly"): \(bar.percent) used"
    return bar.resetsAt.map { "\(used), resets \(AccountDisplayRow.resetClock($0, now: now))" } ?? used
  }
}

/// The registry's suggested links: each pair it thinks is one account, with Link and Keep
/// separate.
struct AccountSuggestionsSection: View {
  let suggestions: [AccountSuggestion]
  let machines: [Machine]
  let isBusy: Bool
  /// The pair, and whether to link it (else keep it separate).
  let act: (AccountSuggestion, Bool) -> Void

  var body: some View {
    if !suggestions.isEmpty {
      SettingsSection("Suggested links") {
        ForEach(suggestions) { s in
          let names = "\(AccountSuggestion.name(s.first, machines)) and \(AccountSuggestion.name(s.second, machines))"
          SettingsRow("Looks like the same account", description: names) {
            HStack(spacing: Scale.sp8) {
              Button("Link") { act(s, true) }.pillButton(small: true).accessibilityLabel("Link \(names)")
              Button("Keep separate") { act(s, false) }.pillButton(small: true).accessibilityLabel("Keep separate \(names)")
            }
            .disabled(isBusy)
          }
        }
      }
    }
  }
}

/// Which member daemon's copy a synced account's Test checks. An offline member is listed but
/// cannot be chosen.
struct TestOnDaemonSheet: View {
  let choices: [(label: String, row: AccountRow?)]
  let isBusy: Bool
  let choose: (AccountRow) -> Void
  @Environment(\.dismiss) var dismiss

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Test account on a computer").font(.headline)
      Text("Choose the computer whose local credential to test.")
      HStack(spacing: Scale.sp8) {
        ForEach(choices.indices, id: \.self) { i in
          Button(choices[i].label) {
            if let row = choices[i].row {
              dismiss()
              choose(row)
            }
          }
          .pillButton()
          .disabled(choices[i].row == nil || isBusy)
        }
      }
      HStack {
        Spacer()
        Button("Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
      }
    }
    .padding(20)
    .frame(width: 420)
  }
}

/// Linking two accounts whose settings differ: which account's status, priority and scope the
/// linked one keeps.
struct LinkAccountsSheet: View {
  let suggestion: AccountSuggestion
  let machines: [Machine]
  let link: @MainActor (SyncedAgentAccount) async throws -> Void
  @State var keepID = ""
  @State var error: String?
  @State var isBusy = false
  @Environment(\.dismiss) var dismiss

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Link accounts").font(.headline)
      Text("The chosen account's status and priority will apply to every computer in the chosen sync scope.")
        .fixedSize(horizontal: false, vertical: true)
      Text("Keep settings from").font(.system(size: Scale.fsSmall, weight: .medium))
      Picker("Keep settings from", selection: $keepID) {
        ForEach([suggestion.first, suggestion.second]) { a in
          VStack(alignment: .leading, spacing: 2) {
            Text(AccountSuggestion.name(a, machines))
            Text(AccountSuggestion.settings(a)).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
          }
          .tag(a.id)
        }
      }
      .pickerStyle(.radioGroup)
      .labelsHidden()
      .disabled(isBusy)
      if let error { Text(error).foregroundStyle(Color.bossDanger) }
      HStack {
        Spacer()
        Button("Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
        Button("Link accounts", action: confirm).pillButton(.accent).keyboardShortcut(.defaultAction).disabled(isBusy)
      }
    }
    .padding(20)
    .frame(width: 460)
    .onAppear { if keepID.isEmpty { keepID = suggestion.preferred.id } }
  }

  func confirm() {
    let keep = keepID == suggestion.first.id ? suggestion.first : suggestion.second
    isBusy = true
    Task {
      do {
        try await link(keep)
        dismiss()
      } catch {
        self.error = error.localizedDescription
        isBusy = false
      }
    }
  }
}
