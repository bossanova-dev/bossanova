import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

struct MachinesPage: View {
  let model: AppModel
  /// Set on an organization's Daemons page, which lists only its machines.
  var organizationID: String?
  @SharedReader(.machines) var allMachines

  var machines: [Machine] { allMachines.filter { organizationID == nil || $0.organizationID == organizationID } }

  var body: some View {
    Form {
      if organizationID == nil, let d = model.daemon {
        Section("This Mac’s bossd") {
          LabeledContent("Status") {
            Label(d.isRunning ? "Running" : "Not running", web: d.isRunning ? .check : .info)
              .foregroundStyle(d.isRunning ? Color.bossSuccess : Color.bossWarning)
          }
          if !d.isRunning { Text(d.detail).foregroundStyle(Palette.secondary) }
          LabeledContent("Kept running by", value: d.isManagedByApp ? "This app" : "The boss CLI (Homebrew)")
        }
      }
      Section(organizationID == nil ? "Machines" : "Daemons") {
        if machines.isEmpty { Text("No daemon runs this account’s repositories.").foregroundStyle(Palette.secondary) }
        ForEach(machines) { m in
          NavigationLink {
            MachineSettingsPage(model: model, machine: m)
          } label: {
            LabeledContent {
              Label(m.isOnline ? "Online" : "Offline", web: m.isOnline ? .check : .clock)
                .foregroundStyle(m.isOnline ? Color.bossSuccess : Palette.secondary)
            } label: {
              VStack(alignment: .leading) {
                Text(m.hostname)
                Text(m.activeSessions == 1 ? "1 active session" : "\(m.activeSessions) active sessions")
                  .font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
              }
            }
          }
          .disabled(!m.isOnline)
        }
      }
    }
    .tokenForm()
    .navigationTitle(organizationID == nil ? "Machines" : "Daemons")
  }
}

struct RepositoriesPage: View {
  let model: AppModel
  /// Set on an organization's Repositories page, which lists only its repositories.
  var organizationID: String?
  @SharedReader(.repositories) var allRepositories
  @SharedReader(.machines) var machines

  var repositories: [Repository] {
    allRepositories.filter { organizationID == nil || $0.organizationID == organizationID }
  }

  var body: some View {
    Form {
      Section("Repositories") {
        if repositories.isEmpty { Text("No repositories are registered. Run `boss repo add` in one.").foregroundStyle(Palette.secondary) }
        ForEach(repositories) { r in
          NavigationLink {
            RepoSettingsPage(model: model, repo: r, machines: machines.filter { r.machineRepoIDs[$0.id] != nil })
          } label: {
            LabeledContent {
              Text(r.machineRepoIDs.keys.compactMap { id in machines.first { $0.id == id }?.hostname }.sorted().joined(separator: ", "))
                .foregroundStyle(Palette.secondary)
            } label: {
              VStack(alignment: .leading) {
                Text(r.displayName)
                Text("\(r.id) · \(r.defaultBranch)").font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
              }
            }
          }
        }
      }
    }
    .tokenForm()
    .navigationTitle("Repositories")
  }
}

/// One repository's settings on one machine: its name, commands, pull request automations and
/// what happens after a merge. A save names the version it edited, so a concurrent change is
/// refused rather than overwritten.
struct RepoSettingsPage: View {
  let model: AppModel
  let repo: Repository
  let machines: [Machine]
  @State var machineID: String?
  @State var settings: RepoSettings?
  @State var saved: RepoSettings?
  @State var error: String?
  @State var isSaving = false

  var currentMachine: String? { machineID ?? machines.first?.id ?? repo.machineRepoIDs.keys.sorted().first }

  var body: some View {
    Form {
      if machines.count > 1 {
        Picker("Machine", selection: Binding(get: { currentMachine }, set: { machineID = $0 })) {
          ForEach(machines) { Text($0.hostname).tag(Optional($0.id)) }
        }
      }
      if let binding = Binding($settings) {
        Section("General") {
          TextField("Display name", text: binding.displayName)
          LabeledContent("Origin", value: repo.originURL)
          LabeledContent("Trusted repository", value: binding.wrappedValue.isTrusted ? "Yes" : "No")
        }
        Section("Commands") {
          TextField("Setup", text: binding.setupScript, prompt: Text("Runs in each new worktree"))
            .font(Typography.mono)
          TextField("Serve", text: binding.serveScript, prompt: Text("Starts the app for a session"))
            .font(Typography.mono)
        }
        Section("Pull requests") {
          Picker("Merge strategy", selection: binding.mergeStrategy) {
            ForEach(RepoSettings.MergeStrategy.allCases, id: \.self) { Text($0.label).tag($0) }
          }
          Toggle("Mark ready and merge when checks pass", isOn: binding.canAutoMerge)
          Toggle("Merge Dependabot updates", isOn: binding.canAutoMergeDependabot)
          Toggle("Repair automatically", isOn: binding.canAutoRepair)
          Toggle("Keep branches current", isOn: binding.shouldKeepBranchesCurrent)
        }
        Section("After merge") {
          Toggle("Archive the session", isOn: binding.shouldArchiveSessionsAfterMerge)
          Toggle("Delete its branches", isOn: binding.canAutoDeleteBranches)
        }
        Section("Agents") {
          Toggle("Rotate accounts", isOn: binding.canAutoRotate)
        }
        Section {
          HStack {
            if let error { Text(error).foregroundStyle(Color.bossDanger).lineLimit(3) }
            Spacer()
            Button("Revert") { settings = saved }.disabled(settings == saved)
            Button(isSaving ? "Saving…" : "Save", action: save)
              .keyboardShortcut(.defaultAction)
              .disabled(settings == saved || isSaving)
          }
        }
      } else if let error {
        Text(error).foregroundStyle(Color.bossDanger)
      } else {
        ProgressView().controlSize(.small)
      }
    }
    .tokenForm()
    .navigationTitle(repo.displayName)
    .task(id: currentMachine) { await load() }
  }

  func load() async {
    guard let m = currentMachine else { return }
    do {
      let s = try await model.router.current.repoSettings(repo, machineID: m)
      settings = s
      saved = s
      error = nil
    } catch {
      self.error = error.localizedDescription
    }
  }

  func save() {
    guard let m = currentMachine, let s = settings else { return }
    isSaving = true
    let backend = model.router.current
    Task {
      do {
        try await backend.updateRepoSettings(repo, machineID: m, s)
        await load()
        model.banner = AppModel.Banner(text: "Saved \(s.displayName)", isError: false)
      } catch {
        self.error = error.localizedDescription
      }
      isSaving = false
    }
  }
}

/// One machine's daemon settings: name, worktrees, polling, default agent, notifications,
/// account rotation, review pages and diagnostics. Cloud control is shown, not edited: the
/// machine sets it.
struct MachineSettingsPage: View {
  let model: AppModel
  let machine: Machine
  @State var settings: MachineSettings?
  @State var saved: MachineSettings?
  @State var error: String?
  @State var isSaving = false

  var body: some View {
    Form {
      if let b = Binding($settings) {
        Section("General") {
          if b.wrappedValue.name != nil {
            TextField("Name", text: Binding(get: { b.wrappedValue.name ?? "" }, set: { b.wrappedValue.name = $0 }))
          }
          TextField("Worktree folder", text: b.worktreeBaseDir).font(Typography.mono)
          Stepper("Poll every \(b.wrappedValue.pollIntervalSeconds) seconds", value: b.pollIntervalSeconds, in: 10...600, step: 10)
          if let n = b.wrappedValue.isNotificationsEnabled {
            Toggle("Desktop notifications", isOn: Binding(get: { n }, set: { b.wrappedValue.isNotificationsEnabled = $0 }))
          }
          if let c = b.wrappedValue.cloudControl { LabeledContent("Cloud control", value: c) }
        }
        Section("Agents") {
          Picker("Default agent", selection: b.defaultAgent) {
            ForEach(["antigravity", "claude", "codex", "opencode"], id: \.self) { Text(AgentChoice.agentLabel($0)).tag($0) }
            if !["claude", "codex", "opencode", "antigravity", ""].contains(b.wrappedValue.defaultAgent) {
              Text(b.wrappedValue.defaultAgent).tag(b.wrappedValue.defaultAgent)
            }
          }
          if let r = b.wrappedValue.isAccountRotationEnabled {
            Toggle("Rotate accounts", isOn: Binding(get: { r }, set: { b.wrappedValue.isAccountRotationEnabled = $0 }))
          }
        }
        if let p = b.wrappedValue.isProofPagesEnabled {
          Section("Review pages") {
            Toggle("Publish review pages", isOn: Binding(get: { p }, set: { b.wrappedValue.isProofPagesEnabled = $0 }))
          }
        }
        Section("Diagnostics") {
          Toggle("Error reports", isOn: b.isErrorTrackingEnabled)
          Toggle("Usage analytics", isOn: b.isEventTracingEnabled)
        }
        Section {
          HStack {
            if let error { Text(error).foregroundStyle(Color.bossDanger).lineLimit(3) }
            Spacer()
            Button("Revert") { settings = saved }.disabled(settings == saved)
            Button(isSaving ? "Saving…" : "Save", action: save)
              .keyboardShortcut(.defaultAction)
              .disabled(settings == saved || isSaving)
          }
        }
      } else if let error {
        Text(error).foregroundStyle(Color.bossDanger)
      } else {
        ProgressView().controlSize(.small)
      }
    }
    .tokenForm()
    .navigationTitle(machine.hostname)
    .task(id: machine.id) { await load() }
  }

  func load() async {
    do {
      let s = try await model.router.current.machineSettings(machineID: machine.id)
      settings = s
      saved = s
      error = nil
    } catch {
      self.error = error.localizedDescription
    }
  }

  func save() {
    guard let s = settings else { return }
    isSaving = true
    let backend = model.router.current
    Task {
      do {
        try await backend.updateMachineSettings(machineID: machine.id, s)
        await load()
        model.banner = AppModel.Banner(text: "Saved \(machine.hostname)", isError: false)
      } catch {
        self.error = error.localizedDescription
      }
      isSaving = false
    }
  }
}

/// Each machine's agent accounts: plan, health, and how much of the 5-hour and 7-day limits
/// each has used, with when they reset.
struct AgentAccountsPage: View {
  let model: AppModel
  @SharedReader(.machines) var machines
  @State var accounts: [String: [AgentAccountInfo]] = [:]
  @State var errors: [String: String] = [:]
  @Dependency(\.date.now) var now

  var body: some View {
    Form {
      ForEach(machines.filter(\.isOnline)) { m in
        Section(m.hostname) {
          if let e = errors[m.id] { Text(e).foregroundStyle(Palette.secondary) }
          if accounts[m.id]?.isEmpty == true { Text("No agent accounts. Add one with `boss account add`.").foregroundStyle(Palette.secondary) }
          ForEach(accounts[m.id] ?? []) { a in
            VStack(alignment: .leading, spacing: 6) {
              HStack {
                Text("\(a.provider.capitalized) · \(a.label)").fontWeight(.medium)
                if !a.tier.isEmpty { Text(a.tier).font(Typography.rowSecondary).foregroundStyle(Palette.secondary) }
                Spacer()
                if let until = a.cooldownUntil, until > now {
                  Text("Cooling down for \(RelativeTime.since(now, now: until))").font(Typography.rowSecondary).foregroundStyle(Color.bossWarning)
                } else if !a.health.isEmpty, a.health != "ok" {
                  Text(a.health.capitalized).font(Typography.rowSecondary).foregroundStyle(Color.bossWarning)
                }
              }
              if let u = a.usage5h { UsageBar(label: "5 hours", value: u, reset: a.reset5h, now: now) }
              if let u = a.usage7d { UsageBar(label: "7 days", value: u, reset: a.reset7d, now: now) }
            }
            .padding(.vertical, 2)
          }
        }
      }
    }
    .tokenForm()
    .navigationTitle("Agent accounts")
    .task(id: machines.map(\.id)) {
      for m in machines where m.isOnline {
        do {
          accounts[m.id] = try await model.router.current.agentAccounts(machineID: m.id)
          errors[m.id] = nil
        } catch {
          errors[m.id] = error.localizedDescription
        }
      }
    }
  }
}

struct UsageBar: View {
  let label: String
  let value: Double
  let reset: Date?
  let now: Date

  var body: some View {
    HStack(spacing: 8) {
      Text(label).font(Typography.rowSecondary).foregroundStyle(Palette.secondary).frame(width: 52, alignment: .leading)
      GeometryReader { g in
        ZStack(alignment: .leading) {
          Capsule().fill(Palette.secondary.opacity(0.15))
          Capsule()
            .fill(value >= 0.9 ? Color.bossDanger : value >= 0.7 ? Color.bossWarning : Color.bossAccent)
            .frame(width: g.size.width * min(max(value, 0), 1))
        }
      }
      .frame(height: 6)
      .accessibilityElement()
      .accessibilityLabel("\(label): \(Int((value * 100).rounded())) percent used")
      Text("\(Int((value * 100).rounded()))%").font(Typography.rowSecondary).monospacedDigit().frame(width: 38, alignment: .trailing)
      if let reset, reset > now {
        Text("resets in \(RelativeTime.since(now, now: reset))").font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
      }
    }
  }
}
