import Foundation

/// An organization's hourly note-write quota, as the web's notes page tells it
/// (services/web/src/features/notes/lib/organizationNotes.ts). The page leads with how much is
/// spent; a write the server refuses for the spent quota says so, with when it resets. Like the
/// web, nothing is disabled at the limit: the server decides, and its refusal is the message.
public struct NoteQuota: Sendable, Equatable, Codable {
  public var hourlyLimit: Int
  public var usedCount: Int
  /// When the used count resets, the top of the next UTC hour.
  public var resetsAt: Date?

  public init(hourlyLimit: Int, usedCount: Int, resetsAt: Date? = nil) {
    self.hourlyLimit = hourlyLimit
    self.usedCount = usedCount
    self.resetsAt = resetsAt
  }

  public var isSpent: Bool { usedCount >= hourlyLimit }

  /// The page's lede.
  public var usage: String { "\(usedCount) of \(hourlyLimit) note writes used this hour." }

  /// Where a write was refused: the usage, and the reset as a 24-hour local time.
  public func exhaustedMessage(timeZone: TimeZone = .current) -> String {
    guard let resetsAt else { return usage }
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = timeZone
    let c = calendar.dateComponents([.hour, .minute], from: resetsAt)
    return "\(usage) The limit resets at \(String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0))."
  }
}

/// A note write the server refused because the organization's quota for this hour is spent.
public struct NoteQuotaExceeded: Error, LocalizedError, Equatable, Sendable {
  public var quota: NoteQuota

  public init(quota: NoteQuota) { self.quota = quota }

  public var errorDescription: String? { quota.exhaustedMessage() }
}
