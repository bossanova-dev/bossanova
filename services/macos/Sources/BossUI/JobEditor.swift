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
  @State var wakesChat: Bool
  /// The chats the chosen repository's schedule can wake; nil until read.
  @State var chats: [WakeableChat]?
  @State var chatsError: String?
  let isNew: Bool

  init(model: AppModel, job: ScheduledJob?, saved: @escaping () -> Void) {
    self.model = model
    self.saved = saved
    isNew = job?.id.isEmpty ?? true
    var job = job ?? ScheduledJob(id: "", name: "", schedule: "0 9 * * 1-5")
    if job.id.isEmpty {
      if job.name.isEmpty { job.name = model[draft: .newScheduleName] }
      if job.prompt.isEmpty { job.prompt = model[draft: .newSchedule] }
    }
    _job = State(initialValue: job)
    _wakesChat = State(initialValue: !job.targetChatID.isEmpty)
  }

  var readOnly: Bool { job.isProjectFile }
  var onlineMachines: [Machine] { machines.filter(\.isOnline) }
  /// The repositories checked out on the chosen machine.
  var machineRepos: [(name: String, id: String)] {
    repositories.compactMap { r in r.machineRepoIDs[job.machineID].map { (r.displayName, $0) } }
  }

  var missing: MissingSetup? {
    .schedule(
      repositories: repositories, machine: job.machineID, machines: machines,
      isRead: !$repositories.isLoading && $repositories.loadError == nil && !$machines.isLoading && $machines.loadError == nil)
  }

  var canSave: Bool {
    !readOnly && !isWorking && !job.name.trimmingCharacters(in: .whitespaces).isEmpty
      && !job.schedule.trimmingCharacters(in: .whitespaces).isEmpty
      && !job.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
      && !job.machineID.isEmpty && !job.repoID.isEmpty
      && (!wakesChat || !job.targetChatID.isEmpty)
  }

  /// Where the chats are read; a chat belongs to one repository on one machine.
  struct ChatPlace: Equatable {
    var machineID: String
    var repoID: String
    var isRead: Bool
  }

  var chatOptions: [(value: String, label: String)] {
    let found = (chats ?? []).map { (value: $0.id, label: $0.label) }
    if job.targetChatID.isEmpty {
      let placeholder = job.repoID.isEmpty
        ? ScheduleWords.chooseRepository
        : chats == nil ? ScheduleWords.loadingChats : found.isEmpty ? ScheduleWords.noChats : ScheduleWords.chooseChat
      return [(value: "", label: placeholder)] + found
    }
    // A saved chat that is not in the list stays chosen, so a save keeps it.
    if found.contains(where: { $0.value == job.targetChatID }) { return found }
    return [(value: job.targetChatID, label: chats == nil ? "Loading…" : ScheduleWords.unlistedChat)] + found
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
        if !job.disabledReason.isEmpty {
          Text(ScheduleWords.pausedBecause(job.disabledReason))
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, Scale.sp16)
        }
        if readOnly {
          Text("This schedule is set by a file in the project, .boss-project.json. Change it there, and it updates here by itself.")
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, Scale.sp16)
        }
        if isNew, let missing {
          MissingSetupNote(missing: missing, subject: "A schedule", model: model).padding(.horizontal, Scale.sp16)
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
    .onChange(of: [job.machineID, job.repoID]) { job.targetChatID = "" }
    // A new schedule's words outlive an editor closed by mistake.
    .onChange(of: job.name) { if isNew { model[draft: .newScheduleName] = job.name } }
    .onChange(of: job.prompt) { if isNew { model[draft: .newSchedule] = job.prompt } }
    .task(id: ChatPlace(machineID: job.machineID, repoID: job.repoID, isRead: wakesChat)) { await readChats() }
    .onAppear {
      if isNew && job.machineID.isEmpty, let only = onlineMachines.first, onlineMachines.count == 1 {
        job.machineID = only.id
      }
    }
    .confirmationDialog("Delete “\(job.name)”?", isPresented: $isDeleteShown) {
      Button("Delete", role: .destructive, action: delete)
    } message: {
      Text(job.storedTargetChatID.isEmpty ? ScheduleWords.deleteSessionSchedule : ScheduleWords.deleteChatSchedule)
    }
  }

  var whatRuns: some View {
    SettingsSection("What runs") {
      SettingsRow("Name") {
        TextField("Name", text: $job.name, prompt: Text("nightly-report")).labelsHidden().accessibilityLabel("Name").settingsField()
      }
      if isNew {
        SettingsRow("Computer", description: whereWords) {
          SettingsSelect(
            label: "Computer", selection: $job.machineID,
            options: (job.machineID.isEmpty ? [("", "Choose…")] : []) + onlineMachines.map { ($0.id, $0.hostname) })
        }
        SettingsRow("Repository") {
          SettingsSelect(
            label: "Repository", selection: $job.repoID,
            options: (job.repoID.isEmpty ? [("", "Choose…")] : []) + machineRepos.map { ($0.id, $0.name) })
            .disabled(job.machineID.isEmpty)
        }
      } else {
        SettingsRow("Computer", description: whereWords) { SettingsValue(text: job.machineName) }
      }
      SettingsRow(ScheduleWords.runModeTitle) {
        SettingsSelect(
          label: ScheduleWords.runModeTitle, selection: $wakesChat,
          options: [(false, ScheduleWords.startSession), (true, ScheduleWords.wakeChat)])
      }
      if wakesChat {
        // Under its words, where a long chat title has the row's width to be cut at.
        SettingsStackRow {
          SettingsRowText(title: { Text(ScheduleWords.chatTitle) }, description: chatsError ?? ScheduleWords.chatHelp)
          SettingsSelect(label: ScheduleWords.chatTitle, selection: $job.targetChatID, options: chatOptions, isCut: true)
        }
      }
      SettingsStackRow {
        SettingsRowText(title: { Text("Prompt") }, description: promptWords)
        GrowingField(
          label: "Prompt", text: $job.prompt, prompt: "/boss-plan, or what the agent should do", size: Scale.fsSmall, color: Palette.title, lines: 3...8
        )
          .startsLineOnShiftReturn()
          .settingsField(width: nil)
      }
    }
  }

  var whereWords: String { wakesChat ? ScheduleWords.whereChat : ScheduleWords.whereSession }

  var promptWords: String {
    if wakesChat { return ScheduleWords.chatPromptHelp }
    return job.skill.isEmpty ? "What the agent should do, or a skill such as /boss-plan" : "Runs the skill \(job.skill)"
  }

  func readChats() async {
    chats = nil
    chatsError = nil
    guard wakesChat, !job.machineID.isEmpty, !job.repoID.isEmpty else { return }
    do {
      let found = try await router.current.wakeableChats(machineID: job.machineID, repoID: job.repoID)
      guard !Task.isCancelled else { return }
      chats = found
    } catch is CancellationError {
    } catch {
      chats = []
      chatsError = error.localizedDescription
    }
  }

  var whenItRuns: some View {
    SettingsSection("When") {
      SettingsRow("Schedule", description: "Choose a common time, or write your own: minute, hour, day of month, month, day of week") {
        HStack(spacing: Scale.sp6) {
          // The schedule in words beside its expression, as the web's form reads it back.
          SettingsValue(text: ScheduleWords.startingWords(ScheduleDescription.describe(job.schedule))).fixedSize()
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
          options: ScheduledJob.timezoneChoices(current: job.timezone).map { ($0, $0.isEmpty ? "Computer’s time zone" : $0) })
      }
      if !wakesChat {
        SettingsRow(ScheduleWords.limitTitle, description: ScheduleWords.limitHelp) {
          SettingsSelect(
            label: ScheduleWords.limitTitle, selection: $job.mostRuns,
            options: ScheduledJob.mostRunsChoices(current: job.storedMostRuns))
        }
      }
      SettingsRow(ScheduleWords.loadTitle, description: ScheduleWords.loadHelp) {
        SettingsToggle(label: ScheduleWords.loadTitle, isOn: $job.respectsSystemLoad)
      }
      SettingsRow("Paused", description: "It won’t run on its schedule until you turn this off.") {
        SettingsToggle(label: "Paused", isOn: Binding(get: { !job.isEnabled }, set: { job.isEnabled = !$0 }))
      }
    }
  }

  func save() {
    var draft = job
    if !wakesChat { draft.targetChatID = "" }
    draft.name = draft.name.trimmingCharacters(in: .whitespaces)
    draft.schedule = draft.schedule.trimmingCharacters(in: .whitespaces)
    draft.prompt = draft.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
    isWorking = true
    error = nil
    Task {
      do {
        _ = try await router.current.saveJob(draft)
        if isNew { (model[draft: .newScheduleName], model[draft: .newSchedule]) = ("", "") }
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
