import Foundation

// The sidebar's quick filters and favorites (services/web/src/features/sessions/lib/quickFilters.ts
// and sessionViews.ts). Organization, machine and repository picks combine; a favorite names a
// combination as `quick:org=…&daemon=…&repo=…`, or a built-in view as `builtin:needs`.

public struct QuickSelection: Sendable, Hashable, Codable {
  public var organization: String?
  public var machine: String?
  public var repository: String?

  public init(organization: String? = nil, machine: String? = nil, repository: String? = nil) {
    self.organization = organization
    self.machine = machine
    self.repository = repository
  }

  public var isEmpty: Bool { organization == nil && machine == nil && repository == nil }

  /// The picks a filter makes (the web's `quickSelectionOf`): each of organization, machine and
  /// repository picked on its own, not negated. The sidebar lights these rows.
  public init(filter: FacetFilter) {
    func one(_ facet: SessionFacet) -> String? {
      guard let values = filter.selection[facet], values.count == 1, !filter.negated.contains(facet) else { return nil }
      return values.first
    }
    self.init(organization: one(.organization), machine: one(.machine), repository: one(.repository))
  }

  /// The filter that shows these picks, as picking a quick filter starts All sessions afresh.
  public var filter: FacetFilter {
    var f = FacetFilter()
    for (facet, value) in [(SessionFacet.organization, organization), (.machine, machine), (.repository, repository)] {
      if let value { f.toggle(facet, value) }
    }
    return f
  }

  public func matches(_ s: Session) -> Bool {
    if let o = organization, s.organizationID != o { return false }
    if let m = machine, s.daemonID != m { return false }
    if let r = repository, Repository.key(originURL: s.repoOriginURL) != r { return false }
    return true
  }

  /// The favorite target, keys in the web's order, or nil when nothing is picked. Values are
  /// form-encoded exactly as the web's `URLSearchParams` writes them, because targets are
  /// compared as strings.
  public var target: String? {
    let pairs = [("org", organization), ("daemon", machine), ("repo", repository)].compactMap { k, v in
      v.map { "\(k)=\(Self.formEncode($0))" }
    }
    return pairs.isEmpty ? nil : "quick:" + pairs.joined(separator: "&")
  }

  /// `application/x-www-form-urlencoded`, as URLSearchParams serialises: letters, digits and
  /// `*-._` stay, a space becomes `+`, every other byte is `%XX`.
  static func formEncode(_ s: String) -> String {
    var out = ""
    for b in s.utf8 {
      switch b {
      case UInt8(ascii: "a")...UInt8(ascii: "z"), UInt8(ascii: "A")...UInt8(ascii: "Z"),
        UInt8(ascii: "0")...UInt8(ascii: "9"), UInt8(ascii: "*"), UInt8(ascii: "-"), UInt8(ascii: "."),
        UInt8(ascii: "_"):
        out.append(Character(UnicodeScalar(b)))
      case UInt8(ascii: " "): out.append("+")
      default: out += String(format: "%%%02X", b)
      }
    }
    return out
  }

  static func formDecode(_ s: Substring) -> String {
    (s.replacingOccurrences(of: "+", with: " ").removingPercentEncoding) ?? String(s)
  }

  public init?(target: String) {
    guard target.hasPrefix("quick:") else { return nil }
    var values: [String: String] = [:]
    for pair in target.dropFirst("quick:".count).split(separator: "&") {
      let kv = pair.split(separator: "=", maxSplits: 1)
      guard kv.count == 2 else { continue }
      values[Self.formDecode(kv[0])] = Self.formDecode(kv[1])
    }
    self.init(organization: values["org"], machine: values["daemon"], repository: values["repo"])
    if isEmpty { return nil }
  }
}

/// A built-in view of Sessions.
public enum BuiltinView: String, Sendable, CaseIterable, Codable {
  case all, needs, working

  public var label: String {
    switch self {
    case .all: "All sessions"
    case .needs: "Needs you"
    case .working: "Working"
    }
  }

  public var target: String { "builtin:\(rawValue)" }

  /// The view's own filter, as the web defines its built-in views: Needs you is every session
  /// that needs anything, an orchestrator's question included, so it lists what the Needs you
  /// count counts; Working is All sessions filtered to that status.
  public var filter: FacetFilter {
    var f = FacetFilter()
    switch self {
    case .all: break
    case .needs: for need in SessionNeed.allCases { f.toggle(.needs, need.rawValue) }
    case .working: f.toggle(.status, rawValue)
    }
    return f
  }

  public func matches(_ s: Session) -> Bool {
    switch self {
    case .all: true
    case .needs: s.need != nil
    case .working: s.group == .working
    }
  }

  public init?(target: String) {
    guard target.hasPrefix("builtin:") else { return nil }
    self.init(rawValue: String(target.dropFirst("builtin:".count)))
  }
}
