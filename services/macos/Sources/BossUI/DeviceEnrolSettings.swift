import BossClient
import BossCrypto
import CoreImage
import CoreImage.CIFilterBuiltins
import Dependencies
import Foundation
import Observation
import SwiftUI

/// Drives the Mac app's requester-side device join flow: creating a join request, asking this
/// Mac's own daemon to approve it, polling every two seconds while visible (or for as long as the
/// request lives, when the model drives its own polling), showing the six-digit comparison code,
/// adopting enrolment only from the verified roster, and saving the join anchor only when the
/// admitting approver is authenticated: the user confirmed its code matches, or it is this Mac's own
/// daemon naming itself over the local socket.
@MainActor
@Observable
public final class DeviceEnrolModel {
  public enum Phase: Equatable, Sendable {
    case idle
    case starting
    /// This Mac's daemon is being asked to approve the request; no code to compare.
    case approvingLocally(requestID: String, approvalURL: URL)
    case waiting(requestID: String, approvalURL: URL)
    case comparing(requestID: String, approvalURL: URL, code: String, confirmedMatches: Bool)
    case enrolled(DeviceEnrolment)
    case mismatch
    case expired
    case upgradeRequired
    case securityError
    case networkError(String)
  }

  public static let mismatchMessage = "Don't approve it on the other device. Start again."
  public static let upgradeTitle = "Upgrade Bossanova"
  public static let upgradeMessage =
    "Upgrade Bossanova on this machine: your device roster uses a newer format. Update Bossanova for Mac to continue."

  public private(set) var phase: Phase = .idle
  public private(set) var fingerprint: String?
  public private(set) var remaining: Duration = DeviceJoin.lifetime
  /// Whether this Mac's daemon declined the current request, so another device must approve it.
  public private(set) var isLocalApprovalRefused = false
  /// Every join request this model created, so this Mac never asks itself to approve its own.
  @ObservationIgnored public private(set) var ownRequestIDs: Set<String> = []
  /// Whether the model polls on its own for as long as a request lives, rather than while a view
  /// shows it.
  @ObservationIgnored public let drivesOwnPolling: Bool

  public var countdownText: String { Self.formattedCountdown(remaining) }
  public var isExpiryLow: Bool { remaining < .seconds(60) }
  public var isPollingActive: Bool {
    guard !isPreview else { return false }
    switch phase {
    case .waiting, .comparing, .networkError:
      return requester != nil
    default:
      return false
    }
  }

  @ObservationIgnored private let transport: (any DeviceJoinTransport)?
  @ObservationIgnored private let rosterReader: @Sendable () async throws -> RosterRead
  @ObservationIgnored private let deviceKeyStore: any DeviceKeyStore
  @ObservationIgnored private let joinAnchorStore: any DeviceJoinAnchorStore
  @ObservationIgnored private let environment: CloudEnvironment
  @ObservationIgnored private let accountScope: String
  @ObservationIgnored private let approvalBaseURL: URL
  @ObservationIgnored private let label: String?
  @ObservationIgnored private let resolveHostName: @Sendable () async -> String?
  @ObservationIgnored private let pollInterval: Duration
  @ObservationIgnored private let randomNonce: @Sendable () throws -> Data
  @ObservationIgnored private let onEnrolled: @MainActor (DeviceEnrolment) -> Void
  @ObservationIgnored private let clock: AnyClock<Duration>
  @ObservationIgnored private let isPreview: Bool
  @ObservationIgnored private let localApprover: (any LocalDeviceApprover)?
  @ObservationIgnored private let localRetryPolls: Int

  @ObservationIgnored private var keys: DeviceKeys?
  @ObservationIgnored private var requester: DeviceJoinRequester?
  @ObservationIgnored private var approvalURL: URL?
  @ObservationIgnored private var confirmedMatches = false
  @ObservationIgnored private var attemptID: UInt64 = 0
  @ObservationIgnored var startTask: Task<Void, Never>?
  @ObservationIgnored var adoptTask: Task<Void, Never>?
  @ObservationIgnored var pollTask: Task<Void, Never>?
  @ObservationIgnored private var isApprovedLocally = false
  @ObservationIgnored private var pollsSinceLocalAttempt = 0

  public init(
    transport: any DeviceJoinTransport,
    rosterReader: @escaping @Sendable () async throws -> RosterRead,
    deviceKeyStore: any DeviceKeyStore,
    joinAnchorStore: any DeviceJoinAnchorStore,
    environment: CloudEnvironment,
    accountScope: String,
    approvalBaseURL: URL,
    label: String? = nil,
    resolveHostName: @escaping @Sendable () async -> String? = DeviceEnrolModel.defaultHostName,
    pollInterval: Duration = .seconds(2),
    randomNonce: @escaping @Sendable () throws -> Data = DeviceJoinRequester.generateNonce,
    initialEnrolment: DeviceEnrolment? = nil,
    localApprover: (any LocalDeviceApprover)? = nil,
    drivesOwnPolling: Bool = false,
    localRetryPolls: Int = 8,
    onEnrolled: @escaping @MainActor (DeviceEnrolment) -> Void = { _ in }
  ) {
    @Dependency(\.continuousClock) var continuousClock
    self.transport = transport
    self.rosterReader = rosterReader
    self.deviceKeyStore = deviceKeyStore
    self.joinAnchorStore = joinAnchorStore
    self.environment = environment
    self.accountScope = accountScope
    self.approvalBaseURL = approvalBaseURL
    self.label = label
    self.resolveHostName = resolveHostName
    self.pollInterval = pollInterval
    self.randomNonce = randomNonce
    self.onEnrolled = onEnrolled
    self.clock = AnyClock(continuousClock)
    self.isPreview = false
    self.localApprover = localApprover
    self.drivesOwnPolling = drivesOwnPolling
    self.localRetryPolls = max(1, localRetryPolls)
    if let initialEnrolment {
      self.phase = .enrolled(initialEnrolment)
    }
  }

  private init(previewPhase: Phase, fingerprint: String?, remaining: Duration) {
    @Dependency(\.continuousClock) var continuousClock
    self.transport = nil
    self.rosterReader = { .empty }
    self.deviceKeyStore = MemoryDeviceKeyStore()
    self.joinAnchorStore = MemoryDeviceJoinAnchorStore()
    self.environment = .production
    self.accountScope = ""
    self.approvalBaseURL = CloudEnvironment.production.webURL.appendingPathComponent("devices/approve")
    self.label = "Bossanova for Mac"
    self.resolveHostName = { nil }
    self.pollInterval = .seconds(2)
    self.randomNonce = DeviceJoinRequester.generateNonce
    self.onEnrolled = { _ in }
    self.clock = AnyClock(continuousClock)
    self.isPreview = true
    self.localApprover = nil
    self.drivesOwnPolling = false
    self.localRetryPolls = 1
    self.phase = previewPhase
    self.fingerprint = fingerprint
    self.remaining = remaining
  }

  nonisolated public static func defaultHostName() async -> String? {
    await Task.detached(priority: .userInitiated) {
      Host.current().localizedName
    }.value
  }

  public static func preview(
    phase: Phase,
    fingerprint: String?,
    remaining: Duration = .seconds(582)
  ) -> DeviceEnrolModel {
    DeviceEnrolModel(previewPhase: phase, fingerprint: fingerprint, remaining: remaining)
  }

  public static func formattedCode(_ code: String) -> String {
    guard code.count == 6 else { return code }
    return "\(code.prefix(3)) \(code.dropFirst(3))"
  }

  public static func formattedCountdown(_ remaining: Duration) -> String {
    let total = max(0, Int(remaining.components.seconds))
    let minutes = total / 60
    let seconds = total % 60
    return String(format: "%d:%02d", minutes, seconds)
  }

  public static func approvalURL(base: URL, encodedPayload: String) -> URL {
    var components = URLComponents(url: base, resolvingAgainstBaseURL: true)
    components?.fragment = encodedPayload
    return components?.url ?? base
  }

  public func cancelPendingTasks() {
    attemptID &+= 1
    startTask?.cancel()
    startTask = nil
    adoptTask?.cancel()
    adoptTask = nil
    switch phase {
    case .starting:
      phase = .idle
    case .approvingLocally(let requestID, let url):
      phase = .waiting(requestID: requestID, approvalURL: url)
    default:
      break
    }
  }

  private func isCurrentAttempt(_ attempt: UInt64, requester req: DeviceJoinRequester? = nil) -> Bool {
    guard !Task.isCancelled, attemptID == attempt else { return false }
    if let req {
      return requester === req
    }
    return true
  }

  public func loadFingerprint() async {
    guard !isPreview, keys == nil else { return }
    let store = deviceKeyStore
    let loaded = await Task.detached(priority: .userInitiated) {
      try? store.load()
    }.value
    guard !Task.isCancelled, keys == nil else { return }
    if let loaded {
      keys = loaded
      fingerprint = loaded.fingerprint
    }
  }

  public func syncEnrolment(_ enrolment: DeviceEnrolment?) {
    guard !isPreview else { return }
    attemptID &+= 1
    if let enrolment {
      cancelPendingTasks()
      requester = nil
      approvalURL = nil
      confirmedMatches = false
      phase = .enrolled(enrolment)
    } else {
      cancelPendingTasks()
      if case .enrolled = phase {
        phase = .idle
      }
    }
  }

  public func start() {
    guard !isPreview else { return }
    attemptID &+= 1
    cancelPendingTasks()
    requester = nil
    approvalURL = nil
    confirmedMatches = false
    phase = .starting
    startTask = Task { [weak self] in
      await self?.beginRequest()
    }
  }

  public func startAgain() {
    start()
  }

  public func beginRequest() async {
    guard !isPreview, !Task.isCancelled, let transport else { return }
    attemptID &+= 1
    let currentAttempt = attemptID
    defer {
      if attemptID == currentAttempt {
        startTask = nil
      }
    }
    requester = nil
    approvalURL = nil
    confirmedMatches = false
    isApprovedLocally = false
    isLocalApprovalRefused = false
    pollsSinceLocalAttempt = 0
    phase = .starting
    let store = deviceKeyStore
    let loadedKeys: DeviceKeys
    do {
      loadedKeys = try await Task.detached(priority: .userInitiated) {
        try store.loadOrCreate()
      }.value
      guard isCurrentAttempt(currentAttempt) else { return }
    } catch is CancellationError {
      return
    } catch is DeviceKeyError {
      guard isCurrentAttempt(currentAttempt) else { return }
      phase = .securityError
      return
    } catch {
      guard isCurrentAttempt(currentAttempt) else { return }
      phase = .networkError(error.localizedDescription)
      return
    }
    keys = loadedKeys
    fingerprint = loadedKeys.fingerprint

    let resolvedLabel: String
    if let label {
      resolvedLabel = label
    } else {
      let hostName = await resolveHostName()
      guard isCurrentAttempt(currentAttempt) else { return }
      resolvedLabel = DeviceJoin.macLabel(hostName: hostName)
    }

    let req: DeviceJoinRequester
    do {
      req = try DeviceJoinRequester(keys: loadedKeys, label: resolvedLabel, randomNonce: randomNonce)
    } catch {
      phase = .securityError
      return
    }

    do {
      ownRequestIDs.insert(req.requestID)
      let outcome = try await req.start(using: transport)
      guard isCurrentAttempt(currentAttempt) else { return }
      let url = Self.approvalURL(base: approvalBaseURL, encodedPayload: req.encodedPayload)
      requester = req
      approvalURL = url
      remaining = req.remaining
      await apply(outcome: outcome, requester: req, url: url, keys: loadedKeys, attempt: currentAttempt)
      await approveLocally(requester: req, url: url, attempt: currentAttempt, showsProgress: true)
      ensurePolling()
    } catch is CancellationError {
      return
    } catch DeviceJoinRequester.Error.expired {
      guard isCurrentAttempt(currentAttempt) else { return }
      requester = nil
      phase = .expired
    } catch DeviceJoinRequester.Error.verificationFailed {
      guard isCurrentAttempt(currentAttempt) else { return }
      requester = nil
      phase = .securityError
    } catch {
      guard isCurrentAttempt(currentAttempt) else { return }
      requester = nil
      phase = .networkError(error.localizedDescription)
    }
  }

  public func pollWhileVisible() async {
    guard !isPreview else { return }
    while !Task.isCancelled, isPollingActive {
      do {
        try await clock.sleep(for: pollInterval)
      } catch {
        return
      }
      guard !Task.isCancelled, isPollingActive else { return }
      await pollOnce()
      await retryLocalApprovalIfDue()
    }
  }

  /// Starts the model's own poll loop when it drives its polling and a request is live. A loop that
  /// winds down as a new request starts checks again, so no live request goes unpolled.
  func ensurePolling() {
    guard drivesOwnPolling, !isPreview, pollTask == nil, isPollingActive else { return }
    pollTask = Task { [weak self] in
      await self?.pollWhileVisible()
      guard let self else { return }
      self.pollTask = nil
      if !Task.isCancelled { self.ensurePolling() }
    }
  }

  /// Stops the model's own poll loop, as when the account it enrols for goes away.
  public func stopPolling() {
    pollTask?.cancel()
    pollTask = nil
  }

  /// Asks this Mac's daemon to approve the request it can vouch for: the payload this model made,
  /// handed over the local socket. A refusal leaves the request waiting for another device. Only
  /// the first try shows progress; retries run behind the waiting request's command and QR code.
  private func approveLocally(
    requester req: DeviceJoinRequester,
    url: URL,
    attempt currentAttempt: UInt64,
    showsProgress: Bool
  ) async {
    guard let localApprover, !isApprovedLocally, case .waiting(let requestID, _) = phase, requestID == req.requestID,
      isCurrentAttempt(currentAttempt, requester: req)
    else { return }
    pollsSinceLocalAttempt = 0
    if showsProgress {
      phase = .approvingLocally(requestID: requestID, approvalURL: url)
    }
    var approved = false
    do {
      try await localApprover.approveOwnDeviceJoin(id: requestID, requesterPayload: req.encodedPayload)
      approved = true
    } catch {
      approved = false
    }
    guard attemptID == currentAttempt, requester === req else { return }
    // A cancelled call still hands the request back to waiting, so polling and the next try resume.
    if case .approvingLocally = phase {
      phase = .waiting(requestID: requestID, approvalURL: url)
    }
    guard !Task.isCancelled, case .waiting = phase else { return }
    isApprovedLocally = approved
    isLocalApprovalRefused = !approved
    if approved {
      await pollOnce()
    }
  }

  /// Asks the daemon again now and then while no other device has claimed the request: a daemon
  /// still starting, or one that becomes trusted meanwhile, then approves this Mac by itself.
  private func retryLocalApprovalIfDue() async {
    guard localApprover != nil, !isApprovedLocally, let req = requester, let url = approvalURL,
      case .waiting = phase
    else { return }
    pollsSinceLocalAttempt += 1
    guard pollsSinceLocalAttempt >= localRetryPolls else { return }
    await approveLocally(requester: req, url: url, attempt: attemptID, showsProgress: false)
  }

  /// What the waiting request says beside its expiry.
  public var waitingNote: String {
    if isLocalApprovalRefused {
      return "Bossanova on this Mac couldn’t approve it. Approve this Mac from a device you already trust, below. It moves on by itself once you do."
    }
    return drivesOwnPolling
      ? "It moves on by itself once you approve it."
      : "Keep this page open. It moves on by itself once you approve it."
  }

  public func pollOnce() async {
    guard !isPreview, !Task.isCancelled, let transport, let req = requester, let keys, let url = approvalURL else { return }
    let currentAttempt = attemptID
    remaining = req.remaining
    if remaining <= .zero {
      attemptID &+= 1
      cancelPendingTasks()
      requester = nil
      approvalURL = nil
      phase = .expired
      return
    }
    if req.isCompleted {
      if req.code != nil, !confirmedMatches {
        return
      }
      await tryAdopt(requester: req, keys: keys, attempt: currentAttempt)
      return
    }

    do {
      let outcome = try await req.poll(using: transport)
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
      remaining = req.remaining
      await apply(outcome: outcome, requester: req, url: url, keys: keys, attempt: currentAttempt)
    } catch is CancellationError {
      return
    } catch DeviceJoinRequester.Error.expired {
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
      requester = nil
      phase = .expired
    } catch DeviceJoinRequester.Error.verificationFailed {
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
      requester = nil
      phase = .securityError
    } catch {
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
      phase = .networkError(error.localizedDescription)
    }
  }

  public func confirmMatches() {
    guard case .comparing(let requestID, let url, let code, _) = phase,
      let req = requester, req.requestID == requestID
    else { return }
    confirmedMatches = true
    phase = .comparing(requestID: requestID, approvalURL: url, code: code, confirmedMatches: true)
    if req.isCompleted, let keys {
      let currentAttempt = attemptID
      adoptTask?.cancel()
      adoptTask = Task { [weak self] in
        defer {
          if let self, self.attemptID == currentAttempt {
            self.adoptTask = nil
          }
        }
        await self?.tryAdopt(requester: req, keys: keys, attempt: currentAttempt)
      }
    }
  }

  public func confirmMismatch() {
    attemptID &+= 1
    cancelPendingTasks()
    requester = nil
    approvalURL = nil
    confirmedMatches = false
    phase = .mismatch
  }

  private func apply(
    outcome: DeviceJoinRequester.Outcome,
    requester req: DeviceJoinRequester,
    url: URL,
    keys: DeviceKeys,
    attempt currentAttempt: UInt64
  ) async {
    switch outcome {
    case .waiting:
      phase = .waiting(requestID: req.requestID, approvalURL: url)
    case .comparing(let code):
      phase = .comparing(requestID: req.requestID, approvalURL: url, code: code, confirmedMatches: confirmedMatches)
    case .completed:
      if let code = req.code, !confirmedMatches {
        phase = .comparing(requestID: req.requestID, approvalURL: url, code: code, confirmedMatches: false)
      } else {
        await tryAdopt(requester: req, keys: keys, attempt: currentAttempt)
      }
    }
  }

  private func tryAdopt(requester req: DeviceJoinRequester, keys: DeviceKeys, attempt currentAttempt: UInt64) async {
    let read: RosterRead
    do {
      read = try await rosterReader()
    } catch is CancellationError {
      return
    } catch RosterError.unknownEntryKind {
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
      requester = nil
      phase = .upgradeRequired
      return
    } catch is RosterError {
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
      requester = nil
      phase = .securityError
      return
    } catch {
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
      phase = .networkError(error.localizedDescription)
      return
    }
    guard isCurrentAttempt(currentAttempt, requester: req) else { return }
    guard case .verified(let roster) = read else {
      return
    }

    let enrolment: DeviceEnrolment?
    do {
      enrolment = try DeviceEnrolment.adopt(
        roster: roster,
        signingPub: keys.signingPublicKey,
        sealingPub: keys.sealingPublicKey
      )
    } catch DeviceEnrolmentError.keyMismatch {
      requester = nil
      phase = .securityError
      return
    } catch {
      phase = .networkError(error.localizedDescription)
      return
    }

    guard let enrolment else { return }

    if confirmedMatches,
      let approverKey = req.approverSigningPublicKey,
      !accountScope.isEmpty,
      DeviceEnrolment.admittedByApprover(
        roster: roster,
        deviceID: enrolment.deviceID,
        approverSigningPublicKey: approverKey
      )
    {
      try? joinAnchorStore.save(approverKey, environment: environment, accountScope: accountScope)
    } else if let localApprover {
      await DeviceEnrolment.anchorToLocalDaemon(
        roster: roster,
        deviceID: enrolment.deviceID,
        daemon: localApprover,
        store: joinAnchorStore,
        environment: environment,
        accountScope: accountScope
      )
      guard isCurrentAttempt(currentAttempt, requester: req) else { return }
    }

    attemptID &+= 1
    adoptTask?.cancel()
    adoptTask = nil
    requester = nil
    approvalURL = nil
    phase = .enrolled(enrolment)
    onEnrolled(enrolment)
  }
}

struct QRMatrix: Equatable, Sendable {
  let width: Int
  let height: Int
  private let modules: [Bool]

  init?(text: String) {
    let filter = CIFilter.qrCodeGenerator()
    filter.message = Data(text.utf8)
    filter.correctionLevel = "M"
    guard let image = filter.outputImage else { return nil }
    let extent = image.extent.integral
    let width = Int(extent.width)
    let height = Int(extent.height)
    guard width > 0, height > 0 else { return nil }
    let context = CIContext(options: [.useSoftwareRenderer: true])
    guard let cgImage = context.createCGImage(image, from: extent) else { return nil }
    var pixels = [UInt8](repeating: 255, count: width * height)
    let drew = pixels.withUnsafeMutableBytes { buffer -> Bool in
      guard let baseAddress = buffer.baseAddress,
        let bitmap = CGContext(
          data: baseAddress,
          width: width,
          height: height,
          bitsPerComponent: 8,
          bytesPerRow: width,
          space: CGColorSpaceCreateDeviceGray(),
          bitmapInfo: CGImageAlphaInfo.none.rawValue
        )
      else { return false }
      bitmap.interpolationQuality = .none
      bitmap.draw(cgImage, in: CGRect(x: 0, y: 0, width: width, height: height))
      return true
    }
    guard drew else { return nil }
    let raw = pixels.map { $0 < 128 }
    // Trim any quiet-zone margin emitted by CIQRCodeGenerator so JoinQRCode draws a uniform border.
    var minRow = height
    var maxRow = -1
    var minCol = width
    var maxCol = -1
    for r in 0..<height {
      for c in 0..<width where raw[r * width + c] {
        minRow = min(minRow, r)
        maxRow = max(maxRow, r)
        minCol = min(minCol, c)
        maxCol = max(maxCol, c)
      }
    }
    guard minRow <= maxRow, minCol <= maxCol else { return nil }
    let trimmedW = maxCol - minCol + 1
    let trimmedH = maxRow - minRow + 1
    var trimmed = [Bool](repeating: false, count: trimmedW * trimmedH)
    for r in 0..<trimmedH {
      for c in 0..<trimmedW {
        trimmed[r * trimmedW + c] = raw[(r + minRow) * width + (c + minCol)]
      }
    }
    self.width = trimmedW
    self.height = trimmedH
    self.modules = trimmed
  }

  func isDark(row: Int, col: Int) -> Bool {
    guard row >= 0, row < height, col >= 0, col < width else { return false }
    return modules[row * width + col]
  }
}

/// Draws a scannable QR code in SwiftUI Canvas using only the web's fixed QR ink and paper tokens.
public struct JoinQRCode: View {
  let text: String
  var size: CGFloat = 168

  public init(text: String, size: CGFloat = 168) {
    self.text = text
    self.size = size
  }

  public var body: some View {
    let matrix = QRMatrix(text: text)
    let shape = RoundedRectangle(cornerRadius: Scale.rMd)
    Canvas { context, canvas in
      context.fill(Path(CGRect(origin: .zero, size: canvas)), with: .color(Token.qrPaper))
      guard let matrix else { return }
      let quiet = 3
      let totalWidth = CGFloat(matrix.width + quiet * 2)
      let totalHeight = CGFloat(matrix.height + quiet * 2)
      let module = min(canvas.width / totalWidth, canvas.height / totalHeight)
      let offsetX = (canvas.width - module * totalWidth) / 2
      let offsetY = (canvas.height - module * totalHeight) / 2
      var ink = Path()
      for row in 0..<matrix.height {
        for col in 0..<matrix.width where matrix.isDark(row: row, col: col) {
          ink.addRect(
            CGRect(
              x: offsetX + CGFloat(col + quiet) * module,
              y: offsetY + CGFloat(row + quiet) * module,
              width: module,
              height: module
            ))
        }
      }
      context.fill(ink, with: .color(Token.qrInk))
    }
    .frame(width: size, height: size)
    .clipShape(shape)
    .overlay(shape.strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
    .accessibilityLabel("Device approval QR code")
  }
}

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
          Image(web: .spin, size: Scale.iconLg)
            .foregroundStyle(Palette.secondary)
            .spinning(true)
            .accessibilityHidden(true)
        }

      case .approvingLocally:
        SettingsRow(
          "Approving this Mac…",
          description: "Bossanova on this Mac is approving it. No code to compare."
        ) {
          Image(web: .spin, size: Scale.iconLg)
            .foregroundStyle(Palette.secondary)
            .spinning(true)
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

  public static func title(_ pending: PendingRosterReset) -> String {
    "This account’s devices were reset on \(pending.resetAt.formatted(date: .abbreviated, time: .shortened))"
  }

  public static func description(_ pending: PendingRosterReset) -> String {
    let kind = pending.reset.deviceKind == .hostedService ? "hosted service" : pending.reset.deviceKind.rawValue
    return "It was done from a \(kind) with fingerprint \(pending.reset.fingerprint). If you did this, "
      + "compare the fingerprint shown on that device, then choose Trust this reset. If you didn’t, "
      + "someone else signed in to your account: don’t trust it, and change your password."
  }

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
