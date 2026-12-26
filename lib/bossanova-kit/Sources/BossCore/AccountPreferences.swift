import Foundation

/// Light, dark, or following the system.
public enum AppTheme: String, Sendable, CaseIterable, Codable {
  case system, light, dark

  public var label: String {
    switch self {
    case .system: "System"
    case .light: "Light"
    case .dark: "Dark"
    }
  }
}

/// The preferences a signed-in person keeps with their account, shared with the web: the
/// interface theme, what a session opens on, the sessions layout, whether idle sessions show, and
/// the pinned session actions.
public struct AccountPreferences: Sendable, Equatable {
  public var theme: AppTheme
  public var opensOnReviewPage: Bool
  public var layout: SessionsLayout
  public var showIdle: Bool
  public var pinnedActions: [String]
  /// Notify about sessions in every organization, not only the one being viewed.
  public var isNotifyAllOrgs: Bool
  /// How the Sessions page groups and draws sub-sessions; nil where nothing is stored this app can
  /// read.
  public var grouping: ListGrouping?
  public var subSessions: SubSessions?
  /// False until the person first saved a preference on any device; the server then answers its
  /// defaults, which a Mac with its own choices does not adopt.
  public var isSaved: Bool

  public init(
    theme: AppTheme = .system, opensOnReviewPage: Bool = true, layout: SessionsLayout = .board, showIdle: Bool = true,
    pinnedActions: [String] = [], isNotifyAllOrgs: Bool = true, isSaved: Bool = false, grouping: ListGrouping? = nil,
    subSessions: SubSessions? = nil
  ) {
    self.theme = theme
    self.opensOnReviewPage = opensOnReviewPage
    self.layout = layout
    self.showIdle = showIdle
    self.pinnedActions = pinnedActions
    self.isNotifyAllOrgs = isNotifyAllOrgs
    self.isSaved = isSaved
    self.grouping = grouping
    self.subSessions = subSessions
  }
}

/// A change to some account preferences; nil fields are left as stored.
public struct PreferencesPatch: Sendable, Equatable {
  public var theme: AppTheme?
  public var opensOnReviewPage: Bool?
  public var layout: SessionsLayout?
  public var showIdle: Bool?
  public var pinnedActions: [String]?
  public var isNotifyAllOrgs: Bool?
  public var grouping: ListGrouping?
  public var subSessions: SubSessions?

  public init(
    theme: AppTheme? = nil, opensOnReviewPage: Bool? = nil, layout: SessionsLayout? = nil, showIdle: Bool? = nil,
    pinnedActions: [String]? = nil, isNotifyAllOrgs: Bool? = nil, grouping: ListGrouping? = nil,
    subSessions: SubSessions? = nil
  ) {
    self.theme = theme
    self.opensOnReviewPage = opensOnReviewPage
    self.layout = layout
    self.showIdle = showIdle
    self.pinnedActions = pinnedActions
    self.isNotifyAllOrgs = isNotifyAllOrgs
    self.grouping = grouping
    self.subSessions = subSessions
  }

  public func applied(to p: AccountPreferences) -> AccountPreferences {
    var p = p
    if let theme { p.theme = theme }
    if let opensOnReviewPage { p.opensOnReviewPage = opensOnReviewPage }
    if let layout { p.layout = layout }
    if let showIdle { p.showIdle = showIdle }
    if let pinnedActions { p.pinnedActions = pinnedActions }
    if let isNotifyAllOrgs { p.isNotifyAllOrgs = isNotifyAllOrgs }
    if let grouping { p.grouping = grouping }
    if let subSessions { p.subSessions = subSessions }
    p.isSaved = true
    return p
  }
}
