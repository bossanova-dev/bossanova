import BossClient
import Foundation

/// Enrols this Mac without a trip to Settings: once per account, signing in starts a join request,
/// and this Mac's own bossd approves it when it is a trusted roster device. Otherwise Settings opens
/// on Security & access with the request live, for another device to approve.
extension AppModel {
  /// The enrol model for `account`'s current sign-in, made on first use and kept until the sign-in
  /// changes, so Settings shows the same live request the app started by itself. Requests travel
  /// through `cloud` unless a test hands in its own `transport`.
  public func deviceEnrolModel(
    account: AccountModel,
    cloud: CloudBackend,
    transport: (any DeviceJoinTransport)? = nil
  ) -> DeviceEnrolModel {
    let environment = account.environment ?? .production
    let scope = account.accountScope ?? ""
    let identity = "\(environment.name)|\(scope)"
    if let current = deviceEnrol, deviceEnrolIdentity == identity {
      return current
    }
    discardDeviceEnrol()
    let made = DeviceEnrolModel(
      transport: transport ?? cloud,
      rosterReader: { try await account.readVerifiedRoster(using: cloud, environment: environment, accountScope: scope) },
      deviceKeyStore: account.keyStore(for: environment),
      environment: environment,
      accountScope: scope,
      approvalBaseURL: webURL("devices/approve"),
      initialEnrolment: account.enrolment,
      localApprover: localDeviceApprover,
      drivesOwnPolling: true,
      letsNewDevicesIn: { [weak account] in
        await account?.letsNewDevicesIn(using: cloud, environment: environment, accountScope: scope) ?? false
      },
      onEnrolled: { [weak account] enrolment in
        account?.enrolled(enrolment, environment: environment, accountScope: scope)
      }
    )
    deviceEnrol = made
    deviceEnrolIdentity = identity
    return made
  }

  func discardDeviceEnrol() {
    deviceEnrol?.stopPolling()
    deviceEnrol?.cancelPendingTasks()
    deviceEnrol = nil
    deviceEnrolIdentity = nil
  }

  /// Follows the backend: each cloud sign-in that this Mac has not enrolled for gets one automatic
  /// enrolment, and signing out drops the request in flight.
  public func startAutomaticEnrolment() {
    guard autoEnrol == nil else { return }
    let router = router
    autoEnrol = Task { [weak self] in
      for await backend in router.values() {
        guard let self else { return }
        guard let cloud = backend as? CloudBackend else {
          self.discardDeviceEnrol()
          continue
        }
        await self.enrolAutomatically(cloud: cloud)
      }
    }
  }

  /// Asks the account's other devices to approve this Mac through the request Settings shows,
  /// unless one is already under way or this Mac is enrolled. The session list calls it when the
  /// cloud refuses this Mac as unapproved, which can happen long after the one automatic attempt.
  public func requestDeviceApproval(cloud: CloudBackend, transport: (any DeviceJoinTransport)? = nil) {
    guard let account, account.isSignedIn, account.enrolment == nil else { return }
    let enrol = deviceEnrolModel(account: account, cloud: cloud, transport: transport)
    if enrol.phase == .idle { enrol.start() }
  }

  static func autoEnrolKey(environment: CloudEnvironment, accountScope: String) -> String {
    "autoEnrolStarted.\(environment.name).\(accountScope)"
  }

  /// Starts this Mac's enrolment for the signed-in account once, after the account's own roster
  /// check has had its say. Whatever the outcome, Settings shows it; the person is sent there only
  /// when another device has to approve, so not while one of their computers lets this one in.
  func enrolAutomatically(cloud: CloudBackend, transport: (any DeviceJoinTransport)? = nil) async {
    guard let account, account.isSignedIn else { return }
    await account.refreshTask?.value
    if let enrolment = account.enrolment {
      deviceEnrol?.syncEnrolment(enrolment)
      return
    }
    guard let environment = account.environment, let scope = account.accountScope, !scope.isEmpty else { return }
    let key = Self.autoEnrolKey(environment: environment, accountScope: scope)
    guard !prefs.bool(forKey: key) else { return }
    let enrol = deviceEnrolModel(account: account, cloud: cloud, transport: transport)
    guard enrol.phase == .idle else { return }
    prefs.set(true, forKey: key)
    await enrol.beginRequest()
    if case .lettingIn = enrol.phase {
      // Not awaited here, where a sign-out or the backend that comes with being let in is next.
      Task { [weak self] in
        await enrol.waitWhileLettingIn()
        self?.askForApproval(of: enrol)
      }
    } else {
      askForApproval(of: enrol)
    }
  }

  private func askForApproval(of enrol: DeviceEnrolModel) {
    guard deviceEnrol === enrol else { return }
    switch enrol.phase {
    case .idle, .enrolled:
      return
    default:
      requestedSettingsPage = .security
      settingsOpenRequest += 1
    }
  }
}
