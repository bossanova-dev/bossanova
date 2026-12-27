import AppKit
import BossClient
import BossCrypto
import Foundation
import Sharing
import SwiftUI

struct CloudDeviceEnrolSection: View {
  struct Identity: Hashable {
    var environment: String
    var accountScope: String
    var deviceID: String?
    var registryID: String?

    @MainActor
    init(account: AccountModel, cloud: CloudBackend) {
      self.environment = (account.environment ?? .production).name
      self.accountScope = account.accountScope ?? ""
      self.deviceID = cloud.contentGate.enrolment?.deviceID
      self.registryID = cloud.contentGate.enrolment?.registryID
    }
  }

  let model: AppModel
  let account: AccountModel
  let cloud: CloudBackend
  /// Opens the sheet that confirms a computer. The page that enrols a Mac has none and lists no
  /// computers, as a Mac that is not enrolled trusts nobody yet.
  var compare: ((DeviceList.Device) -> Void)?
  @State private var enrol: DeviceEnrolModel?

  private var placeholderPhase: DeviceEnrolModel.Phase {
    account.enrolment.map(DeviceEnrolModel.Phase.enrolled) ?? .idle
  }

  var body: some View {
    Group {
      if account.isRosterUpgradeRequired, enrol?.phase != .upgradeRequired {
        SettingsSection("Upgrade Bossanova") {
          SettingsRow(
            DeviceEnrolModel.upgradeTitle,
            description: DeviceEnrolModel.upgradeMessage
          ) {
            StatusDot(text: "Update needed", intent: .warning)
          }
        }
      }
      if let pending = account.pendingReset {
        RosterResetNoticeSection(pending: pending, error: account.error) {
          account.trustPendingReset()
        }
      }
      if let enrol {
        DeviceEnrolSection(enrol: enrol)
      } else {
        DeviceEnrolSection(enrol: DeviceEnrolModel.preview(phase: placeholderPhase, fingerprint: nil))
      }
      // A reset or an app too old for the roster has its own notice above.
      if let compare, let devices = account.devices, account.pendingReset == nil, !account.isRosterUpgradeRequired {
        ComputersSection(list: devices, compare: compare)
      }
    }
    .onAppear {
      if enrol == nil {
        enrol = model.deviceEnrolModel(account: account, cloud: cloud)
      }
    }
    .task(id: account.enrolment) {
      let current = enrol ?? model.deviceEnrolModel(account: account, cloud: cloud)
      if enrol == nil {
        enrol = current
      }
      await current.loadFingerprint()
    }
    .onChange(of: account.enrolment) { _, updated in
      enrol?.syncEnrolment(updated)
    }
  }
}

/// The account's computers this Mac cannot vouch for: the person compares each one's fingerprint
/// once, and its terminals, files and review pages open here. A list that could not be checked says
/// why; nothing shows while all are trusted. No click here confirms a computer, since the rows can
/// move under the pointer: `compare` opens the sheet that does.
struct ComputersSection: View {
  let list: DeviceList
  let compare: (DeviceList.Device) -> Void
  @SharedReader(.machines) private var machines
  @State private var error: String?

  var body: some View {
    let waiting = list.toCompare
    Group {
      if let why = list.error {
        SettingsSection("Computers") {
          SettingsRow("Your computers weren’t checked", description: why) {
            Button("Try again") { Task { await list.reload() } }.pillButton(small: true)
          }
        }
      } else if !waiting.isEmpty {
        SettingsSection("Confirm these computers", note: "Once each, to open their terminals, files and review pages here") {
          ForEach(waiting) { d in
            if d.trust == .changed {
              ComparisonRow(
                device: d, cloudName: d.cloudName(machines),
                note: "This Mac confirmed a different key for this computer. Check the computer, then compare the new key."
              ) {
                Button("Forget old key") { act { try await list.forget(d) } }.pillButton(small: true)
              }
            } else {
              ComparisonRow(device: d, cloudName: d.cloudName(machines)) {
                Button("Confirm…") { compare(d) }.pillButton(.accent, small: true)
                  .disabled(d.fingerprint.isEmpty)
                  .accessibilityLabel("Confirm fingerprint \(d.fingerprint)")
              }
            }
          }
          if let error { SettingsRow("That didn’t work", description: error) { EmptyView() } }
        }
      }
    }
    .task { await list.reload() }
  }

  func act(_ work: @escaping () async throws -> Void) {
    error = nil
    Task { do { try await work() } catch { self.error = error.localizedDescription } }
  }
}

/// A computer to compare, headed by the fingerprint of the key that would be kept. The cloud's name
/// for it has one line under that, cut to size, so no name moves the fingerprint or the button.
private struct ComparisonRow<Control: View>: View {
  let device: DeviceList.Device
  let cloudName: String
  var note: String?
  @ViewBuilder let control: Control

  var body: some View {
    HStack(spacing: Scale.sp12) {
      VStack(alignment: .leading, spacing: Scale.sp3) {
        FingerprintHeading(device: device, cloudName: cloudName)
        if let note { Text(note).fixedSize(horizontal: false, vertical: true) }
      }
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.cardSecondary)
      .frame(maxWidth: .infinity, alignment: .leading)
      control
    }
    .padding(.vertical, Scale.sp16)
    .frame(minHeight: SettingsMetrics.rowHeight)
  }
}

/// The fingerprint a person compares over the one line of what the cloud calls the computer.
private struct FingerprintHeading: View {
  let device: DeviceList.Device
  let cloudName: String
  var size = Scale.fsLarge

  var body: some View {
    Text(device.fingerprint)
      .font(.system(size: size, weight: .semibold, design: .monospaced))
      .foregroundStyle(Palette.title)
      .fixedSize()
      .accessibilityLabel("Fingerprint \(device.fingerprint)")
    Text("\(cloudName).").lineLimit(1).clipped()
  }
}

/// The one place on the Mac a person confirms a computer. It stays with the fingerprint it was
/// opened for: the list behind it can change at any time, and a fingerprint the list no longer has
/// cannot be confirmed.
struct ConfirmComputerView: View {
  let device: DeviceList.Device
  /// Nil once the person signed out in another window, when nothing is left to confirm.
  let list: DeviceList?
  /// Longer than a double click, whose second half must not choose what the first one opened.
  var settling: Duration = max(.milliseconds(600), .seconds(NSEvent.doubleClickInterval))
  @SharedReader(.machines) private var machines
  @Environment(\.dismiss) private var dismiss
  @Environment(\.settingsPageTop) private var top
  @State private var isSettled = false
  @State private var isWorking = false
  @State private var error: String?

  var body: some View {
    let isListed = list?.listed(device) != nil
    VStack(alignment: .leading, spacing: Scale.sp16) {
      SettingsSection("Confirm a computer") {
        VStack(alignment: .leading, spacing: Scale.sp4) {
          FingerprintHeading(device: device, cloudName: device.cloudName(machines), size: Scale.fsTitle2)
        }
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.cardSecondary)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, Scale.sp16)
        if isListed {
          SettingsCommandRow(title: "Compare it on the computer", description: DeviceList.comparison, command: DeviceList.comparisonCommand)
        }
      }
      SettingsFormButtons(error: isListed ? error : DeviceList.unlisted) {
        Button(isListed ? "It doesn’t match" : "Close") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
        if isListed {
          Button("It matches", action: confirm)
            .pillButton(.accent)
            .disabled(!isSettled || isWorking)
        }
      }
    }
    // The settings page's column, as the other settings sheets.
    .padding(.horizontal, Scale.sp24)
    .padding(.top, top)
    .padding(.bottom, Scale.sp24)
    .frame(width: SettingsMetrics.column + 2 * Scale.sp24)
    .background(Palette.content)
    .task {
      try? await Task.sleep(for: settling)
      isSettled = !Task.isCancelled
    }
  }

  func confirm() {
    isWorking = true
    error = nil
    Task {
      do {
        try await list?.confirm(device)
        dismiss()
      } catch { self.error = error.localizedDescription }
      isWorking = false
    }
  }
}

public struct DeviceEnrolSection: View {
  let enrol: DeviceEnrolModel

  public init(enrol: DeviceEnrolModel) {
    self.enrol = enrol
  }

  private var headerNote: String? {
    enrol.fingerprint.map { "Fingerprint \($0)" }
  }

  public var body: some View {
    SettingsSection("Enrol this Mac", note: headerNote) {
      switch enrol.phase {
      case .idle:
        SettingsRow(
          "Enrol this Mac",
          description: "Approve this Mac from another device so it can open chats, terminals and transcripts on cloud machines."
        ) {
          Button("Enrol this Mac…") { enrol.start() }
            .pillButton(.accent, small: true)
        }

      case .starting:
        SettingsRow(
          "Preparing this Mac…",
          description: "Creating a join request with this Mac’s device keys."
        ) {
          SpinningIcon(name: .spin, size: Scale.iconLg, color: Palette.secondary)
            .accessibilityHidden(true)
        }

      case .approvingLocally:
        SettingsRow(
          "Approving this Mac…",
          description: "Bossanova on this Mac is approving it. No code to compare."
        ) {
          SpinningIcon(name: .spin, size: Scale.iconLg, color: Palette.secondary)
            .accessibilityHidden(true)
        }

      case .waiting(let requestID, let approvalURL):
        SettingsRow(
          "Waiting for approval",
          description: enrol.waitingNote
        ) {
          StatusDot(
            text: "Expires in \(enrol.countdownText)",
            intent: enrol.isExpiryLow ? .warning : .muted
          )
        }
        SettingsCommandRow(
          title: "On a computer that runs Bossanova",
          description: "Open a terminal on a computer that runs Bossanova and run this command.",
          command: "boss devices approve \(requestID)"
        )
        SettingsStackRow {
          SettingsRowText(
            title: { Text("With a phone or browser you already approved") },
            description: "Scan the code with its camera, or open the link in that browser."
          )
          HStack(alignment: .center, spacing: Scale.sp16) {
            JoinQRCode(text: approvalURL.absoluteString, size: 164)
            CopyButton(text: approvalURL.absoluteString, label: "Copy link")
          }
          .padding(.top, Scale.sp4)
        }

      case .comparing(_, _, let code, let confirmedMatches):
        SettingsRow(
          "Check the code on your other device",
          description: "Approve it there only if it shows the same six digits."
        ) {
          StatusDot(
            text: "Expires in \(enrol.countdownText)",
            intent: enrol.isExpiryLow ? .warning : .muted
          )
        }
        SettingsStackRow {
          Text(DeviceEnrolModel.formattedCode(code))
            .font(.system(size: Scale.fsTitle1, weight: .semibold, design: .monospaced))
            .foregroundStyle(Palette.title)
            .tracking(2)
            .textSelection(.enabled)
            .padding(.horizontal, Scale.sp14)
            .padding(.vertical, Scale.sp8)
            .background(RoundedRectangle(cornerRadius: Scale.rMd).fill(Token.codeBg))
            .overlay(RoundedRectangle(cornerRadius: Scale.rMd).strokeBorder(Token.codeRing, lineWidth: Scale.strokeHair))
            .accessibilityLabel("Comparison code \(DeviceEnrolModel.formattedCode(code))")

          if confirmedMatches {
            HStack(spacing: Scale.sp8) {
              StatusDot(text: "Confirmed", intent: .success)
              Text("Waiting for approval on the other device…")
                .font(.system(size: Scale.fsMini))
                .foregroundStyle(Palette.cardSecondary)
            }
            .padding(.top, Scale.sp4)
          } else {
            HStack(spacing: Scale.sp12) {
              Text("Does the other device show these six digits?")
                .font(.system(size: Scale.fsSmall))
                .foregroundStyle(Palette.cardBody)
                .frame(maxWidth: .infinity, alignment: .leading)
              Button("Doesn't match") { enrol.confirmMismatch() }
                .pillButton(small: true)
              Button("Matches") { enrol.confirmMatches() }
                .pillButton(.accent, small: true)
            }
            .padding(.top, Scale.sp4)
          }
        }

      case .enrolled(let enrolment):
        SettingsRow(
          "This Mac is enrolled",
          description: enrol.fingerprint.map { "Fingerprint \($0)" } ?? "Device \(enrolment.deviceID)"
        ) {
          StatusDot(text: "Enrolled", intent: .success)
        }

      case .mismatch:
        SettingsRow(
          "The codes didn’t match",
          description: DeviceEnrolModel.mismatchMessage
        ) {
          Button("Start again") { enrol.startAgain() }
            .pillButton(.accent, small: true)
        }

      case .expired:
        SettingsRow(
          "This request expired",
          description: "Requests last 10 minutes. Start a new one and run the new command it shows."
        ) {
          Button("Start again") { enrol.startAgain() }
            .pillButton(.accent, small: true)
        }

      case .upgradeRequired:
        SettingsRow(
          DeviceEnrolModel.upgradeTitle,
          description: DeviceEnrolModel.upgradeMessage
        ) {
          Button("Start again") { enrol.startAgain() }
            .pillButton(.accent, small: true)
        }

      case .securityError:
        SettingsRow(
          "Verification failed",
          description: "This request was canceled to keep your sessions safe. Start again, and approve it only from a device you trust."
        ) {
          Button("Start again") { enrol.startAgain() }
            .pillButton(.accent, small: true)
        }

      case .networkError(let detail):
        SettingsRow(
          "Something went wrong",
          description: detail.isEmpty ? "The request could not be completed. Check your connection, then start again." : detail
        ) {
          Button("Start again") { enrol.startAgain() }
            .pillButton(.accent, small: true)
        }
      }
    }
    .task(id: enrol.isPollingActive) {
      guard enrol.isPollingActive, !enrol.drivesOwnPolling else { return }
      await enrol.pollWhileVisible()
    }
    .onDisappear {
      if !enrol.drivesOwnPolling { enrol.cancelPendingTasks() }
    }
  }
}

/// Tells a Mac whose pinned roster is below a reset what happened, and lets the person trust it
/// once they compared the new device's fingerprint. Until then this Mac opens no encrypted content.
public struct RosterResetNoticeSection: View {
  let pending: PendingRosterReset
  let error: String?
  let trust: () -> Void

  public init(pending: PendingRosterReset, error: String? = nil, trust: @escaping () -> Void) {
    self.pending = pending
    self.error = error
    self.trust = trust
  }

  public static func title(_ pending: PendingRosterReset) -> String { pending.noticeTitle }

  public static func description(_ pending: PendingRosterReset) -> String { pending.noticeDescription }

  public var body: some View {
    SettingsSection("Device reset") {
      SettingsRow(Self.title(pending), description: Self.description(pending)) {
        Button("Trust this reset", action: trust)
          .pillButton(.accent, small: true)
      }
      if let error {
        SettingsRow("Couldn’t trust the reset", description: error) {
          StatusDot(text: "Failed", intent: .warning)
        }
      }
    }
  }
}
