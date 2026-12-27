import BossClient
import BossCore
import Foundation

extension AppModel {
  /// Runs a schedule now and says what happened in the banner. One already starting is left to it.
  public func runScheduleNow(_ job: ScheduledJob) async {
    guard startingSchedules.insert(job.id).inserted else { return }
    defer { startingSchedules.remove(job.id) }
    do {
      let skipped = try await router.current.runJobNow(job)
      banner = Banner(text: ScheduleWords.ran(job, skipped: skipped), isError: skipped != nil)
    } catch {
      scheduleFailed(error, failed: ScheduleWords.runFailed, offline: ScheduleWords.runOffline)
    }
  }

  public func setScheduleEnabled(_ job: ScheduledJob, _ enabled: Bool) async {
    do {
      try await router.current.setJobEnabled(job, enabled)
    } catch {
      scheduleFailed(
        error, failed: enabled ? ScheduleWords.resumeFailed : ScheduleWords.pauseFailed,
        offline: enabled ? ScheduleWords.resumeOffline : ScheduleWords.pauseOffline)
    }
  }

  /// A failed run, pause or resume, in words chosen by the error's kind: a refusal says what to
  /// do, so it keeps its own.
  private func scheduleFailed(_ error: any Error, failed: String, offline: String) {
    let text =
      switch (error as? BackendError)?.kind {
      case .refused, .forbidden, .notFound: ScheduleWords.refusal(error.localizedDescription)
      case .offline: offline
      default: failed
      }
    banner = Banner(text: text, isError: true)
  }
}
