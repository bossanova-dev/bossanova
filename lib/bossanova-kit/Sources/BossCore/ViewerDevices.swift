import Foundation

/// A browser as this machine's daemon sees it: a request relayed from the registry, or one it has
/// approved. bossd computes the fingerprint itself from the keys it read, so it is the one to
/// compare the browser's against.
public struct LocalViewerDevice: Identifiable, Sendable, Hashable {
  public var id: String
  public var label: String
  public var fingerprint: String
  public var isApproved: Bool
  public var approvedAt: Date?
  public var hasSigningKey: Bool

  public init(
    id: String, label: String, fingerprint: String, isApproved: Bool = false, approvedAt: Date? = nil, hasSigningKey: Bool = true
  ) {
    self.id = id
    self.label = label
    self.fingerprint = fingerprint
    self.isApproved = isApproved
    self.approvedAt = approvedAt
    self.hasSigningKey = hasSigningKey
  }
}

/// A browser the person registered with their account, which is not an approval.
public struct ViewerDevice: Identifiable, Sendable, Hashable {
  public var id: String
  public var label: String
  public var createdAt: Date?

  public init(id: String, label: String, createdAt: Date? = nil) {
    self.id = id
    self.label = label
    self.createdAt = createdAt
  }
}

/// Whether this machine's daemon can approve browsers, and the fingerprint they confirm it by.
public struct ViewerDeviceStatus: Sendable, Hashable {
  public var daemonFingerprint: String
  public var isAvailable: Bool

  public init(daemonFingerprint: String = "", isAvailable: Bool = false) {
    self.daemonFingerprint = daemonFingerprint
    self.isAvailable = isAvailable
  }
}

/// Fingerprints as `XXXX-XXXX-XXXX-XXXX`, compared the way bossd compares them.
public enum ViewerFingerprint {
  public static let length = 16

  /// Upper-cased with whitespace and dashes gone. bossd ignores case and dashes, so the grouped
  /// form of this compares there exactly as here.
  public static func normalized(_ text: String) -> String {
    String(text.uppercased().filter { !$0.isWhitespace && $0 != "-" })
  }

  /// In fours, as the browser shows it, so a person typing it can see where they are.
  public static func grouped(_ text: String) -> String {
    let n = Array(normalized(text))
    return stride(from: 0, to: n.count, by: 4).map { String(n[$0..<min($0 + 4, n.count)]) }.joined(separator: "-")
  }

  /// Whether the person has typed a whole fingerprint.
  public static func isComplete(_ text: String) -> Bool { normalized(text).count == length }

  /// Whether what the person typed is the fingerprint bossd computed. Nothing typed never matches.
  public static func matches(typed: String, expected: String) -> Bool {
    let t = normalized(typed)
    return !t.isEmpty && t == normalized(expected)
  }
}

/// One browser on the Viewer devices section.
public struct ViewerDeviceRow: Identifiable, Sendable, Hashable {
  public var device: LocalViewerDevice
  /// When it was registered with the account, where the account could be read.
  public var pairedAt: Date?
  /// Whether the account still has it registered, so removing it there has something to delete.
  public var isOnAccount: Bool

  public init(device: LocalViewerDevice, pairedAt: Date? = nil, isOnAccount: Bool = false) {
    self.device = device
    self.pairedAt = pairedAt
    self.isOnAccount = isOnAccount
  }

  public var id: String { device.id }
  public var title: String { device.label.isEmpty ? "Unnamed browser" : device.label }
  /// Removing undoes this machine's approval, the account's registration, or both; a request the
  /// account no longer has and this machine never approved leaves nothing to remove.
  public var canRemove: Bool { device.isApproved || isOnAccount }
}

/// The browsers waiting for this machine's approval, then those it approved, each by name.
public struct ViewerDeviceList: Sendable, Hashable {
  public var pending: [ViewerDeviceRow]
  public var approved: [ViewerDeviceRow]

  /// `account` is nil where the account cannot be read, such as signed out: then nothing is known
  /// to be registered, and only this machine's own approvals can be removed.
  public init(local: [LocalViewerDevice], account: [ViewerDevice]?) {
    let registered = Dictionary((account ?? []).map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
    let rows = local.map { d in
      ViewerDeviceRow(device: d, pairedAt: registered[d.id]?.createdAt, isOnAccount: registered[d.id] != nil)
    }
    .sorted { a, b in
      let order = a.title.localizedStandardCompare(b.title)
      return order == .orderedSame ? a.id < b.id : order == .orderedAscending
    }
    pending = rows.filter { !$0.device.isApproved }
    approved = rows.filter(\.device.isApproved)
  }

  public var isEmpty: Bool { pending.isEmpty && approved.isEmpty }
}
