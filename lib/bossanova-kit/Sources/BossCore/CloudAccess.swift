/// What the cloud may do on a computer. Only that computer changes it; the words are the terminal
/// app's (lib/bossalib/kit/config/cloud_control_labels.go).
public enum CloudAccess: String, Sendable, CaseIterable {
  case full
  case viewOnly = "read-only"
  case statusOnly = "private"

  public var label: String {
    switch self {
    case .full: "Full access"
    case .viewOnly: "View only"
    case .statusOnly: "Status only"
    }
  }

  public var consequence: String {
    switch self {
    case .full: "Start sessions, type into terminals and run schedules from your other devices"
    case .viewOnly: "Watch sessions and terminals from your other devices; change nothing"
    case .statusOnly: "Your other devices see session names and status only"
    }
  }

  /// Asked before it is allowed (config.FullCloudControlWarning).
  public static let fullWarning =
    "Anyone who can sign in as you can then drive agents on this Mac, and they run commands as you."
}

/// Reads and changes what the cloud may do on this Mac. It never goes through bossd's API: that
/// one is not allowed to carry it (docs/security/cloud-control.md, decision 4).
public protocol CloudAccessSetting: Sendable {
  func read() async throws -> CloudAccess
  func set(_ access: CloudAccess) async throws
}
