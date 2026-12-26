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

  init(model: AppModel, job: ScheduledJob?, saved: @escaping () -> Void) {
    self.model = model
    self.saved = saved
    isNew = job?.id.isEmpty ?? true
    _job = State(initialValue: job ?? ScheduledJob(id: "", name: "", schedule: "0 9 * * 1-5"))
    _wakesChat = State(initialValue: job?.targetChatID.isEmpty == false)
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
    SheetFrame(title: isNew ? "New schedule" : job.name) {
      if model.capabilities.contains(.machineContent) { form } else { NotVerifiedNote(model: model) }
    }
  }

  var form: some View {
    Form {
      Group {
        if !job.disabledReason.isEmpty { note(ScheduleWords.pausedBecause(job.disabledReason)) }
        if readOnly {
          note("This schedule comes from the repository’s .boss-project.json. Change it there; the daemon picks it up on its next sync.")
        }
        whatRuns.disabled(readOnly)
        when.disabled(readOnly)
        if let error { Text(error).font(Face.small).foregroundStyle(Token.red) }
        if !isNew, !readOnly { Button("Delete schedule…", role: .destructive) { isDeleteShown = true }.foregroundStyle(Token.red) }
      }
      .listRowBackground(Palette.card)
    }
    .font(Face.body)
    .tokenForm()
    .toolbar {
      if !readOnly {
        ToolbarItem(placement: .confirmationAction) {
          Button(isNew ? "Add" : "Save", action: save).disabled(!canSave).buttonStyle(.glassProminent).tint(Token.accent)
        }
      }
    }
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

  func note(_ text: String) -> some View { Text(text).font(Face.small).foregroundStyle(Palette.secondary) }

  var whatRuns: some View {
    Section {
      TextField("Name", text: $job.name, prompt: Text("nightly-report")).accessibilityLabel("Name").autocorrectionDisabled().textInputAutocapitalization(.never)
      if isNew {
        Picker("Machine", selection: $job.machineID) {
          if job.machineID.isEmpty { Text("Choose…").tag("") }
          ForEach(online) { Text($0.hostname).tag($0.id) }
        }
        Picker("Repository", selection: $job.repoID) {
          if job.repoID.isEmpty { Text("Choose…").tag("") }
          ForEach(machineRepos, id: \.id) { Text($0.name).tag($0.id) }
        }
        .disabled(job.machineID.isEmpty)
      } else {
        LabeledContent("Machine", value: job.machineName)
      }
      Picker(ScheduleWords.runModeTitle, selection: $wakesChat) {
        Text(ScheduleWords.startSession).tag(false)
        Text(ScheduleWords.wakeChat).tag(true)
      }
      if wakesChat {
        Picker(ScheduleWords.chatTitle, selection: $job.targetChatID) {
          ForEach(chatOptions, id: \.value) { Text($0.label).tag($0.value) }
        }
      }
      TextField("Prompt", text: $job.prompt, prompt: Text("/boss-plan, or what the agent should do"), axis: .vertical).accessibilityLabel("Prompt").lineLimit(3...10)
    } header: {
      Text("What runs")
    } footer: {
      if wakesChat { FootNote(chatsError ?? ScheduleWords.chatHelp) }
    }
  }

  var when: some View {
    Section {
      HStack {
        TextField("Schedule", text: $job.schedule, prompt: Text("0 9 * * 1-5")).accessibilityLabel("Schedule").font(Face.mono).autocorrectionDisabled()
          .keyboardType(.numbersAndPunctuation)
        Menu("Presets") { ForEach(ScheduledJob.presets, id: \.schedule) { p in Button(p.label) { job.schedule = p.schedule } } }
      }
      Picker("Timezone", selection: $job.timezone) {
        ForEach(ScheduledJob.timezoneChoices(current: job.timezone), id: \.self) { Text($0.isEmpty ? "Daemon’s time zone" : $0).tag($0) }
      }
      Toggle("Paused", isOn: Binding(get: { !job.isEnabled }, set: { job.isEnabled = !$0 })).tint(Token.accent)
    } header: {
      Text("When")
    } footer: {
      FootNote(ScheduleWords.startingWords(ScheduleDescription.describe(job.schedule)))
    }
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
