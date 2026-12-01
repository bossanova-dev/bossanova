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
    VStack(alignment: .leading, spacing: 0) {
      Text(isNew ? "New scheduled job" : job.name).font(.headline).padding([.horizontal, .top], 20)
      Form {
        if readOnly {
          Text("This schedule comes from the repository’s .boss-project.json. Change it there; the daemon picks it up on its next sync.")
            .foregroundStyle(Palette.secondary)
        }
        Section {
          TextField("Name", text: $job.name, prompt: Text("nightly-report"))
          if isNew {
            Picker("Machine", selection: $job.machineID) {
              if job.machineID.isEmpty { Text("Choose…").tag("") }
              ForEach(onlineMachines) { Text($0.hostname).tag($0.id) }
            }
            Picker("Repository", selection: $job.repoID) {
              if job.repoID.isEmpty { Text("Choose…").tag("") }
              ForEach(machineRepos, id: \.id) { Text($0.name).tag($0.id) }
            }
            .disabled(job.machineID.isEmpty)
          } else {
            LabeledContent("Machine", value: job.machineName)
          }
        }
        Section {
          LabeledContent("Schedule") {
            HStack {
              TextField("Schedule", text: $job.schedule).labelsHidden().font(Typography.mono)
                .multilineTextAlignment(.trailing)
              Menu("Presets") {
                ForEach(ScheduledJob.presets, id: \.schedule) { p in
                  Button("\(p.label)  \(p.schedule)") { job.schedule = p.schedule }
                }
              }
              .menuStyle(.borderlessButton)
              .fixedSize()
            }
          }
          Picker("Time zone", selection: $job.timezone) {
            ForEach(ScheduledJob.timezoneChoices(current: job.timezone), id: \.self) { z in
              Text(z.isEmpty ? "Daemon’s time zone" : z).tag(z)
            }
          }
        } footer: {
          Text("Minute, hour, day of month, month, day of week, as cron reads them.")
        }
        Section {
          TextField("Prompt", text: $job.prompt, prompt: Text("/boss-plan, or what the agent should do"), axis: .vertical)
            .lineLimit(3...8)
          if !job.skill.isEmpty {
            LabeledContent("Runs the skill", value: job.skill)
          }
          Toggle("Enabled", isOn: $job.isEnabled)
        }
      }
      .tokenForm()
      .disabled(readOnly)
      if let error {
        Text(error).foregroundStyle(Color.bossDanger).padding(.horizontal, 20)
      }
      HStack {
        if !isNew && !readOnly {
          Button("Delete…", role: .destructive) { isDeleteShown = true }
        }
        Spacer()
        Button(readOnly ? "Close" : "Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
        if !readOnly {
          Button(isNew ? "Add Job" : "Save", action: save)
            .keyboardShortcut(.defaultAction)
            .primaryButton()
            .disabled(!canSave)
        }
      }
      .padding(20)
    }
    .frame(width: 520)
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
