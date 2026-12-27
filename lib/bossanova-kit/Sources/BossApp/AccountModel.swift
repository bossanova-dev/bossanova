import BossClient
import BossCrypto
import Dependencies
import Observation
import Foundation

/// Signed in, the app reads every machine through Bossanova Cloud; signed out, the Mac app reads its
/// own bossd and the iPhone app has nothing to read. Signing in or out swaps the backend under the
/// live views.
@MainActor
@Observable
public final class AccountModel {
  public enum State: Equatable {
    case signedOut
    case waiting(code: String, url: URL)
    case signedIn(email: String)
  }

  public typealias DeviceKeyStoreFactory = @Sendable (CloudEnvironment) -> any DeviceKeyStore
  public typealias EnrolmentRefresher = @Sendable (CloudBackend, CloudTokens) async throws -> RosterRead
  /// Re-pins the account's roster at a reset a person trusted, and returns the roster it now reads.
  public typealias ResetTruster = @Sendable (CloudTokens, String, PendingRosterReset) throws -> VerifiedRoster

  public private(set) var state: State = .signedOut
  public var isSignedIn: Bool {
    if case .signedIn = state { true } else { false }
  }
  /// The signed-in person's name, empty when the provider gave none.
  public private(set) var name = ""
  public private(set) var enrolment: DeviceEnrolment?
  /// A reset of this account's devices past this Mac's pin, which nothing trusts until the person
  /// compares its fingerprint and chooses Trust this reset.
  public private(set) var pendingReset: PendingRosterReset?
  /// True when the account's device roster carries an entry kind newer than this app understands.
  public private(set) var isRosterUpgradeRequired = false
  /// The cloud the stored sign-in belongs to.
  public var environment: CloudEnvironment? { activeTokens?.environment ?? auth.tokens?.environment }
  /// The account scope used for enrolment and anchor persistence.
  public var accountScope: String? { (activeTokens ?? auth.tokens).flatMap(Self.accountScope(for:)) }
  public var error: String?
  /// Set once the account was deleted from here, until the next sign-in.
  public private(set) var wasDeleted = false
  /// The cloud whose sign-in ended by itself, while the app shows this Mac's sessions instead and
  /// says so; nil once the person signs in or dismisses the note.
  public var expiredSignIn: CloudEnvironment?
  @ObservationIgnored let auth: CloudAuth
  @ObservationIgnored public let local: @Sendable () -> any BossBackend
  /// Moves the views saved here while signed out into the account just signed in to.
  @ObservationIgnored let moveViews: @Sendable (any BossBackend) async -> Void
  @ObservationIgnored let enrolmentStore: any DeviceEnrolmentStore
  @ObservationIgnored let deviceKeyStore: DeviceKeyStoreFactory
  @ObservationIgnored public let joinAnchorStore: any DeviceJoinAnchorStore
  @ObservationIgnored let pinStore: any ComputerPinStore
  /// The account's devices and the computers this one trusts; nil until this one is approved.
  public private(set) var devices: DeviceList?
  /// This Mac's bossd, which names its own roster device so an enrolment it admitted can pin it as
  /// the join anchor; nil where there is none, such as screenshot runs.
  @ObservationIgnored let localDeviceApprover: (any LocalDeviceApprover)?
  @ObservationIgnored let enrolmentRefresher: EnrolmentRefresher
  @ObservationIgnored let resetTruster: ResetTruster
  @ObservationIgnored var activeTokens: CloudTokens?
  @ObservationIgnored var flow: Task<Void, Never>?
  @ObservationIgnored var refreshTask: Task<Void, Never>?
  @ObservationIgnored @Dependency(\.backend) var router

  /// `local` builds the signed-out backend; the Mac app passes its daemon backend. `worksSignedOut`
  /// says that backend has sessions to show, so a sign-in the cloud no longer renews gives way to it.
  public init(
    auth: CloudAuth = CloudAuth(),
    local: @escaping @Sendable () -> any BossBackend,
    worksSignedOut: Bool = false,
    moveViews: @escaping @Sendable (any BossBackend) async -> Void = { await LocalSavedViews().moveAll(to: $0) },
    enrolmentStore: any DeviceEnrolmentStore = KeychainDeviceEnrolmentStore(),
    deviceKeyStore: @escaping DeviceKeyStoreFactory = { KeychainDeviceKeyStore(environment: $0) },
    joinAnchorStore: any DeviceJoinAnchorStore = KeychainDeviceJoinAnchorStore(),
    pinStore: any ComputerPinStore = KeychainComputerPinStore(),
    localDeviceApprover: (any LocalDeviceApprover)? = nil,
    enrolmentRefresher: @escaping EnrolmentRefresher = AccountModel.defaultEnrolmentRefresher,
    resetTruster: @escaping ResetTruster = AccountModel.defaultResetTruster
  ) {
    self.auth = auth
    self.local = local
    self.moveViews = moveViews
    self.enrolmentStore = enrolmentStore
    self.deviceKeyStore = deviceKeyStore
    self.joinAnchorStore = joinAnchorStore
    self.pinStore = pinStore
    self.localDeviceApprover = localDeviceApprover
    self.enrolmentRefresher = enrolmentRefresher
    self.resetTruster = resetTruster
    if worksSignedOut {
      auth.onRefusal { [weak self] token in Task { @MainActor in self?.signInExpired(refreshToken: token) } }
    }
  }

  /// Leaves a sign-in the cloud refused for this Mac's own sessions. A sign-in newer than the
  /// refused token stands.
  func signInExpired(refreshToken: String) {
    guard isSignedIn, let stored = auth.tokens, stored.refreshToken == refreshToken else { return }
    signOut()
    expiredSignIn = stored.environment
  }

  public static func accountScope(for tokens: CloudTokens) -> String? {
    if let subject = tokens.subject, !subject.isEmpty { return subject }
    let email = tokens.email.trimmingCharacters(in: .whitespacesAndNewlines)
    return email.isEmpty ? nil : email
  }

  public static func defaultEnrolmentRefresher(cloud: CloudBackend, tokens: CloudTokens) async throws -> RosterRead {
    guard let scope = accountScope(for: tokens) else { return .empty }
    let store = RosterStore(environment: tokens.environment)
    return try await cloud.verifiedRoster(store: store, userSubject: scope)
  }

  nonisolated public static func defaultResetTruster(
    tokens: CloudTokens,
    accountScope: String,
    pending: PendingRosterReset
  ) throws -> VerifiedRoster {
    try RosterStore(environment: tokens.environment)
      .trustReset(userSubject: accountScope, records: pending.records, resetHead: pending.reset.head)
      .roster
  }

  /// Trusts the pending reset once the person compared its fingerprint. The reset revoked this
  /// Mac, so it also forgets its device keys and enrols again as a new device.
  public func trustPendingReset() {
    guard let pending = pendingReset, isSignedIn, let tokens = activeTokens,
      let scope = Self.accountScope(for: tokens)
    else { return }
    let roster: VerifiedRoster
    do {
      roster = try resetTruster(tokens, scope, pending)
    } catch RosterError.unknownEntryKind {
      self.isRosterUpgradeRequired = true
      self.error = DeviceEnrolModel.upgradeMessage
      return
    } catch {
      self.error = "Couldn’t trust the reset. Check your connection, then try again."
      return
    }
    let keys = deviceKeyStore(tokens.environment)
    if let current = try? keys.load(),
      !roster.devices.contains(where: { $0.isActive && $0.id == current.deviceID })
    {
      try? keys.delete()
    }
    try? enrolmentStore.clear(environment: tokens.environment, accountScope: scope)
    pendingReset = nil
    isRosterUpgradeRequired = false
    enrolment = nil
    error = nil
    let cloud = makeCloudBackend(tokens: tokens, gate: .keyless)
    router.set(cloud)
    scheduleEnrolmentRefresh(cloud: cloud, tokens: tokens)
  }

  public func keyStore(for environment: CloudEnvironment) -> any DeviceKeyStore {
    deviceKeyStore(environment)
  }

  public func readVerifiedRoster(
    using cloud: CloudBackend,
    environment: CloudEnvironment,
    accountScope: String
  ) async throws -> RosterRead {
    guard isSignedIn,
      let tokens = activeTokens,
      tokens.environment == environment,
      Self.accountScope(for: tokens) == accountScope
    else { return .empty }
    return try await enrolmentRefresher(cloud, tokens)
  }

  private func resolvedGate(
    for candidate: DeviceEnrolment?,
    environment: CloudEnvironment
  ) throws -> (enrolment: DeviceEnrolment?, gate: CloudContentGate) {
    guard let candidate,
      let keys = try deviceKeyStore(environment).load(),
      keys.deviceID == candidate.deviceID
    else {
      return (nil, .keyless)
    }
    return (candidate, .enrolled(candidate, keys: keys))
  }

  private func makeCloudBackend(tokens: CloudTokens, gate: CloudContentGate) -> CloudBackend {
    guard let enrolment = gate.enrolment, let scope = Self.accountScope(for: tokens), !scope.isEmpty else {
      devices = nil
      return CloudBackend(environment: tokens.environment, auth: auth, contentGate: gate)
    }
    let baseCloud = CloudBackend(environment: tokens.environment, auth: auth, contentGate: gate)
    let refresher = enrolmentRefresher
    let custody = EnrolledDeviceCustody(
      enrolment: enrolment,
      keyStore: deviceKeyStore(tokens.environment),
      joinAnchorStore: joinAnchorStore,
      pinStore: pinStore,
      environment: tokens.environment,
      accountScope: scope,
      readRoster: {
        try await refresher(baseCloud, tokens)
      }
    )
    let (environment, anchors, pins) = (tokens.environment, joinAnchorStore, pinStore)
    devices = DeviceList(
      source: DeviceList.Source(
        roster: { try await refresher(baseCloud, tokens) }, deviceID: enrolment.deviceID,
        joinAnchor: { anchors.load(environment: environment, accountScope: scope) },
        pin: { try pins.load(computer: $0, environment: environment, accountScope: scope) },
        save: { try pins.save($0, computer: $1, environment: environment, accountScope: scope) },
        forget: { try pins.forget(computer: $0, environment: environment, accountScope: scope) }))
    return CloudBackend(
      environment: tokens.environment,
      auth: auth,
      contentGate: gate,
      sealedAttachCustody: custody
    )
  }

  /// The backend to start with: the cloud when a sign-in is stored, else the local daemon.
  public func initialBackend() -> any BossBackend {
    if let t = auth.tokens {
      state = .signedIn(email: t.email)
      name = t.name ?? ""
      activeTokens = t
      let stored = Self.accountScope(for: t).flatMap { enrolmentStore.load(environment: t.environment, accountScope: $0) }
      let resolved = (try? resolvedGate(for: stored, environment: t.environment)) ?? (nil, .keyless)
      enrolment = resolved.enrolment
      let cloud = makeCloudBackend(tokens: t, gate: resolved.gate)
      // Views saved here while signed out, before this Mac moved them on sign-in, go now.
      Task { [moveViews] in await moveViews(cloud) }
      scheduleEnrolmentRefresh(cloud: cloud, tokens: t)
      return cloud
    }
    activeTokens = nil
    enrolment = nil
    return local()
  }

  public func signIn(_ env: CloudEnvironment = .production) {
    error = nil
    wasDeleted = false
    flow?.cancel()
    flow = Task {
      do {
        let code = try await auth.startDeviceFlow(env)
        state = .waiting(code: code.userCode, url: code.verificationURL)
        #if os(macOS)
        // The iPhone app shows the page itself: iOS suspends an app that sends a person to Safari.
        Platform.open(code.verificationURL)
        #endif
        let t = try await auth.completeDeviceFlow(code, env)
        await adopt(t)
      } catch is CancellationError {
        state = .signedOut
      } catch {
        self.error = error.localizedDescription
        state = .signedOut
      }
    }
  }

  /// Drops a sign-in the cloud no longer renews and starts a fresh one on the same cloud.
  public func signInAgain() {
    let env = environment ?? .production
    signOut()
    signIn(env)
  }

  /// Shows the account `t` signed in to, then reads through it once this Mac's saved views have
  /// joined it. A sign-out while they move cancels the flow, and the cloud is never installed.
  func adopt(_ t: CloudTokens) async {
    state = .signedIn(email: t.email)
    name = t.name ?? ""
    activeTokens = t
    isRosterUpgradeRequired = false
    expiredSignIn = nil
    SessionSnapshot.clear()
    let stored = Self.accountScope(for: t).flatMap { enrolmentStore.load(environment: t.environment, accountScope: $0) }
    let resolved = (try? resolvedGate(for: stored, environment: t.environment)) ?? (nil, .keyless)
    enrolment = resolved.enrolment
    let cloud = makeCloudBackend(tokens: t, gate: resolved.gate)
    // Views saved here while signed out join the account before the list reads it.
    await moveViews(cloud)
    guard !Task.isCancelled else { return }
    router.set(cloud)
    scheduleEnrolmentRefresh(cloud: cloud, tokens: t)
  }

  func scheduleEnrolmentRefresh(cloud: CloudBackend, tokens: CloudTokens) {
    refreshTask?.cancel()
    refreshTask = Task { [weak self] in
      await self?.refreshEnrolment(cloud: cloud, tokens: tokens)
    }
  }

  /// Whether the sign-in a refresh started for is still the active one after an await.
  private func isStillSignedIn(environment: CloudEnvironment, accountScope: String) -> Bool {
    !Task.isCancelled && isSignedIn
      && activeTokens?.environment == environment
      && activeTokens.flatMap(Self.accountScope(for:)) == accountScope
  }

  func refreshEnrolment(cloud: CloudBackend, tokens: CloudTokens) async {
    guard let scope = Self.accountScope(for: tokens) else { return }
    let read: RosterRead
    do {
      read = try await enrolmentRefresher(cloud, tokens)
    } catch RosterError.unknownEntryKind {
      if isStillSignedIn(environment: tokens.environment, accountScope: scope) {
        isRosterUpgradeRequired = true
      }
      return
    } catch {
      return
    }
    guard isStillSignedIn(environment: tokens.environment, accountScope: scope) else { return }
    isRosterUpgradeRequired = false
    let keys: DeviceKeys?
    do {
      keys = try deviceKeyStore(tokens.environment).load()
    } catch {
      return
    }
    let roster: VerifiedRoster?
    switch read {
    case .empty:
      pendingReset = nil
      roster = nil
    case .pendingReset(let pending):
      // The reset revoked this Mac in the pending projection, so it fails closed until trusted.
      pendingReset = pending
      roster = pending.roster
    case .verified(let verified):
      pendingReset = nil
      roster = verified
    }
    let adopted: DeviceEnrolment?
    if let roster, let keys {
      do {
        adopted = try DeviceEnrolment.adopt(
          roster: roster,
          signingPub: keys.signingPublicKey,
          sealingPub: keys.sealingPublicKey
        )
      } catch {
        return
      }
    } else {
      adopted = nil
    }
    // A Mac this daemon admitted before the app pinned local approvals is enrolled with no anchor,
    // so no terminal opens; the daemon names itself over the local socket and fills the gap.
    if case .verified(let verified) = read, let adopted, let localDeviceApprover,
      joinAnchorStore.load(environment: tokens.environment, accountScope: scope) == nil
    {
      await DeviceEnrolment.anchorToLocalDaemon(
        roster: verified,
        deviceID: adopted.deviceID,
        daemon: localDeviceApprover,
        store: joinAnchorStore,
        environment: tokens.environment,
        accountScope: scope
      )
      guard isStillSignedIn(environment: tokens.environment, accountScope: scope) else { return }
    }
    guard adopted != enrolment else {
      devices?.show(read)
      return
    }
    if let adopted, let keys {
      try? enrolmentStore.save(adopted, environment: tokens.environment, accountScope: scope)
      enrolment = adopted
      router.set(makeCloudBackend(tokens: tokens, gate: .enrolled(adopted, keys: keys)))
      devices?.show(read)
    } else {
      try? enrolmentStore.clear(environment: tokens.environment, accountScope: scope)
      enrolment = nil
      router.set(makeCloudBackend(tokens: tokens, gate: .keyless))
    }
  }

  /// Stores a verified roster enrolment and installs an enrolled cloud gate on the active router
  /// when the signed-in account still matches `(environment, accountScope)`.
  public func enrolled(
    _ enrolment: DeviceEnrolment,
    environment: CloudEnvironment,
    accountScope: String
  ) {
    guard isSignedIn,
      let tokens = activeTokens,
      tokens.environment == environment,
      Self.accountScope(for: tokens) == accountScope
    else { return }
    let resolved: (enrolment: DeviceEnrolment?, gate: CloudContentGate)
    do {
      resolved = try resolvedGate(for: enrolment, environment: environment)
    } catch {
      return
    }
    refreshTask?.cancel()
    refreshTask = nil
    if let valid = resolved.enrolment {
      try? enrolmentStore.save(valid, environment: environment, accountScope: accountScope)
    } else {
      try? enrolmentStore.clear(environment: environment, accountScope: accountScope)
    }
    self.enrolment = resolved.enrolment
    router.set(makeCloudBackend(tokens: tokens, gate: resolved.gate))
  }

  public func cancel() {
    flow?.cancel()
    state = .signedOut
  }

  /// Renames the person through the cloud and keeps the stored name in step.
  public func rename(_ newName: String) async throws {
    let stored = try await router.current.renameUser(newName)
    name = stored
    try? auth.setName(stored)
  }

  /// Signs out of an account that no longer exists, and drops this device's keys for it.
  func forgetDeletedAccount() {
    if let environment { try? deviceKeyStore(environment).delete() }
    signOut()
    wasDeleted = true
  }

  public func signOut() {
    flow?.cancel()
    flow = nil
    refreshTask?.cancel()
    refreshTask = nil
    if let tokens = activeTokens ?? auth.tokens,
      let scope = Self.accountScope(for: tokens)
    {
      try? enrolmentStore.clear(environment: tokens.environment, accountScope: scope)
    }
    try? auth.signOut()
    activeTokens = nil
    enrolment = nil
    devices = nil
    pendingReset = nil
    isRosterUpgradeRequired = false
    name = ""
    SessionSnapshot.clear()
    state = .signedOut
    router.set(local())
  }
}
