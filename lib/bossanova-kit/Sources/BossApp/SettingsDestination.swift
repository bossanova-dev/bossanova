/// A page of Settings, as either app opens it.
public enum SettingsDestination: Hashable, Sendable {
  case preferences, profile, devices, security, notifications, account, views, sessionActions, machines, repositories, scheduler, agentAccounts
  /// The downloaded Mac app's own updates.
  case updates
  case newOrganization
  case org(String, String)
}
