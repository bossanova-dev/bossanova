import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// Scheduled jobs on every machine: their schedule, last and next run, Pause or Resume, and
/// Run now.
struct SchedulerPage: View {
  let model: AppModel
  @SharedReader(.scheduledJobs) var jobs
  @Dependency(\.date.now) var now
  @State var editing: Editing?

  enum Editing: Identifiable {
    case new
    case job(ScheduledJob)
    var id: String {
      switch self {
      case .new: "new"
      case .job(let j): j.id
      }
    }
  }

  var body: some View {
    Form {
      Section {
        if jobs.isEmpty {
          Text($jobs.loadError?.localizedDescription ?? "No scheduled jobs yet.")
            .foregroundStyle(Palette.secondary)
        }
        ForEach(jobs) { job in
          HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: 3) {
              HStack(spacing: 6) {
                Text(job.name).fontWeight(.medium)
                if !job.isEnabled {
                  Text("PAUSED").font(Typography.pill).foregroundStyle(Palette.secondary)
                }
                if job.isProjectFile {
                  Text("PROJECT FILE").font(Typography.pill).foregroundStyle(Palette.secondary)
                    .help("Defined by the repository’s .boss-project.json")
                }
              }
              Text("\(job.schedule)\(job.timezone.isEmpty ? "" : " · \(job.timezone)") · \(job.machineName)")
                .font(Typography.mono)
                .foregroundStyle(Palette.secondary)
              Text(runLine(job)).font(Typography.rowSecondary).foregroundStyle(job.lastRun == .failed ? Color.bossDanger : Palette.secondary)
            }
            Spacer()
            Button(job.isEnabled ? "Pause" : "Resume") {
              let backend = model.router.current
              Task {
                do {
                  try await backend.setJobEnabled(job, !job.isEnabled)
                } catch {
                  model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
                }
                try? await $jobs.load()
              }
            }
            Button("Run now") {
              let backend = model.router.current
              Task {
                do {
                  let skipped = try await backend.runJobNow(job)
                  model.banner = AppModel.Banner(text: skipped.map { "Skipped: \($0)" } ?? "Started \(job.name)", isError: skipped != nil)
                } catch {
                  model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
                }
                try? await $jobs.load()
              }
            }
            Button(job.isProjectFile ? "View" : "Edit…") { editing = .job(job) }
          }
          .padding(.vertical, 2)
        }
      } header: {
        HStack {
          Text("Scheduled jobs")
          Spacer()
          Button("New Job…") { editing = .new }.linkButton()
        }
      }
    }
    .tokenForm()
    .navigationTitle("Scheduler")
    .tokenSheet(item: $editing) { e in
      JobEditor(model: model, job: { if case .job(let j) = e { j } else { nil } }()) {
        Task { try? await $jobs.load() }
      }
    }
  }

  func runLine(_ job: ScheduledJob) -> String {
    var parts: [String] = []
    switch job.lastRun {
    case .running: parts.append("Running now")
    case .gating: parts.append("Checking its gate")
    case .failed: parts.append("Last run failed \(RelativeTime.since(job.lastRunAt, now: now)) ago")
    case .gated: parts.append("Last run skipped by its gate \(RelativeTime.since(job.lastRunAt, now: now)) ago")
    case .idle where job.lastRunAt != nil: parts.append("Last ran \(RelativeTime.since(job.lastRunAt, now: now)) ago")
    default: parts.append("Not run yet")
    }
    if job.isEnabled, let next = job.nextRunAt, next > now {
      parts.append("next in \(RelativeTime.since(now, now: next))")
    }
    return parts.joined(separator: " · ")
  }
}
