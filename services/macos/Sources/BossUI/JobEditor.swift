import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// Creates or edits a scheduled job: its name, the machine and repository it runs in, its cron
/// schedule and time zone, and the prompt or skill a fire runs. A job a repository's
/// .boss-project.json defines is shown read-only, since only that file changes it.
struct JobEditor: View {
  let model: AppModel
  let saved: () -> Void
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @Dependency(\.backend) var router
  @Environment(\.dismiss) var dismiss
  @State var job: ScheduledJob
  @State var isWorking = false
  @State var error: String?
  @State var isDeleteShown = false
  let isNew: Bool

  init(model: AppModel, job: ScheduledJob?, saved: @escaping () -> Void) {
    self.model = model
    self.saved = saved
    isNew = job?.id.isEmpty ?? true
    _job = State(initialValue: job ?? ScheduledJob(id: "", name: "", schedule: "0 9 * * 1-5"))
  }

  var readOnly: Bool { job.isProjectFile }
  var onlineMachines: [Machine] { machines.filter(\.isOnline) }
  /// The repositories checked out on the chosen machine.
  var machineRepos: [(name: String, id: String)] {
    repositories.compactMap { r in r.machineRepoIDs[job.machineID].map { (r.displayName, $0) } }
  }

  var canSave: Bool {
    !readOnly && !isWorking && !job.name.trimmingCharacters(in: .whitespaces).isEmpty
      && !job.schedule.trimmingCharacters(in: .whitespaces).isEmpty
      && !job.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
      && !job.machineID.isEmpty && !job.repoID.isEmpty
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      editorBody
    } else {
      VStack(spacing: 0) {
        DeviceNotVerifiedNotice(model: model, webPath: SchedulerPage.webPath(organizationID: nil))
        HStack {
          Spacer()
          Button("Close") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
        }
        .padding(.horizontal, Scale.sp24)
        .padding(.bottom, Scale.sp20)
      }
      .background(Palette.content)
      .frame(width: SettingsMetrics.column + 2 * Scale.sp24, height: 320)
    }
  }

  var editorBody: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp16) {
        Text(isNew ? "New schedule" : job.name)
          .font(.system(size: Scale.fsLarge, weight: .semibold))
          .foregroundStyle(Palette.title)
          .padding(.horizontal, Scale.sp16)
        if readOnly {
          Text("This schedule comes from the repository’s .boss-project.json. Change it there; the daemon picks it up on its next sync.")
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, Scale.sp16)
        }
        Group {
          whatRuns
          whenItRuns
        }
        .disabled(readOnly)
        SettingsFormButtons(error: error) {
          if !isNew && !readOnly {
            Button("Delete…", role: .destructive) { isDeleteShown = true }.pillButton(.danger)
            Spacer(minLength: 0)
          }
          Button(readOnly ? "Close" : "Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
          if !readOnly {
            Button(isNew ? "Add schedule" : "Save", action: save)
              .pillButton(.accent)
              .keyboardShortcut(.defaultAction)
              .disabled(!canSave)
          }
        }
      }
      .padding(.horizontal, Scale.sp24)
      .padding(.vertical, Scale.sp24)
    }
    .background(Palette.content)
    .frame(width: SettingsMetrics.column + 2 * Scale.sp24, height: 640)
    .onChange(of: job.machineID) {
      // A repository belongs to the machine it was picked on.
      if isNew && !machineRepos.contains(where: { $0.id == job.repoID }) { job.repoID = machineRepos.first?.id ?? "" }
      job.machineName = machines.first { $0.id == job.machineID }?.hostname ?? job.machineName
    }
    .onAppear {
      if isNew && job.machineID.isEmpty, let only = onlineMachines.first, onlineMachines.count == 1 {
        job.machineID = only.id
      }
    }
    .confirmationDialog("Delete “\(job.name)”?", isPresented: $isDeleteShown) {
      Button("Delete", role: .destructive, action: delete)
    } message: {
      Text("It stops running. Sessions it already started stay.")
    }
  }

  var whatRuns: some View {
    SettingsSection("What runs") {
      SettingsRow("Name") {
        TextField("Name", text: $job.name, prompt: Text("nightly-report")).labelsHidden().accessibilityLabel("Name").settingsField()
      }
      if isNew {
        SettingsRow("Machine", description: "Where the session starts") {
          SettingsSelect(
            label: "Machine", selection: $job.machineID,
            options: (job.machineID.isEmpty ? [("", "Choose…")] : []) + onlineMachines.map { ($0.id, $0.hostname) })
        }
        SettingsRow("Repository") {
          SettingsSelect(
            label: "Repository", selection: $job.repoID,
            options: (job.repoID.isEmpty ? [("", "Choose…")] : []) + machineRepos.map { ($0.id, $0.name) })
            .disabled(job.machineID.isEmpty)
        }
      } else {
        SettingsRow("Machine", description: "Where the session starts") { SettingsValue(text: job.machineName) }
      }
      SettingsStackRow {
        SettingsRowText(title: { Text("Prompt") }, description: job.skill.isEmpty ? "What the agent should do, or a skill such as /boss-plan" : "Runs the skill \(job.skill)")
        TextField("Prompt", text: $job.prompt, prompt: Text("/boss-plan, or what the agent should do"), axis: .vertical)
          .lineLimit(3...8)
          .settingsField(width: nil)
      }
    }
  }

  var whenItRuns: some View {
    SettingsSection("When") {
      SettingsRow("Schedule", description: "Minute, hour, day of month, month, day of week, as cron reads them") {
        HStack(spacing: Scale.sp6) {
          // The schedule in words beside its expression, as the web's form reads it back.
          SettingsValue(text: ScheduleDescription.describe(job.schedule)).fixedSize()
          TextField("Schedule", text: $job.schedule, prompt: Text("0 9 * * 1-5"))
            .labelsHidden()
            .accessibilityLabel("Schedule")
            .font(.system(size: Scale.fsSmall, design: .monospaced))
            .settingsField(width: 160)
          DropdownMenu {
            ForEach(ScheduledJob.presets, id: \.schedule) { p in
              MenuCheckRow(isOn: job.schedule == p.schedule, action: { job.schedule = p.schedule }) {
                Text(p.label)
                Text(p.schedule).font(.system(size: Scale.fsSmall, design: .monospaced)).foregroundStyle(Palette.secondary)
              }
            }
          } label: {
            SelectFace(text: "Presets")
          }
          .buttonStyle(.plain)
          .fixedSize()
        }
      }
      SettingsRow("Timezone") {
        SettingsSelect(
          label: "Timezone", selection: $job.timezone,
          options: ScheduledJob.timezoneChoices(current: job.timezone).map { ($0, $0.isEmpty ? "Daemon’s time zone" : $0) })
      }
      SettingsRow("Paused", description: "Skip this job’s schedule until it is resumed.") {
        SettingsToggle(label: "Paused", isOn: Binding(get: { !job.isEnabled }, set: { job.isEnabled = !$0 }))
      }
    }
  }

  func save() {
    var draft = job
    draft.name = draft.name.trimmingCharacters(in: .whitespaces)
    draft.schedule = draft.schedule.trimmingCharacters(in: .whitespaces)
    draft.prompt = draft.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
    isWorking = true
    error = nil
    Task {
      do {
        _ = try await router.current.saveJob(draft)
        saved()
        dismiss()
      } catch {
        self.error = error.localizedDescription
      }
      isWorking = false
    }
  }

  func delete() {
    isWorking = true
    Task {
      do {
        try await router.current.deleteJob(job)
        saved()
        dismiss()
      } catch {
        self.error = error.localizedDescription
      }
      isWorking = false
    }
  }
}
