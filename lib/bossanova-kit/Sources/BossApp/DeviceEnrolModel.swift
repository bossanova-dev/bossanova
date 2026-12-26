import BossClient
import BossCrypto
import Dependencies
import Foundation
import Observation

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
    "Upgrade Bossanova on this machine: your device roster uses a newer format. Update \(ThisDevice.appName) to continue."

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
    self.label = ThisDevice.appName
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
    await ThisDevice.hostName()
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
      resolvedLabel = ThisDevice.joinLabel(hostName: hostName)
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
      return "Bossanova on \(ThisDevice.words) couldn’t approve it. Approve \(ThisDevice.words) from a device you already trust, below. It moves on by itself once you do."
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
