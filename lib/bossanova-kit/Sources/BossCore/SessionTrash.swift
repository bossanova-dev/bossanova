import Foundation

/// One organization a read across organizations could not reach, in the server's words.
public struct OrganizationReadFailure: Sendable, Equatable, Hashable, Identifiable {
  /// The organization's id.
  public var id: String
  /// Its display name, which the server vets as safe to show; empty when it could not tell.
  public var name: String
  public var reason: String

  public init(id: String, name: String = "", reason: String = "") {
    self.id = id
    self.name = name
    self.reason = reason
  }

  /// The name, or the id where the server had none.
  public var displayName: String { name.isEmpty ? id : name }
}

/// The Trash as a backend reads it: the caller's own archived sessions, newest first, and the
/// organizations whose sessions or machines could not be read.
public struct TrashedSessions: Sendable, Equatable {
  public var sessions: [Session]
  public var unread: [OrganizationReadFailure]

  public init(sessions: [Session] = [], unread: [OrganizationReadFailure] = []) {
    self.sessions = sessions
    self.unread = unread
  }
}

/// A restored session, and the setup script's failure where it failed: the session is back
/// either way, but may be missing what the script installs.
public struct RestoredSession: Sendable, Equatable {
  public var session: Session
  public var setupError: String

  public init(session: Session, setupError: String = "") {
    self.session = session
    self.setupError = setupError
  }
}

/// The Trash page's rules (services/web/src/features/sessions/hooks/useSessionTrash.ts and
/// pages/SessionTrash.tsx).
public enum SessionTrash {
  /// The archived sessions on the caller's own machines, most recently archived first. A shared
  /// organization shows a teammate's archived sessions too, but only that teammate can restore or
  /// delete them, and Empty trash reaches only the caller's machines.
  public static func listed(_ sessions: [Session], ownMachines: Set<String>) -> [Session] {
    sessions
      .filter { $0.archivedAt != nil && ownMachines.contains($0.daemonID) }
      .sorted { ($0.archivedAt ?? .distantPast) > ($1.archivedAt ?? .distantPast) }
  }

  /// One failure per organization, the first kept: a failed organization often fails both the
  /// sessions read and the machines read.
  public static func onePerOrganization(_ failures: [OrganizationReadFailure]) -> [OrganizationReadFailure] {
    var seen = Set<String>()
    return failures.filter { seen.insert($0.id).inserted }
  }

  /// "1 archived session", "3 archived sessions".
  public static func count(_ n: Int) -> String { "\(n) archived \(n == 1 ? "session" : "sessions")" }

  /// A row's line under its name: the repository, the PR and when it was archived.
  public static func description(_ s: Session, now: Date) -> String {
    let parts = [s.repoDisplayName, s.prNumber.map { "PR #\($0)" } ?? "", "archived \(RelativeTime.ago(s.archivedAt, now: now))", s.autoArchiveReason?.note ?? ""]
    return parts.filter { !$0.isEmpty }.joined(separator: " · ")
  }

  /// The name a row, its buttons and its confirm use: the title, else the id.
  public static func name(_ s: Session) -> String { s.title.isEmpty ? s.id : s.title }

  /// Empty trash deletes in every organization, so it waits until each one's archived sessions
  /// are listed and counted in its confirm, and while another action runs.
  public static func canEmpty(isBusy: Bool, unread: [OrganizationReadFailure]) -> Bool { !isBusy && unread.isEmpty }

  /// The partial-list notice's lead sentence (features/organizations OrganizationReadFailureNotice),
  /// or nil when every organization was read.
  public static func notice(_ failures: [OrganizationReadFailure], subject: String) -> String? {
    guard let only = failures.first else { return nil }
    let from = failures.count == 1 ? only.displayName : "\(failures.count) organizations"
    return "\(subject) from \(from) could not be loaded, so this list is incomplete."
  }

  /// The notice's lines under its lead: one failure's reason alone, or each organization's name
  /// and reason.
  public static func noticeDetail(_ failures: [OrganizationReadFailure]) -> [String] {
    if failures.count == 1 { return failures[0].reason.isEmpty ? [] : [failures[0].reason] }
    return failures.map { $0.reason.isEmpty ? $0.displayName : "\($0.displayName): \($0.reason)" }
  }
}
