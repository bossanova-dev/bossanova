import BossClient
import BossCore
import Foundation

/// What a machine's encryption setting offers here: the machine itself may turn it off, everyone
/// else may only turn it on.
public struct MachineEncryptionState: Equatable, Sendable {
  public struct Confirmation: Equatable, Sendable {
    public let title: String
    public let message: String
    public let confirmLabel: String
    public let isDestructive: Bool
    public let targetValue: Bool
  }

  public enum Control: Equatable, Sendable {
    case toggle(isOn: Bool)
    case turnOnButton(label: String)
    case readOnly(text: String)
  }

  public enum ToggleAction: Equatable, Sendable {
    case apply(Bool)
    case confirm(Confirmation)
  }

  public let control: Control
  public let description: String?
  public let confirmation: Confirmation?

  public static let localOffConfirmationMessage =
    "Cloud browsers and apps without keys can then read and type into this Mac's terminals."
  public static let cloudOnDescription = "Turn it off on that computer (TUI, CLI or local MCP)"
  public static let cloudTurnOnButtonLabel = "Turn on…"
  public static let cloudConfirmActionLabel = "Require encryption"
  public static let cloudConfirmMessage =
    "Browsers and apps that haven't been verified lose access to this machine's sessions, terminals and transcripts. You can't turn this off from the web; only someone at the machine can."

  public static func resolve(
    capabilities: BackendCapabilities,
    isEncryptionRequired: Bool?,
    machineName: String
  ) -> Self? {
    guard let isOn = isEncryptionRequired else { return nil }
    if capabilities.contains(.localSurface) {
      let offConfirm = Confirmation(
        title: "Turn off encryption on this Mac?",
        message: localOffConfirmationMessage,
        confirmLabel: "Turn off",
        isDestructive: true,
        targetValue: false
      )
      return Self(control: .toggle(isOn: isOn), description: nil, confirmation: offConfirm)
    }
    if isOn {
      return Self(control: .readOnly(text: "On"), description: cloudOnDescription, confirmation: nil)
    }
    let onConfirm = Confirmation(
      title: "Require encryption on \(machineName)?",
      message: cloudConfirmMessage,
      confirmLabel: cloudConfirmActionLabel,
      isDestructive: false,
      targetValue: true
    )
    return Self(
      control: .turnOnButton(label: cloudTurnOnButtonLabel),
      description: nil,
      confirmation: onConfirm
    )
  }

  public func toggleAction(requestedOn: Bool) -> ToggleAction {
    if !requestedOn, let confirmation {
      return .confirm(confirmation)
    }
    return .apply(requestedOn)
  }

  public static func applyResponse(
    requestedOn: Bool,
    returned: MachineSettings,
    machineName: String,
    settings: inout MachineSettings,
    saved: inout MachineSettings?
  ) -> String? {
    settings.isEncryptionRequired = returned.isEncryptionRequired
    saved?.isEncryptionRequired = returned.isEncryptionRequired
    if requestedOn && returned.isEncryptionRequired == false {
      return olderDaemonMessage(machineName: machineName)
    }
    return nil
  }

  public static func olderDaemonMessage(machineName: String) -> String {
    "\(machineName) runs a Boss version that can't turn on encryption from the web. Update Boss on that machine."
  }

  public static func errorMessage(for error: Error) -> String {
    if let backendError = error as? BackendError, backendError == .deviceNotVerified {
      return BackendError.deviceNotVerified.message
    }
    return error.localizedDescription
  }
}
