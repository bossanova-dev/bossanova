import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The agent accounts the daemons rotate through: suggested links, then the synced accounts and
/// those local to one daemon, each with its usage.
struct AgentAccountsPage: View {
  let model: AppModel
  @SharedReader(.machines) var machines
  @SharedReader(.sessions) var sessions
  @Dependency(\.date.now) var now
  @State private var rows: [AccountRow] = []
  @State private var registry: SyncedAccounts?
  @State private var isRegistryUnread = false
  @State private var readErrors: [String] = []
  @State private var isLoaded = false
  /// The keys removed here, which the registry lists until the daemon reports.
  @State private var removed: Set<String> = []
  @State private var isBusy = false
  @State private var isAdding = false
  @State private var editing: Editing?
  @State private var signingIn: AccountRow?
  @State private var removing: AccountDisplayRow?
  @State private var linking: AccountSuggestion?

  struct Editing: Identifiable {
    let row: AccountRow
    let synced: SyncedAgentAccount?
    var id: String { row.id }
  }

  var online: [Machine] { machines.filter(\.isOnline) }

  var body: some View {
    if model.capabilities.contains(.machineContent) { list } else { NotVerifiedNote(model: model).navigationTitle("Agent accounts") }
  }

  var list: some View {
    let display = AccountDisplayRow.merge(rows, registry: registry, removed: removed)
    let groups = AccountGroups(display)
    let problems = readErrors + (isRegistryUnread ? ["Sync status unavailable"] : [])
    return SettingsForm("Agent accounts", lede: problems.joined(separator: "\n")) {
      ForEach(PlanLeftOffer.all(rows.map { .init(machineID: $0.machineID, account: $0.account) }, now: now)) { offer in
        Section { PlanLeftCard(offer: offer, model: model, now: now) { Task { await load(refresh: false) } } }
      }
      if let suggestions = registry?.shownSuggestions, !suggestions.isEmpty {
        Section(titled: "Suggested links") {
          ForEach(suggestions) { s in
            VStack(alignment: .leading, spacing: Scale.sp10) {
              RowWords(title: "Looks like the same account", detail: "\(AccountSuggestion.name(s.first, machines)) and \(AccountSuggestion.name(s.second, machines))")
              HStack(spacing: Scale.sp8) {
                Button("Link") { if s.settingsDiffer { linking = s } else { link(s, keep: s.preferred) } }.buttonStyle(.pillPrimary)
                Button("Keep separate") { act { try await $0.separateSyncedAgentAccounts(firstID: s.first.id, secondID: s.second.id) } }.buttonStyle(.pill)
              }
              .disabled(isBusy)
            }
            .padding(.vertical, Scale.sp4)
          }
        }
      }
      Section(titled: "Synced") {
        ForEach(groups.synced) { row($0) }
        // With no computer read there is no account to know of either.
        if machines.isEmpty, $machines.loadError != nil {
          NoRows($machines, "", model: model)
        } else {
          ListNote(text: AccountGroups.note(
            isLoaded: isLoaded, total: display.count, synced: groups.synced.count, readFailed: !readErrors.isEmpty, onlineDaemons: online.count))
        }
      }
      if !groups.local.isEmpty { Section(titled: "On one computer only") { ForEach(groups.local) { row($0) } } }
    }
    .toolbar {
      AddButton(label: "Add account", isOff: online.isEmpty) { isAdding = true }
    }
    .refreshable { await load(refresh: true) }
    .task(id: online.map(\.id)) {
      while !Task.isCancelled {
        await load(refresh: false)
        try? await Task.sleep(for: .seconds(30))
      }
    }
    .phoneSheet(isPresented: $isAdding, detents: [.large]) { AddAccountSheet(model: model, machines: online) { done("Account added") } }
    .phoneSheet(item: $editing, detents: [.large]) { e in
      EditAccountSheet(model: model, row: e.row, synced: e.synced, machines: machines) { done("Account updated") }
    }
    .phoneSheet(item: $signingIn, detents: [.large]) { r in SignInAgainSheet(model: model, row: r) { done("Signed in again") } }
    .confirmationDialog(
      "Remove account?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }), titleVisibility: .visible,
      presenting: removing
    ) { d in
      Button("Remove", role: .destructive) { remove(d) }
    } message: { Text($0.removeMessage(machines)) }
    .confirmationDialog(
      "Keep settings from", isPresented: Binding(get: { linking != nil }, set: { if !$0 { linking = nil } }), titleVisibility: .visible, presenting: linking
    ) { s in
      ForEach([s.first, s.second]) { a in
        Button("\(AccountSuggestion.name(a, machines)): \(AccountSuggestion.settings(a))") { link(s, keep: a) }
      }
    } message: { _ in Text("The chosen account’s status and priority will apply to every computer in the chosen sync scope.") }
  }

  func row(_ d: AccountDisplayRow) -> some View {
    let status = d.status(now: now)
    return VStack(alignment: .leading, spacing: Scale.sp10) {
      HStack(spacing: Scale.sp10) {
        StatusDot(text: "", intent: status.intent)
        RowWords(title: d.title, detail: d.description(machines, inUse: d.inUse(sessions.sessions.accountUseCounts), status: status))
        Spacer(minLength: 0)
        MoreMenu("Actions for \(d.name)") {
          if let editable = d.editable {
            Button("Edit") { editing = Editing(row: editable, synced: d.synced) }
            Button("Sign in again") { signingIn = editable }
          }
          if d.isSynced {
            Menu("Test on") {
              let choices = d.testChoices(machines)
              ForEach(choices.indices, id: \.self) { i in
                Button(choices[i].label) { if let r = choices[i].row { test(r) } }.disabled(choices[i].row == nil)
              }
            }
          } else {
            Button("Test") { test(d.row) }
          }
          Button("Remove…", role: .destructive) { removing = d }
        }
        .disabled(isBusy || (d.isSynced && d.members.isEmpty))
      }
      if let windows = d.row.account.accountWindows(now: now) {
        HStack(spacing: Scale.sp16) { ForEach(windows) { UsageMeter(bar: $0) } }.padding(.bottom, Scale.sp4)
      }
    }
  }

  func load(refresh: Bool) async {
    let backend = model.router.current
    guard let read = try? await backend.accountRows(on: online, refresh: refresh) else { return }
    do {
      registry = try await backend.syncedAgentAccounts()
      isRegistryUnread = false
    } catch let e as BackendError where e.kind == .unsupported {
      registry = nil
      isRegistryUnread = false
    } catch { isRegistryUnread = true }
    (rows, readErrors, isLoaded) = (read.rows, read.errors, true)
  }

  func done(_ message: String) {
    model.banner = .init(text: message, isError: false)
    Task { await load(refresh: false) }
  }

  func act(_ body: @escaping @MainActor (any BossBackend) async throws -> Void) {
    guard !isBusy else { return }
    isBusy = true
    model.write {
      defer { isBusy = false }
      try await body($0)
      await load(refresh: false)
    }
  }

  func link(_ s: AccountSuggestion, keep: SyncedAgentAccount) {
    act { try await $0.linkSyncedAgentAccounts(keepID: keep.id, mergeID: keep.id == s.first.id ? s.second.id : s.first.id) }
  }

  func test(_ row: AccountRow) {
    act {
      let notice = try await $0.testAgentAccount(machineID: row.machineID, id: row.account.id).notice
      model.banner = .init(text: notice.text, isError: notice.intent == .danger)
    }
  }

  /// Removes every daemon's copy on its own, so one that cannot be reached does not stop the rest.
  func remove(_ d: AccountDisplayRow) {
    act { backend in
      var failures: [String] = []
      for t in d.removeTargets {
        do {
          try await backend.removeAgentAccount(machineID: t.machineID, id: t.account.id)
          removed.insert(t.id)
        } catch { failures.append("\(t.machineName): \(error.localizedDescription)") }
      }
      model.banner = failures.isEmpty ? .init(text: "Account removed", isError: false) : .init(text: failures.joined(separator: "; "), isError: true)
    }
  }
}

/// One rate-limit window: its share used, a bar coloured by how full it is, and when it resets.
struct UsageMeter: View {
  let bar: UsageBar

  var body: some View {
    VStack(spacing: Scale.sp5) {
      HStack(spacing: Scale.sp4) {
        Text(bar.id == "5h" ? "5-hour" : bar.id == "7d" ? "Weekly" : bar.label).foregroundStyle(Palette.secondary)
        Text(bar.percent).foregroundStyle(Palette.title)
        Spacer(minLength: 0)
        Text(bar.resetsIn).foregroundStyle(Palette.tertiary)
      }
      .font(Face.micro.monospacedDigit())
      .lineLimit(1)
      UsageTrack(bar: bar)
    }
    .accessibilityElement()
    .accessibilityLabel(bar.longLabel)
    .accessibilityValue(bar.resetsIn.isEmpty ? bar.percent : "\(bar.percent), resets in \(bar.resetsIn)")
  }
}

/// A meter's bar alone: blue, then yellow and red as its limit nears.
struct UsageTrack: View {
  let bar: UsageBar

  var fill: Color {
    switch bar.severity {
    case .ok: Token.accent
    case .warn: Token.yellow
    case .critical: Token.red
    }
  }

  var body: some View {
    Capsule().fill(fill.opacity(0.22)).frame(height: 6)
      .overlay(alignment: .leading) { GeometryReader { g in Capsule().fill(fill).frame(width: g.size.width * bar.fraction) } }
      .clipShape(Capsule())
  }
}

/// Adds an account by signing in on the provider's own page, or, for Claude, from a setup token made
/// elsewhere. The token lives only here: it becomes bytes once, goes to the computer and is cleared.
private struct AddAccountSheet: View {
  let model: AppModel
  let machines: [Machine]
  let added: () -> Void
  @State private var signer: AgentSigner?
  @State private var isPageShown = false
  @State private var usesToken = false
  @State private var provider = "claude"
  @State private var machineID = ""
  @State private var label = ""
  @State private var priority = ""
  @State private var token = ""
  @State private var error: String?
  @State private var isWorking = false
  @Environment(\.dismiss) private var dismiss

  var machine: String { machineID.isEmpty ? machines.first?.id ?? "" : machineID }

  var body: some View {
    SheetFrame(title: "Add account", isUnsaved: usesToken && !(label + token).isEmpty) {
      TokenForm {
        Section {
          SetPicker("Provider", selection: $provider, options: [("antigravity", "Antigravity"), ("claude", "Claude"), ("codex", "Codex"), ("grok", "Grok")])
          if machines.count > 1 {
            SetPicker("Computer", selection: Binding(get: { machine }, set: { machineID = $0 }), options: machines.map { ($0.id, $0.hostname) })
          }
        }
        if usesToken {
          Section {
            FieldRow(title: "Label", text: $label, prompt: "work@example.com")
            FieldRow(title: "Setup token", text: $token, isSecret: true, prompt: "sk-ant-oat…")
            FieldRow(title: "Priority", detail: "Lower is preferred; blank is 0", text: $priority, prompt: "0")
          } footer: {
            FootNote("A token you made with Claude Code. It goes to your computer once and is never kept on this iPhone.")
          }
          if let error { ErrorNote(error) }
          Section { RowButton("Sign in instead") { leaveToken() } }
        } else if let signer {
          AgentSignInSection(signer: signer, provider: provider, isPageShown: $isPageShown) { signIn(signer) }
          if provider == "claude", signer.signIn == nil, !signer.isBusy {
            Section { RowButton("Use a setup token…") { usesToken = true } }
          }
        }
      }
      .toolbar { SaveButton(title: "Add", isShown: usesToken, isBusy: isWorking, action: add) }
    }
    .agentSignInPage(signer, isShown: $isPageShown)
    .onAppear {
      guard signer == nil else { return }
      signer = AgentSigner(backend: { model.router.current }) { _ in
        dismiss()
        added()
      }
    }
    .onDisappear { signer?.stop() }
    .onChange(of: provider) { if provider != "claude" { leaveToken() } else { signer?.stop() } }
    .onChange(of: machine) { signer?.stop() }
  }

  func signIn(_ signer: AgentSigner) {
    let (machine, provider) = (machine, provider)
    Task { await signer.start(machineID: machine, provider: provider) }
  }

  func leaveToken() {
    signer?.stop()
    (usesToken, token, error) = (false, "", nil)
  }

  func add() {
    let label = label.trimmingCharacters(in: .whitespaces)
    let secret = token.trimmingCharacters(in: .whitespacesAndNewlines)
    if label.isEmpty { return error = "Give the account a label." }
    if secret.isEmpty { return error = "Paste the setup token." }
    if machine.isEmpty { return error = "No computer is online to add the account to." }
    error = nil
    isWorking = true
    let (provider, machine, priority) = (provider, machine, AgentAccountEdit.parsePriority(priority))
    Task {
      do {
        try await model.router.current.addAgentAccount(
          machineID: machine, provider: provider, label: label, priority: priority, credential: Data(secret.utf8))
        token = ""
        dismiss()
        added()
      } catch { self.error = error.localizedDescription }
      isWorking = false
    }
  }
}

/// An account's label, priority, status and models, its sync scope when synced, and its usage. A
/// synced account's status, priority and scope go to the registry against the version read.
private struct EditAccountSheet: View {
  let model: AppModel
  let row: AccountRow
  let machines: [Machine]
  let saved: () -> Void
  @Dependency(\.date.now) var now
  @State private var synced: SyncedAgentAccount?
  @State private var label: String
  @State private var priority = ""
  @State private var status = "active"
  @State private var models: String
  @State private var scope = SyncedAgentAccount.allDaemons
  @State private var selected: [String] = []
  @State private var error: String?
  @State private var isWorking = false
  @Environment(\.dismiss) private var dismiss

  init(model: AppModel, row: AccountRow, synced: SyncedAgentAccount?, machines: [Machine], saved: @escaping () -> Void) {
    self.model = model
    self.row = row
    self.machines = machines
    self.saved = saved
    _synced = State(initialValue: synced)
    _label = State(initialValue: row.account.label)
    _models = State(initialValue: row.account.allowedModels.joined(separator: " "))
  }

  /// The settings a synced account shares across its daemons, from the registry when it has them.
  var shared: SyncedAccountEdit {
    SyncedAccountEdit(
      status: (synced?.desiredStatus ?? row.account.status) == "disabled" ? "disabled" : "active",
      priority: synced?.priority ?? row.account.priority,
      scope: synced.map { $0.syncScope.isEmpty ? SyncedAgentAccount.allDaemons : $0.syncScope } ?? SyncedAgentAccount.allDaemons,
      selected: synced?.members.filter(\.isSelected).map(\.machineID) ?? [])
  }

  func readShared() {
    let s = shared
    (priority, status, scope, selected) = (String(s.priority), s.status, s.scope, s.selected)
  }

  /// Until the sheet has filled its fields in, there is nothing to lose.
  var isUnsaved: Bool {
    let s = shared
    return !priority.isEmpty
      && (label != row.account.label || models != row.account.allowedModels.joined(separator: " ") || priority != String(s.priority)
        || status != s.status || scope != s.scope || Set(selected) != Set(s.selected))
  }

  var body: some View {
    let isSynced = synced != nil
    let check = row.account.healthStatus
    SheetFrame(title: row.account.label.isEmpty ? "Account" : row.account.label, isUnsaved: isUnsaved) {
      TokenForm {
        Section {
          FieldRow(title: "Label", text: $label)
          FieldRow(title: "Priority", detail: "Lower is preferred", text: $priority)
          SetPicker("Status", selection: $status, options: [("active", "Active"), ("disabled", "Disabled")])
          FieldRow(title: "Allowed models", detail: "Separate model ids with spaces. Leave blank to keep the current set.", text: $models, prompt: "Unchanged")
        } footer: {
          FootNote(isSynced ? "Priority and status apply to every synced computer; label and models to \(row.machineName) only." : "On \(row.machineName).")
        }
        if let synced { sync(synced) }
        Section(titled: "Usage") {
          if let bars = row.account.usageBars(now: now) { ForEach(bars) { UsageMeter(bar: $0) } } else { ListNote(text: "No usage data") }
          SetRow("Credential check", row.account.lastTestError.isEmpty ? "The last live check of the stored credential" : row.account.lastTestError) {
            StatusDot(text: check.text.prefix(1).uppercased() + check.text.dropFirst(), intent: check.intent)
          }
        }
        if let error { ErrorNote(error) }
      }
      .toolbar { SaveButton(isBusy: isWorking, action: save) }
    }
    .onAppear { if priority.isEmpty { readShared() } }
  }

  func sync(_ synced: SyncedAgentAccount) -> some View {
    var ids: [String] = []
    for m in synced.members where !ids.contains(m.machineID) { ids.append(m.machineID) }
    let daemons = ids
    return Section(titled: "Sync") {
      SetPicker(
        "Sync to", selection: $scope,
        options: [(SyncedAgentAccount.allDaemons, "All my computers"), (SyncedAgentAccount.selectedDaemons, "Only these computers")])
      if scope == SyncedAgentAccount.selectedDaemons {
        ForEach(daemons, id: \.self) { id in
          SetToggle(
            machines.first { $0.id == id }?.hostname ?? id,
            isOn: Binding(get: { selected.contains(id) }, set: { on in selected = on ? selected + [id] : selected.filter { $0 != id } }))
        }
      }
    }
  }

  func save() {
    error = nil
    isWorking = true
    let backend = model.router.current
    let local = AgentAccountEdit.local(row.account, isSynced: synced != nil, label: label, priority: priority, status: status, allowedModels: models)
    let shared = SyncedAccountEdit(status: status, priority: AgentAccountEdit.parsePriority(priority), scope: scope, selected: selected)
    Task {
      defer { isWorking = false }
      do {
        if let current = synced, shared.changes(current), let newer = try await backend.updateSyncedAgentAccount(current, shared) {
          // Another change got there first: show it, and save only once it is reviewed.
          synced = newer
          readShared()
          error = "This account changed elsewhere; review and save again."
          return
        }
        if synced == nil || !local.isEmpty { try await backend.updateAgentAccount(machineID: row.machineID, id: row.account.id, local) }
        dismiss()
        saved()
      } catch { self.error = error.localizedDescription }
    }
  }
}
