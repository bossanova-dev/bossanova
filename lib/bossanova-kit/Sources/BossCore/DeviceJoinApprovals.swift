import Foundation

/// A coarse, privacy-preserving geographic summary derived from a client IP address (DB-IP Lite).
/// Full IP addresses are never stored or transmitted.
public struct ApproximateLocation: Sendable, Hashable, Equatable {
  public var city: String
  public var region: String
  public var countryCode: String
  public var latitude: Double
  public var longitude: Double
  public var networkPrefix: String

  public init(
    city: String = "",
    region: String = "",
    countryCode: String = "",
    latitude: Double = 0,
    longitude: Double = 0,
    networkPrefix: String = ""
  ) {
    self.city = city
    self.region = region
    self.countryCode = countryCode
    self.latitude = latitude
    self.longitude = longitude
    self.networkPrefix = networkPrefix
  }

  /// Human-readable location text such as `"Near San Francisco, California, US"`, omitting empty
  /// or duplicated parts, or `nil` when no place parts are known.
  public var nearLabel: String? {
    var parts: [String] = []
    var seen: Set<String> = []
    for raw in [city, region, countryCode] {
      let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
      guard !trimmed.isEmpty else { continue }
      let key = trimmed.lowercased()
      if seen.insert(key).inserted {
        parts.append(trimmed)
      }
    }
    return parts.isEmpty ? nil : "Near " + parts.joined(separator: ", ")
  }

  public var hasCoordinates: Bool {
    latitude.isFinite
      && longitude.isFinite
      && (-90.0...90.0).contains(latitude)
      && (-180.0...180.0).contains(longitude)
      && (latitude != 0 || longitude != 0)
  }
}

public struct PendingDeviceJoin: Identifiable, Sendable, Hashable, Equatable {
  public var id: String
  public var requesterName: String
  public var requesterEmail: String
  public var deviceLabel: String
  public var deviceKind: String
  public var location: ApproximateLocation?
  public var isOtherUser: Bool
  public var organizationName: String
  public var expiresAt: Date?

  public init(
    id: String,
    requesterName: String = "",
    requesterEmail: String = "",
    deviceLabel: String = "",
    deviceKind: String = "",
    location: ApproximateLocation? = nil,
    isOtherUser: Bool = false,
    organizationName: String = "",
    expiresAt: Date? = nil
  ) {
    self.id = id
    self.requesterName = requesterName
    self.requesterEmail = requesterEmail
    self.deviceLabel = deviceLabel
    self.deviceKind = deviceKind
    self.location = location
    self.isOtherUser = isOtherUser
    self.organizationName = organizationName
    self.expiresAt = expiresAt
  }
}
