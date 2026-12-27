import Foundation

/// A trigger: it starts a session when an event arrives, an HTTP request signed with its secret
/// or a GitHub event on one of the organization's repositories.
public struct OrgTrigger: Identifiable, Sendable, Hashable {
  public enum Kind: Sendable, Hashable {
    case http(endpointPath: String)
    case github(eventTypes: [String])
  }

  public var id: String
  public var name: String
  public var isEnabled: Bool
  /// The catalog's type name, e.g. `http` or `github`.
  public var typeName: String
  public var kind: Kind
  public var repoOriginURL: String
  /// Set when something other than a person manages it, such as a sweep; edit it there.
  public var managedBy: String
  public var lastRun: TriggerRun?

  public init(
    id: String, name: String, isEnabled: Bool, typeName: String, kind: Kind, repoOriginURL: String,
    managedBy: String = "", lastRun: TriggerRun? = nil
  ) {
    self.id = id
    self.name = name
    self.isEnabled = isEnabled
    self.typeName = typeName
    self.kind = kind
    self.repoOriginURL = repoOriginURL
    self.managedBy = managedBy
    self.lastRun = lastRun
  }

  /// The type as a person reads it.
  public var typeLabel: String {
    switch typeName {
    case "github": "GitHub"
    case "http": "HTTP"
    default: typeName
    }
  }

  /// What starts it: its GitHub events by their catalog names, or the request.
  public func firesOn(eventNames: [String: String] = [:]) -> String {
    switch kind {
    case .http: "HTTP request"
    case .github(let events): events.map { eventNames[$0] ?? $0 }.joined(separator: ", ")
    }
  }
}

/// One received request or event and what was decided about it.
public struct TriggerRun: Identifiable, Sendable, Hashable {
  public enum Status: Int, Sendable, Hashable {
    case unknown = 0, accepted, filtered, duplicate, queued, skipped, launching, launched, failed

    public var label: String {
      switch self {
      case .unknown: "Unknown"
      case .accepted: "Accepted"
      case .filtered: "Filtered"
      case .duplicate: "Duplicate"
      case .queued: "Queued"
      case .skipped: "Skipped"
      case .launching: "Launching"
      case .launched: "Launched"
      case .failed: "Failed"
      }
    }

    public var intent: DisplayIntent {
      switch self {
      case .launched: .success
      case .accepted, .queued, .launching: .warning
      case .failed: .danger
      default: .muted
      }
    }
  }

  public var id: String
  public var status: Status
  public var reason: String
  public var eventType: String
  public var receivedAt: Date?
  public var sessionID: String
  public var daemonID: String
  public var attempts: Int
  public var errorDetail: String

  public init(
    id: String, status: Status, reason: String = "", eventType: String = "", receivedAt: Date? = nil,
    sessionID: String = "", daemonID: String = "", attempts: Int = 0, errorDetail: String = ""
  ) {
    self.id = id
    self.status = status
    self.reason = reason
    self.eventType = eventType
    self.receivedAt = receivedAt
    self.sessionID = sessionID
    self.daemonID = daemonID
    self.attempts = attempts
    self.errorDetail = errorDetail
  }

  /// The decision as a sentence. Known codes read as the web words them; an unknown one is shown
  /// raw, since the server documents the field as open-ended.
  public var reasonText: String { Self.reasonText(reason) }

  public static func reasonText(_ code: String) -> String {
    guard !code.isEmpty else { return "" }
    let parts = code.split(separator: ":", maxSplits: 1).map(String.init)
    guard let known = reasons[parts[0]] else { return code }
    return parts.count > 1 && !parts[1].isEmpty ? "\(known) (\(parts[1]))" : known
  }

  static let reasons: [String: String] = [
    "matched": "Matched every filter",
    "filter_mismatch": "A filter did not match",
    "cooldown": "Inside the cooldown window",
    "prior_session_running": "The previous session is still running",
    "prior_session_stop_failed": "The previous session could not be stopped; retrying",
    "duplicate_delivery": "Repeat of an earlier delivery",
    "duplicate_idempotency_key": "Repeat of an earlier idempotency key",
    "placement_unavailable": "The chosen computer is offline",
    "daemon_unsupported": "The computer is too old to launch triggers",
    "trigger_disabled": "The trigger is disabled",
    "entitlement_inactive": "Your plan does not include triggers",
    "test_dry_run": "Dry run: nothing was launched",
    "scope_revoked": "The repository or GitHub App installation was removed",
    "gated": "Gate script said no work",
    "gate_failed": "The gate script could not run",
    "gate_invalid": "The computer rejected the gate script",
    "gate_timeout": "The computer did not answer the gate request",
  ]
}
