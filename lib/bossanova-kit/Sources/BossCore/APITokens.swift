import Foundation

/// A personal API token, scoped to one organization.
public struct APIToken: Identifiable, Sendable, Hashable {
  public var id: String
  public var name: String
  public var organizationID: String
  public var organizationName: String
  public var permissions: [String]
  public var expiresAt: Date?
  public var revokedAt: Date?

  public init(
    id: String, name: String, organizationID: String, organizationName: String = "", permissions: [String] = [],
    expiresAt: Date? = nil, revokedAt: Date? = nil
  ) {
    self.id = id
    self.name = name
    self.organizationID = organizationID
    self.organizationName = organizationName
    self.permissions = permissions
    self.expiresAt = expiresAt
    self.revokedAt = revokedAt
  }

  public var isRevoked: Bool { revokedAt != nil }

  /// "Acme · read only · expires Feb 14", as the web describes a token.
  public func summary(now: Date, calendar: Calendar = .current) -> String {
    let access = permissions.allSatisfy { $0.hasSuffix(":read") } ? "read only" : "read and write"
    var expiry = "never expires"
    if let at = expiresAt {
      var style = Date.FormatStyle.dateTime.month(.abbreviated).day()
      style.timeZone = calendar.timeZone
      expiry = "\(at <= now ? "expired" : "expires") \(at.formatted(style))"
    }
    return [organizationName.isEmpty ? organizationID : organizationName, access, expiry].joined(separator: " · ")
  }
}

/// A permission a token can carry.
public struct PermissionSpec: Sendable, Hashable {
  public var slug: String
  public var isReadOnly: Bool

  public init(slug: String, isReadOnly: Bool) {
    self.slug = slug
    self.isReadOnly = isReadOnly
  }
}

/// What a new token may do: everything the person holds in the organization, or only reading.
public enum TokenAccess: String, CaseIterable, Sendable {
  case full, read

  public var label: String {
    switch self {
    case .full: "Full access"
    case .read: "Read only"
    }
  }

  /// The permissions the preset grants from those held.
  public func grant(_ held: [PermissionSpec]) -> [String] {
    held.filter { self == .full || $0.isReadOnly }.map(\.slug)
  }

  /// What the person holds in an organization: an owner holds every permission; anyone else what
  /// the server reports as effective.
  public static func held(all: [PermissionSpec], effective: [String], isOwner: Bool) -> [PermissionSpec] {
    if isOwner { return all }
    let set = Set(effective)
    return all.filter { set.contains($0.slug) }
  }
}

public enum TokenExpiry: String, CaseIterable, Sendable {
  case days30, days90, year, never

  public var label: String {
    switch self {
    case .days30: "In 30 days"
    case .days90: "In 90 days"
    case .year: "In 1 year"
    case .never: "Never"
    }
  }

  public func date(from now: Date) -> Date? {
    switch self {
    case .days30: now.addingTimeInterval(30 * 86_400)
    case .days90: now.addingTimeInterval(90 * 86_400)
    case .year: now.addingTimeInterval(365 * 86_400)
    case .never: nil
    }
  }
}
