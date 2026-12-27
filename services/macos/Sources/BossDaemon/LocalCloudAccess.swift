import BossClient
import BossCore
import Foundation

/// What the cloud may do on this Mac, read and changed with `boss settings`, as someone at the
/// terminal would. The next cloud command follows a change at once; nothing restarts.
public struct LocalCloudAccess: CloudAccessSetting {
  let supervisor: DaemonSupervisor

  public init(supervisor: DaemonSupervisor) { self.supervisor = supervisor }

  public func read() async throws -> CloudAccess {
    guard let access = Self.access(in: try await supervisor.runBoss(["settings"])) else { throw BackendError.updateNeeded }
    return access
  }

  public func set(_ access: CloudAccess) async throws {
    try await supervisor.runBoss(["settings", "--cloud-control", access.rawValue])
  }

  /// The `Cloud control:` line of the settings summary, which names the level as the app does.
  static func access(in summary: String) -> CloudAccess? {
    let line = summary.split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.first { $0.hasPrefix("Cloud control:") }
    guard let value = line?.dropFirst("Cloud control:".count).trimmingCharacters(in: .whitespaces) else { return nil }
    return CloudAccess.allCases.first { value.hasPrefix($0.label) }
  }
}
