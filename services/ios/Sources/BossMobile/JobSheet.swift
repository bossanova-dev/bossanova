import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// Creates or edits a scheduled job. A job a repository's .boss-project.json defines is shown
/// read-only, since only that file changes it.
struct JobSheet: View {
  let model: AppModel
  let saved: () -> Void
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @Environment(\.dismiss) private var dismiss
  @State private var job: ScheduledJob
  @State private var isWorking = false
  @State private var error: String?
  @State private var isDeleteShown = false
  @State private var wakesChat: Bool
  /// The chats the chosen repository's schedule can wake; nil until read.
  @State private var chats: [WakeableChat]?
  @State private var chatsError: String?
  let isNew: Bool
  private let original: ScheduledJob

  init(model: AppModel, job: ScheduledJob?, saved: @escaping () -> Void) {
    self.model = model
    self.saved = saved
    isNew = job?.id.isEmpty ?? true
    let job = job ?? ScheduledJob(id: "", name: "", schedule: "0 9 * * 1-5")
    original = job
    _job = State(initialValue: job)
    _wakesChat = State(initialValue: !job.targetChatID.isEmpty)
  }

  var readOnly: Bool { job.isProjectFile }
  var online: [Machine] { machines.filter(\.isOnline) }
  var machineRepos: [(name: String, id: String)] {
    repositories.compactMap { r in r.machineRepoIDs[job.machineID].map { (r.displayName, $0) } }
  }
  var canSave: Bool {
    !readOnly && !isWorking && !trim(job.name).isEmpty && !trim(job.schedule).isEmpty && !trim(job.prompt).isEmpty
      && !job.machineID.isEmpty && !job.repoID.isEmpty && (!wakesChat || !job.targetChatID.isEmpty)
  }

  /// The machine and repository of a new schedule fill themselves in, so they do not count.
  var isUnsaved: Bool {
    var typed = job
    if isNew { (typed.machineID, typed.machineName, typed.repoID) = (original.machineID, original.machineName, original.repoID) }
    return typed != original || wakesChat == original.targetChatID.isEmpty
  }

  func trim(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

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
    SheetFrame(title: isNew ? "New schedule" : job.name, isUnsaved: isUnsaved) {
      if model.capabilities.contains(.machineContent) { form } else { NotVerifiedNote(model: model) }
    }
  }

  var form: some View {
    TokenForm {
      if !job.disabledReason.isEmpty { FootNote(ScheduleWords.pausedBecause(job.disabledReason)) }
      if readOnly {
        FootNote("This schedule comes from the repository’s .boss-project.json. Change it there, and the computer picks it up at its next sync.")
      }
      whatRuns.disabled(readOnly)
      when.disabled(readOnly)
      limits.disabled(readOnly)
      if let error { ErrorNote(error) }
      if !isNew, !readOnly { RowButton("Delete schedule…", isDanger: true) { isDeleteShown = true } }
    }
    .toolbar { SaveButton(title: isNew ? "Add" : "Save", isShown: !readOnly, isOff: !canSave, isBusy: isWorking, action: save) }
    .closesKeyboard()
    .onChange(of: job.machineID) {
      if isNew, !machineRepos.contains(where: { $0.id == job.repoID }) { job.repoID = machineRepos.first?.id ?? "" }
      job.machineName = machines.first { $0.id == job.machineID }?.hostname ?? job.machineName
    }
    .onChange(of: [job.machineID, job.repoID]) { job.targetChatID = "" }
    .task(id: [job.machineID, job.repoID, String(wakesChat)]) { await readChats() }
    .onAppear { if isNew, job.machineID.isEmpty, online.count == 1, let only = online.first { job.machineID = only.id } }
    .confirmationDialog("Delete “\(job.name)”?", isPresented: $isDeleteShown, titleVisibility: .visible) {
      Button("Delete", role: .destructive) { write { try await $0.deleteJob(job) } }
    } message: {
      Text(job.storedTargetChatID.isEmpty ? ScheduleWords.deleteSessionSchedule : ScheduleWords.deleteChatSchedule)
    }
  }

  var whatRuns: some View {
    Section {
      FieldRow(title: "Name", text: $job.name, prompt: "nightly-report")
      if isNew {
        SetPicker("Computer", selection: $job.machineID, options: choose(job.machineID, online.map { ($0.id, $0.hostname) }))
        SetPicker("Repository", selection: $job.repoID, options: choose(job.repoID, machineRepos.map { ($0.id, $0.name) }))
          .disabled(job.machineID.isEmpty)
      } else {
        SetRow("Computer") { SetValue(text: job.machineName) }
      }
      SetPicker(
        ScheduleWords.runModeTitle, selection: $wakesChat, options: [(false, ScheduleWords.startSession), (true, ScheduleWords.wakeChat)])
      if wakesChat { SetPicker(ScheduleWords.chatTitle, selection: $job.targetChatID, options: chatOptions) }
      FieldRow(title: "Prompt", text: $job.prompt, isProse: true, prompt: "/boss-plan, or what the agent should do").lineLimit(3...10)
    } header: {
      CardTitle("What runs")
    } footer: {
      if wakesChat { FootNote(chatsError ?? ScheduleWords.chatHelp) }
    }
  }

  var when: some View {
    Section {
      HStack {
        FieldRow(title: "Schedule", text: $job.schedule, isMono: true, prompt: "0 9 * * 1-5").keyboardType(.numbersAndPunctuation)
        Menu("Presets") { ForEach(ScheduledJob.presets, id: \.schedule) { p in Button(p.label) { job.schedule = p.schedule } } }.buttonStyle(.pill)
      }
      SetPicker(
        "Time zone", selection: $job.timezone,
        options: ScheduledJob.timezoneChoices(current: job.timezone).map { ($0, $0.isEmpty ? "Computer’s time zone" : $0) })
      SetToggle("Paused", isOn: Binding(get: { !job.isEnabled }, set: { job.isEnabled = !$0 }))
    } header: {
      CardTitle("When")
    } footer: {
      FootNote(ScheduleWords.startingWords(ScheduleDescription.describe(job.schedule)))
    }
  }

  var limits: some View {
    Section {
      if !wakesChat {
        SetPicker(
          ScheduleWords.limitTitle, selection: $job.mostRuns, options: ScheduledJob.mostRunsChoices(current: job.storedMostRuns))
      }
      SetToggle(ScheduleWords.loadTitle, isOn: $job.respectsSystemLoad)
    } header: {
      CardTitle("Limits")
    } footer: {
      FootNote(
        wakesChat
          ? ScheduleWords.loadHelp
          : "Counts only runs that are still working. Runs wait to start while the computer is short of processor or memory.")
    }
  }

  /// The choices, led by "Choose…" until there is one.
  func choose(_ current: String, _ options: [(value: String, label: String)]) -> [(value: String, label: String)] {
    current.isEmpty ? [("", "Choose…")] + options : options
  }

  func readChats() async {
    (chats, chatsError) = (nil, nil)
    guard wakesChat, !job.machineID.isEmpty, !job.repoID.isEmpty else { return }
    do {
      let found = try await model.router.current.wakeableChats(machineID: job.machineID, repoID: job.repoID)
      guard !Task.isCancelled else { return }
      chats = found
    } catch is CancellationError {
    } catch {
      (chats, chatsError) = ([], error.localizedDescription)
    }
  }

  func save() {
    var draft = job
    if !wakesChat { draft.targetChatID = "" }
    (draft.name, draft.schedule, draft.prompt) = (trim(draft.name), trim(draft.schedule), trim(draft.prompt))
    let ready = draft
    write { _ = try await $0.saveJob(ready) }
  }

  func write(_ body: @escaping (any BossBackend) async throws -> Void) {
    isWorking = true
    error = nil
    Task {
      do {
        try await body(model.router.current)
        saved()
        dismiss()
      } catch {
        self.error = error.localizedDescription
      }
      isWorking = false
    }
  }
}
