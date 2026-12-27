import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// Security & access → Viewer devices, from this Mac's side of the web's pairing: whether a browser
/// can ask this Mac, the browsers waiting for its approval, and those it approved.
/// Every approval and revocation goes to this Mac's own bossd (`AppModel.thisMachine`); the
/// account only adds when each browser was paired and lets Remove delete its registration.
struct ViewerDevicesSection: View {
  let model: AppModel
  /// Where a browser is set up, on the web.
  let pairURL: URL
  @Dependency(\.backend) var router
  @Dependency(\.date.now) var now
  @State var status: ViewerDeviceStatus?
  @State var statusError: String?
  @State var list: ViewerDeviceList?
  @State var error: String?
  @State var approving: LocalViewerDevice?
  @State var removing: ViewerDeviceRow?
  @State var fingerprint: String?

  var body: some View {
    SettingsSection("Viewer devices") {
      SettingsRow("This Mac", description: thisMacNote) {
        if let status {
          StatusDot(text: status.isAvailable ? "Ready" : "Unavailable", intent: status.isAvailable ? .success : .muted)
        }
        Button { NSWorkspace.shared.open(pairURL) } label: {
          Text("Open")
          Image(web: .ext, size: Scale.iconMd)
        }
        .ghostButton()
        .help("Set up a browser on the web")
      }
      if let fingerprint {
        SettingsRow("This Mac’s fingerprint", description: "Compare it when another device asks you to confirm this Mac.") {
          Text(fingerprint)
            .font(.system(size: Scale.fsMini, design: .monospaced))
            .foregroundStyle(Palette.secondary)
            .textSelection(.enabled)
        }
      }
      if let error { SettingsEmptyRow(note: error) }
      ForEach(list?.pending ?? []) { row in
        SettingsRow(row.title, description: pendingNote(row)) {
          Button("Approve…") { approving = row.device }
            .pillButton(.accent, small: true)
            .accessibilityLabel("Approve \(row.title)")
          removeButton(row)
        }
      }
      ForEach(list?.approved ?? []) { row in
        SettingsRow(row.title, description: row.device.approvedAt.map { "Approved \(SettingsDate.monthDay($0, now: now))" } ?? "Approved") {
          StatusDot(text: "Approved", intent: .success)
          removeButton(row)
        }
      }
    }
    .task {
      while !Task.isCancelled {
        await reload()
        try? await Task.sleep(for: .seconds(10))
      }
    }
    .tokenSheet(item: $approving) { device in
      ApproveViewerView(device: device, machine: model.thisMachine) { Task { await reload() } }
    }
    .confirmationDialog(
      "Remove \(removing?.title ?? "")?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
      presenting: removing
    ) { row in
      Button("Remove device", role: .destructive) { remove(row) }
    } message: { row in
      Text("It can no longer open encrypted terminals here. Run boss viewer revoke \(row.id) on your other machines as well.")
    }
  }

  @ViewBuilder func removeButton(_ row: ViewerDeviceRow) -> some View {
    if row.canRemove {
      Button("Remove", role: .destructive) { removing = row }
        .pillButton(.danger, small: true)
        .accessibilityLabel("Remove \(row.title)")
    }
  }

  /// Whether a browser asked this Mac yet, or why none can.
  var thisMacNote: String {
    if let statusError { return statusError }
    guard let status else { return "Loading…" }
    guard status.isAvailable else {
      return "Browsers can’t ask this Mac for approval until it is signed in to Bossanova Cloud."
    }
    if list?.isEmpty ?? true {
      return "No browser has asked for approval yet. Set one up on the web and it shows here."
    }
    return "Browsers you approve here can open this Mac’s encrypted terminals."
  }

  func pendingNote(_ row: ViewerDeviceRow) -> String {
    let waiting = "Waiting for approval on this Mac"
    guard let paired = row.pairedAt else { return waiting }
    return "Paired \(SettingsDate.monthDay(paired, now: now)) · \(waiting)"
  }

  func reload() async {
    let machine = model.thisMachine
    fingerprint = (try? await machine.ownFingerprint()) ?? fingerprint
    do {
      status = try await machine.viewerDeviceStatus()
      statusError = nil
    } catch {
      statusError = error.localizedDescription
    }
    do {
      list = try await ViewerDeviceActions.list(on: machine, account: router.current)
      error = nil
    } catch {
      // A daemon that cannot approve already says why on the This Mac row.
      list = nil
      self.error = status?.isAvailable == true ? "Browsers could not be read. \(error.localizedDescription)" : nil
    }
  }

  func remove(_ row: ViewerDeviceRow) {
    Task {
      do {
        try await ViewerDeviceActions.remove(row, on: model.thisMachine, account: router.current)
        await reload()
      } catch {
        self.error = error.localizedDescription
      }
    }
  }
}

/// Approving a browser: the person types the fingerprint the browser shows on its own screen, and
/// bossd approves it only when that is the fingerprint of the request it read itself. Nothing here
/// shows the expected fingerprint, so it cannot be copied from this sheet.
struct ApproveViewerView: View {
  let device: LocalViewerDevice
  let machine: any ViewerApprovals
  let approved: () -> Void
  @Environment(\.dismiss) var dismiss
  @Environment(\.settingsPageTop) var top
  @State var typed = ""
  @State var isWorking = false
  @State var error: String?

  init(device: LocalViewerDevice, machine: any ViewerApprovals, typed: String = "", error: String? = nil, approved: @escaping () -> Void) {
    self.device = device
    self.machine = machine
    self.approved = approved
    _typed = State(initialValue: typed)
    _error = State(initialValue: error)
  }

  var title: String { device.label.isEmpty ? "Unnamed browser" : device.label }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp16) {
      SettingsSection("Approve \(title)", note: "Approve only a browser you set up yourself") {
        SettingsRow("Fingerprint", description: "As this browser shows it under Settings › Security & access › Viewer devices") {
          TextField("Fingerprint", text: $typed, prompt: Text("XXXX-XXXX-XXXX-XXXX"))
            .labelsHidden()
            .accessibilityLabel("Fingerprint")
            .font(.system(size: Scale.fsSmall, design: .monospaced))
            .settingsField(isInvalid: error != nil)
            .onSubmit { if canApprove { approve() } }
            .onChange(of: typed) { old, new in
              let grouped = ViewerFingerprint.grouped(new)
              if grouped != new { typed = grouped }
              if ViewerFingerprint.normalized(old) != ViewerFingerprint.normalized(new) { error = nil }
            }
        }
      }
      SettingsFormButtons(error: error) {
        Button("Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
        Button("Approve", action: approve)
          .pillButton(.accent)
          .keyboardShortcut(.defaultAction)
          .disabled(!canApprove)
      }
    }
    // The settings page's column, as the other settings sheets.
    .padding(.horizontal, Scale.sp24)
    .padding(.top, top)
    .padding(.bottom, Scale.sp24)
    .frame(width: SettingsMetrics.column + 2 * Scale.sp24)
    .background(Palette.content)
  }

  var canApprove: Bool { !isWorking && ViewerFingerprint.isComplete(typed) }

  func approve() {
    isWorking = true
    error = nil
    Task {
      do {
        try await ViewerDeviceActions.approve(device, typed: typed, on: machine)
        approved()
        dismiss()
      } catch {
        self.error = error.localizedDescription
      }
      isWorking = false
    }
  }
}
