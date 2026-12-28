import BossCore
import BossProto

extension BossBackend {
  /// The chats a schedule on this machine and repository can wake: those of its sessions that
  /// are not archived.
  public func wakeableChats(machineID: String, repoID: String) async throws -> [WakeableChat] {
    let live = try await sessions().sessions.filter { $0.daemonID == machineID && $0.repoID == repoID && $0.archivedAt == nil }
    var found: [WakeableChat] = []
    for session in live {
      // The stream is live; its first value is the list as it stands.
      for try await list in chats(sessionID: session.id) {
        found += WakeableChat.list(list.chats, in: session)
        break
      }
    }
    return WakeableChat.sorted(found)
  }
}

extension ScheduledJob {
  /// A server from before chat schedules drops the target, so the job would start a session
  /// on every run.
  public static let targetDropped = BackendError(
    .unsupported, "The server does not support a schedule that wakes a chat yet. The target chat was not set.")

  /// A daemon from before run limits drops them.
  public static let limitsDropped = BackendError(.unsupported, ScheduleWords.limitsDropped)

  public func writeLimits(to req: inout some JobLimitsRequest) {
    req.shouldRespectSystemLoad = respectsSystemLoad
    guard let most = changedMostRuns else { return }
    req.concurrencyPolicy = most == 1 ? .skip : .allowConcurrent
    req.maxConcurrentRunCount = most == 1 ? 0 : Int32(most)
  }

  /// Whether the daemon kept the limits this save sent.
  public func hasLimits(in stored: ScheduledJob) -> Bool {
    respectsSystemLoad == stored.respectsSystemLoad && (changedMostRuns ?? stored.mostRuns) == stored.mostRuns
  }

  /// What to save after a daemon let runs overlap but dropped their limit, or nil when it did not:
  /// back to one run at a time, so a job asked to keep to 3 never runs without a limit.
  public var withoutDroppedLimit: ScheduledJob? {
    guard let most = changedMostRuns, most > 1, storedMostRuns == 1 else { return nil }
    var back = self
    (back.mostRuns, back.storedMostRuns, back.respectsSystemLoad) = (1, most, false)
    return back
  }
}

/// The limit fields every create and update request shares, to the daemon and through the cloud.
public protocol JobLimitsRequest {
  var concurrencyPolicy: Bossanova_V1_CronJobConcurrencyPolicy { get set }
  var maxConcurrentRunCount: Int32 { get set }
  var shouldRespectSystemLoad: Bool { get set }
}

extension Bossanova_V1_CreateCronJobRequest: JobLimitsRequest {}
extension Bossanova_V1_UpdateCronJobRequest: JobLimitsRequest {}
extension Bossanova_V1_ProxyCreateCronJobRequest: JobLimitsRequest {}
extension Bossanova_V1_ProxyUpdateCronJobRequest: JobLimitsRequest {}
