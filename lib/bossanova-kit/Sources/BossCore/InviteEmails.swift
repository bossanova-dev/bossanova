import Foundation

/// The invite form's addresses, separated by commas, semicolons, spaces or new lines.
public enum InviteEmails {
  public struct NotAnAddress: LocalizedError, Equatable {
    public let entry: String
    public var errorDescription: String? { entry.isEmpty ? "Add at least one email address" : "\(entry) is not an email address" }
  }

  /// Every distinct address, lower-cased, in the order typed.
  public static func parse(_ text: String) throws(NotAnAddress) -> [String] {
    let entries = text.split { $0.isWhitespace || $0 == "," || $0 == ";" }.map { $0.lowercased() }
    if entries.isEmpty { throw NotAnAddress(entry: "") }
    if let bad = entries.first(where: { $0.wholeMatch(of: /[^@\s]+@[^@\s]+\.[^@\s]+/) == nil }) { throw NotAnAddress(entry: bad) }
    var seen: Set<String> = []
    return entries.filter { seen.insert($0).inserted }
  }
}
