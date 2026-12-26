import BossCore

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
}
