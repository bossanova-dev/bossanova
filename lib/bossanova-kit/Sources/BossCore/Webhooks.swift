import Foundation

/// An organization's session webhook: an HTTPS endpoint bosso posts session events to, signed with
/// its secret.
public struct OrgWebhook: Identifiable, Sendable, Hashable {
  public var id: String
  public var url: String
  public var description: String
  public var eventTypes: [String]
  public var isEnabled: Bool
  public var format: String
  public var managedBy: String
  /// Its creator is no longer an owner, so its URL is withheld and it can only be turned off or
  /// deleted.
  public var isRetireOnly: Bool

  public init(
    id: String, url: String, description: String = "", eventTypes: [String] = [], isEnabled: Bool = true,
    format: String = "", managedBy: String = "", isRetireOnly: Bool = false
  ) {
    self.id = id
    self.url = url
    self.description = description
    self.eventTypes = eventTypes
    self.isEnabled = isEnabled
    self.format = format
    self.managedBy = managedBy
    self.isRetireOnly = isRetireOnly
  }

  /// The endpoint without its `https://`, or, when it is withheld, the description and id so two
  /// such webhooks never share a name.
  public var endpointName: String {
    guard isRetireOnly else { return url.hasPrefix("https://") ? String(url.dropFirst(8)) : url }
    let d = description.trimmingCharacters(in: .whitespaces)
    return d.isEmpty ? "URL hidden (\(id))" : "\(d) (URL hidden, \(id))"
  }

  /// What it is listed by: its description, else its endpoint.
  public var title: String {
    let d = description.trimmingCharacters(in: .whitespaces)
    return d.isEmpty ? endpointName : d
  }

  public var sortedEventTypes: [String] { eventTypes.sorted() }

  public static let retireOnlyExplanation =
    "Its creator is no longer an organization owner, so its URL is hidden and it can only be disabled or deleted."
}

/// One event bosso sent, or is sending, to a webhook.
public struct WebhookDelivery: Identifiable, Sendable, Hashable {
  public var id: String
  public var eventType: String
  public var isTest: Bool
  /// The wire status: pending, in_flight, succeeded, failed or cancelled.
  public var status: String
  public var attempts: Int
  public var lastResponseCode: Int?
  public var lastError: String
  public var createdAt: Date?

  public init(
    id: String, eventType: String, isTest: Bool = false, status: String, attempts: Int = 0,
    lastResponseCode: Int? = nil, lastError: String = "", createdAt: Date? = nil
  ) {
    self.id = id
    self.eventType = eventType
    self.isTest = isTest
    self.status = status
    self.attempts = attempts
    self.lastResponseCode = lastResponseCode
    self.lastError = lastError
    self.createdAt = createdAt
  }

  /// The status as the web words it; a value this build does not know reads as Unknown.
  public var statusLabel: String {
    switch status {
    case "pending": "Pending"
    case "in_flight": "Sending"
    case "succeeded": "Delivered"
    case "failed": "Failed"
    case "cancelled": "Cancelled"
    default: "Unknown"
    }
  }

  public var statusIntent: DisplayIntent {
    switch status {
    case "pending", "in_flight": .warning
    case "succeeded": .success
    case "failed": .danger
    default: .muted
    }
  }

  /// The last attempt's HTTP status, or "No response" when it never got one.
  public var responseText: String { lastResponseCode.map(String.init) ?? "No response" }
}
