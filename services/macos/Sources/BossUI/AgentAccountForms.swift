import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

// The web's Add and Edit account pages (services/web/src/features/accounts/components/
// AccountForms.tsx and EditAccountForm.tsx), as sheets in the settings page's column.
//
// The setup token lives only in the Add sheet's state: it becomes bytes once, at submit, is
// cleared before the sheet closes, and is never shown, logged or recorded anywhere else.

/// Each machine as the forms name it: `host — organization`.
func accountMachineLabel(_ m: Machine, _ organizations: [Organization]) -> String {
  guard !m.organizationID.isEmpty else { return m.hostname }
  return "\(m.hostname) — \(organizations.first { $0.id == m.organizationID }?.name ?? m.organizationID)"
}

/// A form sheet in the settings page's column, as the New API token sheet is.
struct AccountFormSheet<Content: View>: View {
  @ViewBuilder let content: Content
  @Environment(\.settingsPageTop) var top

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp16) { content }
      .padding(.horizontal, Scale.sp24)
      .padding(.top, top)
      .padding(.bottom, Scale.sp24)
      .frame(width: SettingsMetrics.column + 2 * Scale.sp24)
      .background(Palette.content)
  }
}

/// Adds an account to a computer by signing in on the provider's own page, or, for Claude, from a
/// setup token made elsewhere.
struct AddAgentAccountView: View {
  let model: AppModel
  /// The online computers; their row shows when there is more than one.
  let machines: [Machine]
  let added: () -> Void
  @State var signer: AgentSigner?
  @State var usesToken = false
  @SharedReader(.organizations) var organizations
  @Environment(\.dismiss) var dismiss
  @State var provider = "claude"
  @State var machineID = ""
  @State var label = ""
  @State var priority = ""
  @State var token = ""
  @State var error: String?
  @State var isWorking = false

  static let providers = [("antigravity", "Antigravity"), ("claude", "Claude"), ("codex", "Codex"), ("grok", "Grok")]

  var machine: String { machineID.isEmpty ? machines.first?.id ?? "" : machineID }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      formBody
    } else {
      AccountFormSheet {
        DeviceNotVerifiedNotice(model: model, webPath: "settings/accounts")
        SettingsFormButtons(error: nil) {
          Button("Close") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
        }
      }
    }
  }

  @ViewBuilder var formBody: some View {
    AccountFormSheet {
      if usesToken {
        SettingsSection("Account") {
          choices
          claudeFields
        }
        SettingsFormButtons(error: error) {
          Button("Cancel") { leaveToken() }.pillButton().keyboardShortcut(.cancelAction).disabled(isWorking)
          Button("Add account", action: add).pillButton(.accent).keyboardShortcut(.defaultAction).disabled(isWorking)
        }
      } else if let signer {
        AgentSignInSection(signer: signer, provider: provider) { choices }
        SettingsFormButtons(error: signer.error) {
          Button("Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
          if signer.signIn == nil, !signer.isBusy {
            if provider == "claude" { Button("Use a setup token") { usesToken = true }.pillButton() }
            Button(signer.error == nil ? "Sign in" : "Try again") { signIn(signer) }.pillButton(.accent).keyboardShortcut(.defaultAction)
              .disabled(machine.isEmpty)
          }
        }
      }
    }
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

  /// Which agent, and on which computer.
  @ViewBuilder var choices: some View {
    SettingsRow("Provider", description: "Which agent the account signs in to") {
      SettingsSelect(label: "Provider", selection: $provider, options: Self.providers.map { ($0.0, $0.1) })
    }
    if machines.count > 1 {
      SettingsRow("Computer", description: "Where the agent runs and its sign-in is kept") {
        SettingsSelect(
          label: "Computer", selection: Binding(get: { machine }, set: { machineID = $0 }),
          options: machines.map { ($0.id, accountMachineLabel($0, organizations)) }
            .sorted { $0.1.localizedStandardCompare($1.1) == .orderedAscending })
      }
    }
  }

  func signIn(_ signer: AgentSigner) {
    let (machine, provider) = (machine, provider)
    Task { await signer.start(machineID: machine, provider: provider) }
  }

  func leaveToken() {
    signer?.stop()
    (usesToken, token, error) = (false, "", nil)
  }

  @ViewBuilder var claudeFields: some View {
    SettingsRow("Label", description: "How the account appears in Bossanova") {
      TextField("Label", text: $label, prompt: Text("work@example.com")).labelsHidden().accessibilityLabel("Label").settingsField()
    }
    SettingsRow(
      "Setup token",
      description:
        "A token you made with Claude Code. It goes to your computer once and is never kept in the app."
    ) {
      SecureField(text: $token, prompt: Text("")) { Text("Setup token") }.labelsHidden().accessibilityLabel("Setup token").settingsField()
    }
    SettingsRow("Priority", description: "Lower is preferred; blank is 0") {
      TextField("Priority", text: $priority, prompt: Text("0")).labelsHidden().accessibilityLabel("Priority").settingsField()
    }
  }

  func add() {
    let label = label.trimmingCharacters(in: .whitespaces)
    let secret = token.trimmingCharacters(in: .whitespacesAndNewlines)
    if label.isEmpty { return error = "Give the account a label" }
    if secret.isEmpty { return error = "Paste the setup token" }
    if machine.isEmpty { return error = "No computer is connected to add the account to" }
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
      } catch {
        self.error = error.localizedDescription
        isWorking = false
      }
    }
  }
}

/// One account's label, priority, status and allowed models, its sync scope when it is synced,
/// and its usage and last credential check. A synced account's status, priority and scope go to
/// the registry against the version read; label and models stay this daemon's.
struct EditAgentAccountView: View {
  let model: AppModel
  let row: AccountRow
  let machines: [Machine]
  let saved: () -> Void
  @SharedReader(.organizations) var organizations
  @Environment(\.dismiss) var dismiss
  @Dependency(\.date.now) var now
  @State var synced: SyncedAgentAccount?
  @State var label: String
  @State var priority: String
  @State var status: String
  @State var models: String
  @State var scope: String
  @State var selected: [String]
  @State var error: String?
  @State var isWorking = false

  init(model: AppModel, row: AccountRow, synced: SyncedAgentAccount?, machines: [Machine], saved: @escaping () -> Void) {
    self.model = model
    self.row = row
    self.machines = machines
    self.saved = saved
    _synced = State(initialValue: synced)
    _label = State(initialValue: row.account.label)
    _models = State(initialValue: row.account.allowedModels.joined(separator: " "))
    let shared = Self.shared(row, synced)
    _priority = State(initialValue: shared.priority)
    _status = State(initialValue: shared.status)
    _scope = State(initialValue: shared.scope)
    _selected = State(initialValue: shared.selected)
  }

  /// The settings a synced account shares across its daemons, from the registry when it has them.
  static func shared(_ row: AccountRow, _ synced: SyncedAgentAccount?) -> (priority: String, status: String, scope: String, selected: [String]) {
    (
      String(synced?.priority ?? row.account.priority), (synced?.desiredStatus ?? row.account.status) == "disabled" ? "disabled" : "active",
      synced?.syncScope.nonEmptyScope ?? SyncedAgentAccount.allDaemons, synced?.members.filter(\.isSelected).map(\.machineID) ?? []
    )
  }

  /// `max · on delta`: what the account is, and the machine whose keyring holds this copy.
  var lede: String {
    let a = row.account
    let plan = a.tier.isEmpty ? AgentChoice.agentLabel(a.provider) : a.tier
    return "\(plan) · on \(row.machineName.isEmpty ? row.machineID : row.machineName)"
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      formBody
    } else {
      AccountFormSheet {
        DeviceNotVerifiedNotice(model: model, webPath: "settings/accounts")
        SettingsFormButtons(error: nil) {
          Button("Close") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
        }
      }
    }
  }

  @ViewBuilder var formBody: some View {
    let isSynced = synced != nil
    AccountFormSheet {
      Text(lede).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary).padding(.horizontal, Scale.sp16)
      SettingsSection("Account") {
        SettingsRow("Label", description: isSynced ? "Applies to this computer only" : "How the account appears in Bossanova") {
          TextField("Label", text: $label).labelsHidden().accessibilityLabel("Label").settingsField()
        }
        SettingsRow("Priority", description: isSynced ? "Applies to every synced computer" : "Lower is preferred") {
          TextField("Priority", text: $priority).labelsHidden().accessibilityLabel("Priority").settingsField()
        }
        SettingsRow("Status", description: isSynced ? "Applies to every synced computer" : "A disabled account is never chosen") {
          SettingsSelect(label: "Status", selection: $status, options: [("active", "Active"), ("disabled", "Disabled")])
        }
        SettingsRow(
          "Allowed models",
          description: "Space- or comma-separated model ids. Leave blank to keep the current set.\(isSynced ? " Applies to this computer only." : "")"
        ) {
          TextField("Allowed models", text: $models, prompt: Text("claude-opus-5 claude-sonnet-5")).labelsHidden()
            .accessibilityLabel("Allowed models").settingsField()
        }
      }
      if let synced { syncRows(synced) }
      AccountUsageSection(account: row.account, now: now)
      SettingsFormButtons(error: error) {
        Button("Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction).disabled(isWorking)
        Button("Save changes", action: save).pillButton(.accent).keyboardShortcut(.defaultAction).disabled(isWorking)
      }
    }
  }

  /// Which of the account's daemons it syncs to: all of them, or the ones switched on.
  func syncRows(_ synced: SyncedAgentAccount) -> some View {
    var ids: [String] = []
    for m in synced.members where !ids.contains(m.machineID) { ids.append(m.machineID) }
    return SettingsSection("Sync") {
      SettingsRow("Sync to", description: "Status and priority apply to every computer the account syncs to") {
        SettingsSelect(
          label: "Sync to", selection: $scope,
          options: [(SyncedAgentAccount.allDaemons, "All my computers"), (SyncedAgentAccount.selectedDaemons, "Only these computers")])
      }
      if scope == SyncedAgentAccount.selectedDaemons {
        ForEach(ids, id: \.self) { id in
          let name = machines.first { $0.id == id }.map { accountMachineLabel($0, organizations) } ?? id
          SettingsRow(name) {
            SettingsToggle(
              label: name,
              isOn: Binding(get: { selected.contains(id) }, set: { on in selected = on ? selected + [id] : selected.filter { $0 != id } }))
          }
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
          (priority, status, scope, selected) = Self.shared(row, newer)
          error = "This account changed elsewhere; review and save again"
          return
        }
        if synced == nil || !local.isEmpty {
          try await backend.updateAgentAccount(machineID: row.machineID, id: row.account.id, local)
        }
        dismiss()
        saved()
      } catch {
        self.error = error.localizedDescription
      }
    }
  }
}

extension String {
  /// A sync scope, or nil when the registry left it empty.
  fileprivate var nonEmptyScope: String? { isEmpty ? nil : self }
}

/// The account's rate-limit windows and the verdict of its last credential check.
struct AccountUsageSection: View {
  let account: AgentAccountInfo
  let now: Date

  var body: some View {
    let check = account.healthStatus
    SettingsSection("Usage") {
      SettingsRow("Rate limits", description: "How much of each window this account has used") {
        UsageMeters(account: account, now: now)
      }
      SettingsRow("Credential check", description: account.lastTestError.isEmpty ? "The last live check of the stored credential" : account.lastTestError) {
        StatusDot(text: check.text.prefix(1).uppercased() + check.text.dropFirst(), intent: check.intent)
      }
    }
  }
}

/// Each window's meter (`.usage-bars`): its name, a bar coloured by how full it is, the share used,
/// and when it resets under it.
struct UsageMeters: View {
  let account: AgentAccountInfo
  let now: Date

  var body: some View {
    Group {
      if let bars = account.usageBars(now: now) {
        Grid(alignment: .leading, horizontalSpacing: Scale.sp8, verticalSpacing: Scale.sp6) {
          ForEach(bars) { bar in
            GridRow {
              Text(bar.label)
              UsageMeter(bar: bar).frame(width: 120)
              Text(bar.percent).monospacedDigit().frame(minWidth: 36, alignment: .trailing)
            }
            if !bar.resetsIn.isEmpty {
              GridRow {
                Color.clear.gridCellUnsizedAxes([.horizontal, .vertical])
                Text("resets in \(bar.resetsIn)").foregroundStyle(Palette.tertiary).gridCellColumns(2)
                  .frame(maxWidth: .infinity, alignment: .trailing)
              }
            }
          }
        }
      } else {
        Text("—")
      }
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.cardSecondary)
    .frame(minWidth: 200, alignment: .trailing)
    .help(account.usageTitle(now: now))
  }
}

/// One window's meter (`.usage-bar-meter`): its fill, and the tint of it behind, carry how full the
/// window is, in the status dots' colours.
struct UsageMeter: View {
  let bar: UsageBar

  var fill: Color {
    switch bar.severity {
    case .ok: Token.accent
    case .warn: Token.yellow
    case .critical: Token.red
    }
  }

  var body: some View {
    Capsule().fill(fill.opacity(0.22))
      .overlay(alignment: .leading) {
        GeometryReader { g in Capsule().fill(fill).frame(width: g.size.width * bar.fraction) }
      }
      .clipShape(Capsule())
      .frame(height: 6)
      .accessibilityElement()
      .accessibilityLabel(bar.longLabel)
      .accessibilityValue(bar.percent)
  }
}
