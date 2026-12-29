import BossApp
import BossClient
import BossCore
import BossCrypto
import Dependencies
import Sharing
import SwiftUI

/// Security & access: enrolling this iPhone to read encrypted content, and the person's
/// API tokens.
struct SecurityPage: View {
  let model: AppModel
  @Dependency(\.date.now) var now
  @State private var enrol: DeviceEnrolModel?
  @State private var tokens: [APIToken]?
  @State private var error: String?
  @State private var isNewShown = false
  @State private var created: (name: String, plaintext: String)?
  @State private var revoking: APIToken?

  var body: some View {
    SettingsForm("Security & access") {
      if let account = model.account {
        if account.isRosterUpgradeRequired, enrol?.phase != .upgradeRequired {
          Section { SetRow(DeviceEnrolModel.upgradeTitle, DeviceEnrolModel.upgradeMessage) { StatusDot(text: "Update needed", intent: .warning) } }
        }
        if let pending = account.pendingReset { reset(pending, account) }
        if let enrol { EnrolCard(enrol: enrol, model: model) }
      }
      if let list = model.devices, model.account?.pendingReset == nil { NewDevicesCard(list: list) }
      Section(titled: "API tokens") {
        if let created {
          SecretRow(title: "Your new token \(created.name)", detail: "Copy it now: it is not shown again.", value: created.plaintext, model: model) { self.created = nil }
        }
        ForEach(tokens?.filter { !$0.isRevoked } ?? []) { t in
          SetRow(t.name, t.summary(now: now)) {
            Button("Revoke") { revoking = t }.buttonStyle(.pill).accessibilityLabel("Revoke \(t.name)")
          }
          .swipeActions(allowsFullSwipe: false) { Button { revoking = t } label: { Label(menu: "Revoke…", .x) }.tint(Token.redFill) }
        }
        ListState(error: error, count: tokens?.count { !$0.isRevoked }, loading: "Loading tokens…", empty: "No API tokens yet.", retry: tokens == nil ? { await reload() } : nil)
        RowButton("New token") { isNewShown = true }
      }
    }
    .task { await reload() }
    .task(id: model.account?.enrolment) {
      guard let account = model.account, let cloud = model.router.current as? CloudBackend else { return }
      let current = model.deviceEnrolModel(account: account, cloud: cloud)
      enrol = current
      current.syncEnrolment(account.enrolment)
      await current.loadFingerprint()
    }
    .phoneSheet(isPresented: $isNewShown) {
      NewTokenSheet(model: model) { name, plaintext in
        created = (name, plaintext)
        Task { await reload() }
      }
    }
    .confirmationDialog(
      "Revoke \(revoking?.name ?? "")?", isPresented: Binding(get: { revoking != nil }, set: { if !$0 { revoking = nil } }),
      titleVisibility: .visible, presenting: revoking
    ) { t in
      Button("Revoke token", role: .destructive) {
        model.write {
          try await $0.revokeAPIToken(id: t.id)
          await reload()
        }
      }
    } message: { _ in Text("Anything that uses it stops working at once.") }
  }

  func reset(_ pending: PendingRosterReset, _ account: AccountModel) -> some View {
    Section(titled: "Device reset") {
      RowWords(title: pending.noticeTitle, detail: pending.noticeDescription)
      if let error = account.error { ErrorNote(error) }
      RowButton("Trust this reset") { account.trustPendingReset() }
    }
  }

  func reload() async {
    do {
      tokens = try await model.router.current.apiTokens()
      error = nil
    } catch {
      self.error = "Your tokens could not be read. \(error.localizedDescription)"
    }
  }
}

/// The switch for letting a device in because its owner signed in on it.
struct NewDevicesCard: View {
  let list: DeviceList
  @SharedReader(.machines) private var machines
  @State private var isAsking = false
  @State private var isWorking = false
  @State private var error: String?

  var body: some View {
    Section(titled: "New devices") {
      if let setting = list.newDevices {
        SetToggle(
          NewDevices.title, setting.note(machines), isOn: Binding(get: { setting.letsIn }, set: { $0 ? isAsking = true : change(false) }))
          .disabled(isWorking)
        if let error { ErrorNote(error) }
      } else {
        RowWords(title: NewDevices.title, detail: list.error ?? "Loading…")
      }
    }
    .task { await list.reload() }
    .alert(NewDevices.question, isPresented: $isAsking) {
      Button("Cancel", role: .cancel) {}
      Button("Turn on") { change(true) }
    } message: {
      Text(NewDevices.cost)
    }
  }

  func change(_ letsIn: Bool) {
    (isWorking, error) = (true, nil)
    Task {
      do { try await list.letNewDevicesIn(letsIn) } catch { self.error = NewDevices.failure }
      isWorking = false
    }
  }
}

/// Enrolling this iPhone, step by step: ask, approve it on a device already trusted, compare six
/// digits, done.
struct EnrolCard: View {
  let enrol: DeviceEnrolModel
  let model: AppModel
  @SharedReader(.machines) private var machines

  var body: some View {
    Section {
      switch enrol.phase {
      case .idle:
        step("Approve this iPhone", "Approve it from a device you already use, so it can open chats, terminals and transcripts.")
        Button("Approve this iPhone…") { enrol.start() }.enrolAction()
      case .starting: busy("Preparing this iPhone…", "Creating a join request with this iPhone’s device keys.")
      case .approvingLocally: busy("Approving this iPhone…", "")
      case .lettingIn: busy("Letting this iPhone in…", enrol.lettingInNote(machines))
      case .waiting(_, let approvalURL):
        SetRow("Waiting for approval", enrol.waitingNote) { expiry }
        if enrol.isNoComputerRunning { RowWords(title: DeviceEnrolModel.noComputerTitle, detail: DeviceEnrolModel.noComputerNote) }
        RowWords(title: "On a computer that runs Bossanova", detail: "Open Bossanova there. It asks you to approve this iPhone.")
        VStack(alignment: .leading, spacing: Scale.sp12) {
          RowWords(title: "With a phone or browser you already approved", detail: "Scan the code with its camera, or open the link in that browser.")
          JoinQRCode(text: approvalURL.absoluteString, size: 200).frame(maxWidth: .infinity)
          ShareLink("Share link", item: approvalURL).buttonStyle(.pill).frame(maxWidth: .infinity)
        }
        .padding(.vertical, Scale.sp6)
      case .comparing(_, _, let code):
        SetRow("Check the code on your other device", "Approve it there only if it shows the same six digits.") { expiry }
        Text(DeviceEnrolModel.formattedCode(code))
          .font(.system(.largeTitle, design: .monospaced).weight(.semibold))
          .frame(maxWidth: .infinity)
          .padding(.vertical, Scale.sp10)
          .accessibilityLabel("Comparison code \(DeviceEnrolModel.formattedCode(code))")
        Text("Different digits, or no code there? Decline it there and start again. Someone else may have sent this request.")
          .foregroundStyle(Palette.secondary)
        Button("Start again") { enrol.startAgain() }.buttonStyle(.wide).listRowSeparator(.hidden)
      case .enrolled(let enrolment):
        SetRow("This iPhone is approved", enrol.fingerprint.map { "Fingerprint \($0)" } ?? "Device \(enrolment.deviceID)") {
          StatusDot(text: "Approved", intent: .success)
        }
      case .expired: again("This request expired", "Requests last 10 minutes. Start a new one to try again.")
      case .upgradeRequired: again(DeviceEnrolModel.upgradeTitle, DeviceEnrolModel.upgradeMessage)
      case .securityError:
        again("Verification failed", "This request was canceled to keep your sessions safe. Start again, and approve it only from a device you trust.")
      case .networkError(let detail):
        again("Something went wrong", detail.isEmpty ? "The request could not be completed. Check your connection, then start again." : detail)
      }
    } header: {
      CardTitle("This iPhone")
    }
    .task(id: enrol.isPollingActive) {
      guard enrol.isPollingActive, !enrol.drivesOwnPolling else { return }
      await enrol.pollWhileVisible()
    }
  }

  var expiry: some View { StatusDot(text: enrol.countdownText, intent: enrol.isExpiryLow ? .warning : .muted).accessibilityLabel("Expires in \(enrol.countdownText)") }

  func step(_ title: String, _ detail: String) -> some View { RowWords(title: title, detail: detail) }

  func busy(_ title: String, _ detail: String) -> some View { SetRow(title, detail) { Spinner(size: Scale.fs18) } }

  @ViewBuilder func again(_ title: String, _ detail: String) -> some View {
    step(title, detail)
    Button("Start again") { enrol.startAgain() }.enrolAction()
  }
}

extension View {
  fileprivate func enrolAction() -> some View { buttonStyle(.widePrimary).listRowSeparator(.hidden) }
}

/// A new token: its name, the one organization it reaches, its access and when it expires.
private struct NewTokenSheet: View {
  let model: AppModel
  let created: (String, String) -> Void
  @SharedReader(.organizations) var organizations
  @Environment(\.dismiss) private var dismiss
  @State private var name = ""
  @State private var organizationID = ""
  @State private var access: TokenAccess = .full
  @State private var expiry: TokenExpiry = .days90
  @State private var isWorking = false
  @State private var error: String?

  var org: Organization? { organizations.first { $0.id == organizationID } ?? organizations.first }

  var body: some View {
    SheetFrame(title: "New API token", isUnsaved: !name.isEmpty) {
      TokenForm {
        FieldRow(title: "Name", text: $name, prompt: "ci-deploy")
        SetPicker(
          "Organization", "The only one the token can reach", selection: Binding(get: { org?.id ?? "" }, set: { organizationID = $0 }),
          options: organizations.map { ($0.id, $0.name) })
        SetPicker("Access", selection: $access, options: TokenAccess.allCases.map { ($0, $0.label) })
        SetPicker("Expires", selection: $expiry, options: TokenExpiry.allCases.map { ($0, $0.label) })
        if let error { ErrorNote(error) }
      }
      .toolbar {
        SaveButton(title: "Create", isOff: org == nil || name.trimmingCharacters(in: .whitespaces).isEmpty, isBusy: isWorking, action: create)
      }
    }
  }

  func create() {
    guard let org else { return }
    let trimmed = name.trimmingCharacters(in: .whitespaces)
    isWorking = true
    error = nil
    Task {
      do {
        let backend = model.router.current
        let p = try await backend.permissions()
        let granted = access.grant(TokenAccess.held(all: p.all, effective: p.effective, isOwner: org.isOwner))
        if granted.isEmpty {
          error = "Your permissions could not be read. Try again."
        } else {
          let plaintext = try await backend.createAPIToken(
            name: trimmed, organizationID: org.id, permissions: granted, expiresAt: expiry.date(from: Date()))
          created(trimmed, plaintext)
          dismiss()
        }
      } catch {
        let isFull = (error as? BackendError)?.message.localizedCaseInsensitiveContains("exhausted") == true
        self.error = isFull ? "Revoke an unused token first." : error.localizedDescription
      }
      isWorking = false
    }
  }
}
