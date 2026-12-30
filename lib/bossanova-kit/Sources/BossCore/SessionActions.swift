import Foundation

/// Every session action a person can pin beside the session's More actions menu. A pinned action
/// shows only on sessions it applies to; the rest stay in the menu. The ids and their order are the
/// web's (`features/personal/lib/sessionActions.ts`), since signed-in pins are shared with it.
public enum SessionAction: String, CaseIterable, Identifiable, Sendable, Codable {
  case proof, chat, terminal, stopchat, serve, details, sendback, merge, resume, pauserepair, github, linear, copy, rename,
    labels, orchestrator, move, history, chattrash, snooze, archive

  public enum Kind: Sendable { case view, toggle, act }

  public var id: String { rawValue }

  public var label: String {
    switch self {
    case .proof: "Review page"
    case .chat: "Chats"
    case .terminal: "Terminal"
    case .stopchat: "Stop agent…"
    case .serve: "Services"
    case .details: "Details panel"
    case .sendback: "Send back"
    case .merge: "Merge"
    case .resume: "Resume the run"
    case .pauserepair: "Pause automatic repair"
    case .github: "Open pull request"
    case .linear: "Open ticket"
    case .copy: "Copy link"
    case .rename: "Rename session"
    case .labels: "Labels…"
    case .orchestrator: "Make orchestrator"
    case .move: "Move to another computer…"
    case .history: "History"
    case .chattrash: "Chat trash"
    case .snooze: "Not now, until it changes"
    case .archive: "Archive"
    }
  }

  /// The web's icon for the action, by its name in services/web/src/shared/ui/iconParts.ts, as
  /// services/web/src/features/personal/lib/sessionActions.ts pairs them.
  public var icon: String {
    switch self {
    case .proof: "proof"
    case .chat: "chat"
    case .terminal: "terminal"
    case .stopchat: "stop"
    case .serve: "play"
    case .details: "panel"
    case .sendback: "sendback"
    case .merge: "merge"
    case .resume: "bolt"
    case .pauserepair: "pause"
    case .github: "pr"
    case .linear: "ticket"
    case .copy: "link"
    case .rename: "pencil"
    case .labels: "tag"
    case .orchestrator: "bolt"
    case .move: "computer"
    case .history: "history"
    case .chattrash: "trash"
    case .snooze: "belloff"
    case .archive: "archive"
    }
  }

  public var kind: Kind {
    switch self {
    case .proof, .chat, .terminal: .view
    case .details: .toggle
    default: .act
    }
  }

  /// The bare key that runs the action on the open session (the web's SESSION_TOOL_KEYS). The key
  /// handler, ⋯'s key chips and the shortcuts sheet all read it. Stop agent has none: with a chat
  /// on screen, letters are typed into it.
  public var key: String {
    switch self {
    case .proof: "1"
    case .chat: "2"
    case .terminal: "3"
    case .serve: "p"
    case .details: "d"
    case .sendback: "s"
    case .merge: "m"
    case .resume: "r"
    case .pauserepair, .stopchat: ""
    case .github: "g"
    case .linear: "i"
    case .copy: "y"
    case .rename: "e"
    case .labels: "l"
    case .orchestrator: "o"
    case .move: "w"
    case .history: "h"
    case .chattrash: "t"
    case .snooze: "z"
    case .archive: "a"
    }
  }

  /// The action a bare key runs on the open session.
  public init?(key: String) {
    guard !key.isEmpty, let action = Self.allCases.first(where: { $0.key == key }) else { return nil }
    self = action
  }

  /// What the action does, as the Session actions settings describe it.
  public var effect: String {
    if self == .stopchat { return "Runs on the open chat" }
    return switch kind {
    case .view: "Switches what the session shows"
    case .toggle: "Shows or hides the details panel"
    case .act: "Runs on the open session"
    }
  }

  /// The web's pins for an account that has chosen none (services/web/src/features/personal/lib/preferences.ts).
  public static let defaultPins = ["proof", "chat", "serve", "details", "merge"]

  /// Pins or unpins one action, keeping the catalogue's order. Ids only the web knows stay, at the end.
  public static func toggle(_ pinned: [String], _ action: SessionAction, on: Bool) -> [String] {
    var set = Set(pinned)
    if on { set.insert(action.id) } else { set.remove(action.id) }
    return allCases.map(\.id).filter(set.contains) + pinned.filter { SessionAction(rawValue: $0) == nil }
  }

  /// The pinned actions, in catalogue order. Ids from a newer web are ignored.
  public static func pinned(_ ids: [String]) -> [SessionAction] {
    let set = Set(ids)
    return allCases.filter { set.contains($0.id) }
  }
}

/// Where a session's pull request and ticket live, by their link's host (the web's
/// features/sessions/lib/linkProviders.ts). Each entry names its provider and its mark, so the
/// link actions read "Open on GitHub" or "Open in Linear"; a host not listed gets the generic
/// words and icon. A new git host or tracker is one more row.
public struct LinkProvider: Sendable, Equatable {
  public let host: String
  public let name: String
  /// The web icon's name, as SessionAction.icon names icons.
  public let icon: String

  /// Git hosts a pull request can live on.
  public static let forges = [LinkProvider(host: "github.com", name: "GitHub", icon: "github")]
  /// Trackers a ticket can live in.
  public static let trackers = [
    LinkProvider(host: "linear.app", name: "Linear", icon: "linear"),
    LinkProvider(host: "sentry.io", name: "Sentry", icon: "ticket"),
  ]

  /// The provider a link's host belongs to, a subdomain included.
  public static func of(_ url: URL?, in providers: [LinkProvider]) -> LinkProvider? {
    guard let host = url?.host?.lowercased() else { return nil }
    return providers.first { host == $0.host || host.hasSuffix(".\($0.host)") }
  }
}

extension SessionAction {
  /// The action's words for this session: the link actions name where they lead, and the
  /// orchestrator action says which way it toggles.
  public func label(for s: Session) -> String {
    switch self {
    case .pauserepair: s.isRepairPaused ? "Resume automatic repair" : label
    case .orchestrator: s.isOrchestrator ? "Remove orchestrator" : label
    case .github: LinkProvider.of(s.prLink, in: LinkProvider.forges).map { "Open on \($0.name)" } ?? label
    case .linear: LinkProvider.of(s.trackerLink, in: LinkProvider.trackers).map { "Open in \($0.name)" } ?? label
    default: label
    }
  }

  /// The action's icon for this session: a link action draws its provider's mark.
  public func icon(for s: Session) -> String {
    switch self {
    case .pauserepair: s.isRepairPaused ? "play" : icon
    case .github: LinkProvider.of(s.prLink, in: LinkProvider.forges)?.icon ?? icon
    case .linear: LinkProvider.of(s.trackerLink, in: LinkProvider.trackers)?.icon ?? icon
    default: icon
    }
  }
}

/// A pull request a link names, as a review page's stacked parent links it: the review app's
/// `/review/owner/name/pr` route, or the PR on its git host.
public struct PullRequestRef: Sendable, Equatable {
  public let repo: String
  public let number: Int

  public init?(_ url: URL?) {
    guard let url, url.scheme == "https" else { return nil }
    let parts = url.path.split(separator: "/").map(String.init)
    let isReview = parts.count == 4 && parts[0] == "review"
    let isForge = parts.count == 4 && parts[2] == "pull" && LinkProvider.of(url, in: LinkProvider.forges) != nil
    guard isReview || isForge, let number = Int(parts[3]), number > 0 else { return nil }
    repo = isReview ? "\(parts[1])/\(parts[2])" : "\(parts[0])/\(parts[1])"
    self.number = number
  }

  /// The PR on GitHub, for a reader with no session for it (the web's pullRequestUrl).
  public var forgeURL: URL? { URL(string: "https://github.com/\(repo)/pull/\(number)") }

  /// The session working on this PR, if one of `sessions` is.
  public func session(in sessions: [Session]) -> Session? {
    sessions.first { s in
      s.prNumber == number && Repository.key(originURL: s.repoOriginURL).lowercased().hasSuffix("/" + repo.lowercased())
    }
  }
}
