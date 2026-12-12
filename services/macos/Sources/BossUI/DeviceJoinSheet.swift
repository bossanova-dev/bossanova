import BossClient
import BossCore
import Foundation
import MapKit
import Observation
import SwiftUI

@MainActor
@Observable
public final class DeviceJoinSheetModel {
  public enum Phase: Equatable, Sendable {
    case idle
    case loadingCode
    case ready(code: String)
    case submitting
    case approved(message: String)
    case denied
    case handledByAnotherDevice
    case failed(String)
  }

  public enum RetryableAction: Equatable, Sendable {
    case begin
    case approve
    case deny
  }

  public let request: PendingDeviceJoin
  @ObservationIgnored private let machine: any DeviceJoinApprovals
  @ObservationIgnored private let onLaterCallback: @MainActor () -> Void
  @ObservationIgnored private let onInProgressChange: @MainActor (Bool) -> Void

  public var code: String?
  public var isCodeConfirmed: Bool = false
  public var phase: Phase = .idle {
    didSet {
      guard !isDeactivated else { return }
      onInProgressChange(isInProgress)
    }
  }
  public private(set) var failedAction: RetryableAction?
  @ObservationIgnored private var beginGeneration: UInt64 = 0
  @ObservationIgnored private var activeTask: Task<Void, Never>?
  @ObservationIgnored private var isDeactivated = false
  @ObservationIgnored let instanceID: UUID

  public init(
    request: PendingDeviceJoin,
    machine: any DeviceJoinApprovals,
    instanceID: UUID = UUID(),
    onLater: @escaping @MainActor () -> Void = {},
    onInProgressChange: @escaping @MainActor (Bool) -> Void = { _ in }
  ) {
    self.request = request
    self.machine = machine
    self.instanceID = instanceID
    self.onLaterCallback = onLater
    self.onInProgressChange = onInProgressChange
  }

  public convenience init(request: PendingDeviceJoin, model: AppModel) {
    let instanceID = UUID()
    self.init(
      request: request,
      machine: model.thisMachine,
      instanceID: instanceID,
      onLater: { model.deferDeviceJoin(request) },
      onInProgressChange: { model.setDeviceJoinInProgress($0, for: request.id, owner: instanceID) }
    )
  }

  public static func preview(
    request: PendingDeviceJoin,
    code: String,
    isCodeConfirmed: Bool = false
  ) -> DeviceJoinSheetModel {
    let model = DeviceJoinSheetModel(request: request, machine: UnconfiguredBackend())
    model.code = code
    model.isCodeConfirmed = isCodeConfirmed
    model.phase = .ready(code: code)
    return model
  }

  public static let displayTextMaxScalars = 80

  public static func sanitizeDisplayText(_ value: String, maxScalars: Int = displayTextMaxScalars) -> String {
    guard maxScalars > 0 else { return "" }
    var scalars = String.UnicodeScalarView()
    scalars.reserveCapacity(min(value.unicodeScalars.count, maxScalars))
    var started = false
    for scalar in value.unicodeScalars {
      if scalar.value == 0xFFFD { continue }
      switch scalar.properties.generalCategory {
      case .control, .format, .lineSeparator, .paragraphSeparator:
        continue
      default:
        break
      }
      if !started && scalar.properties.isWhitespace {
        continue
      }
      started = true
      scalars.append(scalar)
      if scalars.count == maxScalars {
        break
      }
    }
    return String(scalars).trimmingCharacters(in: .whitespacesAndNewlines)
  }

  public var title: String { "Approve a new device?" }

  public var whoName: String {
    let sanitized = Self.sanitizeDisplayText(request.requesterName)
    if !sanitized.isEmpty { return sanitized }
    let email = whoEmail
    return email.isEmpty ? "Someone" : email
  }

  public var whoEmail: String {
    Self.sanitizeDisplayText(request.requesterEmail)
  }

  public var ownerNotice: String? {
    guard request.isOtherUser else { return nil }
    let org = Self.sanitizeDisplayText(request.organizationName)
    if !org.isEmpty {
      return "You can approve this as an owner of \(org)."
    }
    return "You can approve this as an organization owner."
  }

  public var displayDeviceLabel: String {
    let sanitized = Self.sanitizeDisplayText(request.deviceLabel)
    return sanitized.isEmpty ? "this device" : sanitized
  }

  public var displayDeviceKind: String {
    let sanitized = Self.sanitizeDisplayText(request.deviceKind)
    guard !sanitized.isEmpty else { return "" }
    return sanitized.prefix(1).uppercased() + sanitized.dropFirst()
  }

  public var locationText: String {
    request.location?.nearLabel ?? "Location unknown"
  }

  public var networkPrefix: String? {
    guard let prefix = request.location?.networkPrefix.trimmingCharacters(in: .whitespacesAndNewlines),
      !prefix.isEmpty
    else { return nil }
    return prefix
  }

  public var hasLocationInfo: Bool {
    guard let location = request.location else { return false }
    return location.nearLabel != nil || networkPrefix != nil || location.hasCoordinates
  }

  public var approximateLocationNote: String? {
    hasLocationInfo ? "Approximate, from the network address." : nil
  }

  public var hasMap: Bool {
    request.location?.hasCoordinates == true
  }

  public var mapCredit: String { "Location data: DB-IP" }

  public var codeStatusText: String { "Getting the code…" }

  public var codePrompt: String {
    "Check that \(displayDeviceLabel) shows the same code."
  }

  public var formattedCode: String {
    guard let code else { return "" }
    guard code.count == 6 else { return code }
    return "\(code.prefix(3)) \(code.dropFirst(3))"
  }

  public var canApprove: Bool {
    guard case .ready = phase else { return false }
    return isCodeConfirmed
  }

  public var isSubmitting: Bool {
    if case .submitting = phase { return true }
    return false
  }

  public var isInProgress: Bool {
    switch phase {
    case .loadingCode, .ready, .submitting:
      return true
    case .idle, .approved, .denied, .handledByAnotherDevice, .failed:
      return false
    }
  }

  public var isTerminal: Bool {
    switch phase {
    case .approved, .denied, .handledByAnotherDevice:
      return true
    default:
      return false
    }
  }

  public var resultMessage: String? {
    switch phase {
    case .approved(let message):
      return message
    case .denied:
      return "Denied."
    case .handledByAnotherDevice:
      return "Another device is handling this request."
    default:
      return nil
    }
  }

  public var errorMessage: String? {
    if case .failed(let message) = phase {
      return message
    }
    return nil
  }

  public func begin() async {
    guard !isDeactivated, !isTerminal, !isSubmitting, phase != .loadingCode else { return }
    beginGeneration &+= 1
    let generation = beginGeneration
    failedAction = nil
    phase = .loadingCode
    do {
      let fetched = try await machine.beginDeviceJoinApproval(id: request.id)
      guard !isDeactivated, phase == .loadingCode, generation == beginGeneration else { return }
      code = fetched
      phase = .ready(code: fetched)
    } catch is CancellationError {
      return
    } catch let error as DeviceJoinApprovalError where error == .handledByAnotherDevice {
      guard !isDeactivated, phase == .loadingCode, generation == beginGeneration else { return }
      phase = .handledByAnotherDevice
    } catch {
      guard !isDeactivated, phase == .loadingCode, generation == beginGeneration else { return }
      failedAction = .begin
      phase = .failed(error.localizedDescription)
    }
  }

  public func approve() async {
    guard !isDeactivated, canApprove else { return }
    await submitApprove()
  }

  private func submitApprove() async {
    guard !isDeactivated, !isTerminal, !isSubmitting else { return }
    failedAction = nil
    phase = .submitting
    do {
      try await machine.confirmDeviceJoinApproval(id: request.id)
      guard !isDeactivated else { return }
      if request.isOtherUser {
        phase = .approved(
          message: "Approved. \(whoName)'s device joins once one of their computers is online."
        )
      } else {
        phase = .approved(message: "Approved.")
      }
    } catch is CancellationError {
      return
    } catch let error as DeviceJoinApprovalError where error == .handledByAnotherDevice {
      guard !isDeactivated else { return }
      phase = .handledByAnotherDevice
    } catch {
      guard !isDeactivated else { return }
      failedAction = (error as? DeviceJoinApprovalError == .notBegun) ? .begin : .approve
      phase = .failed(error.localizedDescription)
    }
  }

  public func deny() async {
    guard !isDeactivated, !isTerminal, !isSubmitting else { return }
    beginGeneration &+= 1
    failedAction = nil
    phase = .submitting
    do {
      try await machine.denyDeviceJoin(id: request.id)
      guard !isDeactivated else { return }
      phase = .denied
    } catch is CancellationError {
      return
    } catch let error as DeviceJoinApprovalError where error == .handledByAnotherDevice {
      guard !isDeactivated else { return }
      phase = .handledByAnotherDevice
    } catch {
      guard !isDeactivated else { return }
      failedAction = .deny
      phase = .failed(error.localizedDescription)
    }
  }

  public func retry() async {
    guard !isDeactivated, case .failed = phase else { return }
    switch failedAction {
    case .begin, nil:
      await begin()
    case .approve:
      if code != nil, isCodeConfirmed {
        await submitApprove()
      } else {
        await begin()
      }
    case .deny:
      await deny()
    }
  }

  public func deactivate() {
    isDeactivated = true
    beginGeneration &+= 1
    activeTask?.cancel()
    activeTask = nil
  }

  public func later() {
    deactivate()
    onLaterCallback()
  }

  func startBegin() {
    guard !isDeactivated, !isTerminal, !isSubmitting, phase != .loadingCode else { return }
    activeTask?.cancel()
    activeTask = Task { [weak self] in
      await self?.begin()
    }
  }

  func startRetry() {
    guard !isDeactivated, case .failed = phase else { return }
    activeTask?.cancel()
    activeTask = Task { [weak self] in
      await self?.retry()
    }
  }

  func startApprove() {
    guard !isDeactivated, canApprove else { return }
    activeTask?.cancel()
    activeTask = Task { [weak self] in
      await self?.approve()
    }
  }

  func startDeny() {
    guard !isDeactivated, !isTerminal, !isSubmitting else { return }
    activeTask?.cancel()
    activeTask = Task { [weak self] in
      await self?.deny()
    }
  }
}

public struct DeviceJoinSheet: View {
  @State private var sheetModel: DeviceJoinSheetModel
  let autoBegin: Bool
  let onComplete: () -> Void
  let onDisappear: () -> Void
  @Environment(\.dismiss) var dismiss

  public init(request: PendingDeviceJoin, model: AppModel) {
    let sheet = DeviceJoinSheetModel(request: request, model: model)
    _sheetModel = State(initialValue: sheet)
    self.autoBegin = false
    self.onComplete = { model.completeDeviceJoin(request) }
    self.onDisappear = {
      model.setDeviceJoinInProgress(false, for: request.id, owner: sheet.instanceID)
    }
  }

  public init(
    sheetModel: DeviceJoinSheetModel,
    autoBegin: Bool = false,
    onComplete: @escaping () -> Void = {}
  ) {
    _sheetModel = State(initialValue: sheetModel)
    self.autoBegin = autoBegin
    self.onComplete = onComplete
    self.onDisappear = {}
  }

  public var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp16) {
      header
      detailsCard
      whereCard
      codeCard
      footer
    }
    .padding(Scale.sp24)
    .frame(width: 540)
    .background(Palette.content)
    .background {
      Button("") {
        if sheetModel.isTerminal {
          finishAndDismiss()
        } else if !sheetModel.isSubmitting {
          deferAndDismiss()
        }
      }
      .buttonStyle(.plain)
      .keyboardShortcut(.cancelAction)
      .frame(width: 0, height: 0)
      .opacity(0)
      .accessibilityHidden(true)
    }
    .interactiveDismissDisabled(sheetModel.isSubmitting)
    .onDisappear {
      sheetModel.deactivate()
      onDisappear()
    }
    .task(id: sheetModel.request.id) {
      guard autoBegin else { return }
      await sheetModel.begin()
    }
  }

  private var header: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      Text(sheetModel.title)
        .font(.system(size: Scale.fsTitle3, weight: .semibold))
        .foregroundStyle(Palette.title)
        .accessibilityAddTraits(.isHeader)

      if let notice = sheetModel.ownerNotice {
        HStack(spacing: Scale.sp8) {
          Image(web: .info, size: Scale.iconMd)
            .foregroundStyle(Token.accentTint)
            .accessibilityHidden(true)
          Text(notice)
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.body)
            .lineLimit(3)
            .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, Scale.sp12)
        .padding(.vertical, Scale.sp8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Scale.rMd).fill(Palette.accentSoft))
        .overlay(RoundedRectangle(cornerRadius: Scale.rMd).strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
      }
    }
  }

  private var detailsCard: some View {
    SettingsGroup {
      HStack(alignment: .firstTextBaseline, spacing: Scale.sp12) {
        Text("Who")
          .font(.system(size: Scale.fsMini, weight: .medium))
          .foregroundStyle(Palette.cardSecondary)
          .frame(width: 56, alignment: .leading)
        VStack(alignment: .leading, spacing: Scale.sp2) {
          Text(sheetModel.whoName)
            .font(.system(size: Scale.fsSmall, weight: .medium))
            .foregroundStyle(Palette.title)
            .lineLimit(2)
          if !sheetModel.whoEmail.isEmpty, sheetModel.whoEmail != sheetModel.whoName {
            Text(sheetModel.whoEmail)
              .font(.system(size: Scale.fsMini))
              .foregroundStyle(Palette.cardSecondary)
              .lineLimit(1)
          }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
      }
      .padding(.vertical, Scale.sp12)

      HStack(alignment: .firstTextBaseline, spacing: Scale.sp12) {
        Text("Device")
          .font(.system(size: Scale.fsMini, weight: .medium))
          .foregroundStyle(Palette.cardSecondary)
          .frame(width: 56, alignment: .leading)
        HStack(spacing: Scale.sp8) {
          Text(sheetModel.displayDeviceLabel)
            .font(.system(size: Scale.fsSmall, weight: .medium))
            .foregroundStyle(Palette.title)
            .lineLimit(2)
          if !sheetModel.displayDeviceKind.isEmpty {
            RolePill(text: sheetModel.displayDeviceKind, isMuted: true)
          }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
      }
      .padding(.vertical, Scale.sp12)
    }
  }

  private var whereCard: some View {
    SettingsGroup {
      HStack(alignment: .top, spacing: Scale.sp16) {
        VStack(alignment: .leading, spacing: Scale.sp6) {
          Text("Where")
            .font(.system(size: Scale.fsMini, weight: .medium))
            .foregroundStyle(Palette.cardSecondary)
          Text(sheetModel.locationText)
            .font(.system(size: Scale.fsSmall, weight: .medium))
            .foregroundStyle(Palette.title)
            .fixedSize(horizontal: false, vertical: true)
          if let prefix = sheetModel.networkPrefix {
            Text(prefix)
              .font(.system(size: Scale.fsMini, design: .monospaced))
              .foregroundStyle(Palette.cardSecondary)
              .textSelection(.enabled)
          }
          if let note = sheetModel.approximateLocationNote {
            Text(note)
              .font(.system(size: Scale.fsMini))
              .foregroundStyle(Palette.cardSecondary)
              .fixedSize(horizontal: false, vertical: true)
          }
        }
        .frame(maxWidth: .infinity, alignment: .leading)

        if sheetModel.hasMap, let location = sheetModel.request.location {
          VStack(alignment: .trailing, spacing: Scale.sp4) {
            DeviceJoinLocationMap(location: location)
            Text(sheetModel.mapCredit)
              .font(.system(size: Scale.fsMicro))
              .foregroundStyle(Palette.cardSecondary)
          }
        }
      }
      .padding(.vertical, Scale.sp12)
    }
  }

  private var codeCard: some View {
    SettingsGroup {
      VStack(alignment: .leading, spacing: Scale.sp12) {
        switch sheetModel.phase {
        case .idle:
          HStack(alignment: .center, spacing: Scale.sp12) {
            Text("Get the comparison code to approve \(sheetModel.displayDeviceLabel).")
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.cardBody)
              .lineLimit(3)
              .fixedSize(horizontal: false, vertical: true)
              .frame(maxWidth: .infinity, alignment: .leading)
            Button("Get code") {
              sheetModel.startBegin()
            }
            .pillButton(.accent)
          }

        case .loadingCode:
          HStack(spacing: Scale.sp8) {
            Image(web: .spin, size: Scale.iconLg)
              .foregroundStyle(Palette.secondary)
              .spinning(true)
              .accessibilityHidden(true)
            Text(sheetModel.codeStatusText)
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.cardBody)
          }

        case .ready, .submitting:
          HStack(alignment: .center, spacing: Scale.sp16) {
            Text(sheetModel.formattedCode)
              .font(.system(size: Scale.fsTitle1, weight: .semibold, design: .monospaced))
              .foregroundStyle(Palette.title)
              .tracking(2)
              .textSelection(.enabled)
              .padding(.horizontal, Scale.sp14)
              .padding(.vertical, Scale.sp8)
              .background(RoundedRectangle(cornerRadius: Scale.rMd).fill(Token.codeBg))
              .overlay(RoundedRectangle(cornerRadius: Scale.rMd).strokeBorder(Token.codeRing, lineWidth: Scale.strokeHair))
              .accessibilityLabel("Comparison code \(sheetModel.formattedCode)")

            HStack(spacing: Scale.sp10) {
              SettingsToggle(label: sheetModel.codePrompt, isOn: $sheetModel.isCodeConfirmed)
                .disabled(sheetModel.isSubmitting)
              Text(sheetModel.codePrompt)
                .font(.system(size: Scale.fsSmall))
                .foregroundStyle(Palette.cardBody)
                .lineLimit(3)
                .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
          }

        case .approved(let message):
          VStack(alignment: .leading, spacing: Scale.sp6) {
            StatusDot(text: "Approved", intent: .success)
            Text(message)
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.cardBody)
              .fixedSize(horizontal: false, vertical: true)
          }

        case .denied:
          VStack(alignment: .leading, spacing: Scale.sp6) {
            StatusDot(text: "Denied", intent: .muted)
            Text("Denied.")
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.cardBody)
          }

        case .handledByAnotherDevice:
          VStack(alignment: .leading, spacing: Scale.sp6) {
            StatusDot(text: "Already handled", intent: .warning)
            Text("Another device is handling this request.")
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.cardBody)
              .fixedSize(horizontal: false, vertical: true)
          }

        case .failed(let message):
          VStack(alignment: .leading, spacing: Scale.sp8) {
            Text(message)
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Color.bossDanger)
              .fixedSize(horizontal: false, vertical: true)
            Button("Try again") {
              sheetModel.startRetry()
            }
            .pillButton(small: true)
          }
        }
      }
      .padding(.vertical, Scale.sp12)
    }
  }

  private var footer: some View {
    HStack(spacing: Scale.sp8) {
      if sheetModel.isTerminal {
        Spacer(minLength: 0)
        Button("Done") { finishAndDismiss() }
          .pillButton(.accent)
          .keyboardShortcut(.defaultAction)
      } else {
        Button("Deny", role: .destructive) {
          sheetModel.startDeny()
        }
        .pillButton(.danger)
        .disabled(sheetModel.isSubmitting)

        Spacer(minLength: 0)

        Button("Later") { deferAndDismiss() }
          .pillButton()
          .keyboardShortcut(.defaultAction)
          .disabled(sheetModel.isSubmitting)

        Button("Approve") {
          sheetModel.startApprove()
        }
        .pillButton(.accent)
        .disabled(!sheetModel.canApprove)
      }
    }
  }

  private func deferAndDismiss() {
    sheetModel.later()
    dismiss()
  }

  private func finishAndDismiss() {
    onComplete()
    dismiss()
  }
}

private struct DeviceJoinLocationMap: View {
  let location: ApproximateLocation

  private var coordinate: CLLocationCoordinate2D {
    CLLocationCoordinate2D(latitude: location.latitude, longitude: location.longitude)
  }

  private var region: MKCoordinateRegion {
    MKCoordinateRegion(
      center: coordinate,
      span: MKCoordinateSpan(latitudeDelta: 0.25, longitudeDelta: 0.25)
    )
  }

  var body: some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rMd)
    Map(position: .constant(.region(region)), interactionModes: []) {
      Marker(location.nearLabel ?? "Approximate location", coordinate: coordinate)
        .tint(Token.accent)
    }
    .mapControlVisibility(.hidden)
    .frame(width: 240, height: 140)
    .clipShape(shape)
    .overlay(shape.strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
    .accessibilityLabel(location.nearLabel ?? "Approximate location map")
  }
}
