import BossClient
import BossCore
import Sharing
import SwiftUI

/// The orchestrator's schedule in the Details panel, as the web's SessionSchedule: one row for a
/// job that wakes one of the session's chats, its words opening the editor, with Run now and
/// Pause or Resume; or, when none does, a row that starts a new one with the chat chosen.
struct InspectorSchedule: View {
  let session: Session
  let model: AppModel
  @SharedReader var chats: ChatList
  @SharedReader(.scheduledJobs) var jobs
  @State var editing: ScheduledJob?

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  var wakeable: [WakeableChat] { WakeableChat.list(chats.chats, in: session) }

  var body: some View {
    let found = wakeable
    let waking = jobs.filter { WakeableChat.isWoken(found, of: session, by: $0) }
    let offered = waking.isEmpty && !$jobs.isLoading && $jobs.loadError == nil ? WakeableChat.preferred(found) : nil
    Group {
      if !waking.isEmpty || offered != nil {
        DetailsGroup(title: "Schedule") {
          ForEach(waking) { job in row(job) }
          if let offered { newScheduleRow(offered) }
        }
      }
    }
    .tokenSheet(item: $editing) { job in
      JobEditor(model: model, job: job) { reload() }
    }
  }

  func row(_ job: ScheduledJob) -> some View {
    let when = ScheduleDescription.describe(job.schedule, timezone: job.timezone)
    let words = job.isEnabled ? when : "Paused, \(when)"
    let isStarting = model.startingSchedules.contains(job.id)
    return HStack(spacing: Scale.sp10) {
      Image(web: .clock, size: Scale.iconMd).foregroundStyle(Palette.secondary).accessibilityHidden(true)
      Button { editing = job } label: {
        Text(ScheduleWords.startingWords(words)).fontWeight(.medium).foregroundStyle(Palette.body).lineLimit(1)
      }
      .buttonStyle(.plain)
      .linkCursor()
      .help("\(job.name): \(words)" + (job.disabledReason.isEmpty ? "" : ". \(ScheduleWords.pausedBecause(job.disabledReason))"))
      Spacer(minLength: 0)
      Group {
        Button(isStarting ? "Starting…" : "Run now") { act { await model.runScheduleNow(job) } }.disabled(isStarting)
        Button(job.isEnabled ? "Pause" : "Resume") { act { await model.setScheduleEnabled(job, !job.isEnabled) } }
      }
      .buttonStyle(.plain)
      .foregroundStyle(Palette.secondary)
      .fixedSize()
    }
    .frame(height: Scale.hCtl)
    .padding(.bottom, Scale.sp4)
  }

  func newScheduleRow(_ chat: WakeableChat) -> some View {
    Button {
      editing = ScheduledJob(
        id: "", machineID: session.daemonID, repoID: session.repoID, name: "", schedule: "0 9 * * 1-5",
        targetChatID: chat.id)
    } label: {
      HStack(spacing: Scale.sp10) {
        Image(web: .plus, size: Scale.iconMd)
        Text("New schedule")
      }
      .foregroundStyle(Palette.secondary)
      .frame(maxWidth: .infinity, minHeight: Scale.hCtl, alignment: .leading)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
  }

  func act(_ write: @escaping @MainActor () async -> Void) {
    Task {
      await write()
      reload()
    }
  }

  func reload() {
    Task { try? await $jobs.load() }
  }
}
