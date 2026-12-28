import Foundation

// The web's session filter (services/web/src/features/sessions/lib/sessionFacets.ts and
// shared/lib/viewFilter.ts): within a facet any picked value matches, across facets every facet
// must match, and a negated facet matches sessions carrying none of its picked values.

public enum SessionFacet: String, Sendable, CaseIterable, Codable, Identifiable {
  case status, needs, label, repository, organization, machine, reviewPage, size, agent, author, targetBranch

  public var id: String { rawValue }

  public var label: String {
    switch self {
    case .status: "Status"
    case .needs: "Needs"
    case .label: "Label"
    case .repository: "Repository"
    case .organization: "Organization"
    case .machine: "Computer"
    case .reviewPage: "Review page"
    case .size: "Size"
    case .agent: "Agent"
    case .author: "Author"
    case .targetBranch: "Target branch"
    }
  }

  /// The facet's values counted, as the web's filter chip says "2 repositories".
  public var plural: String {
    switch self {
    case .status: "statuses"
    case .needs: "needs"
    case .label: "labels"
    case .repository: "repositories"
    case .organization: "organizations"
    case .machine: "computers"
    case .reviewPage: "review pages"
    case .size: "sizes"
    case .agent: "agents"
    case .author: "authors"
    case .targetBranch: "target branches"
    }
  }

  public var isNegatable: Bool { self != .reviewPage && self != .size }

  /// The filter chip's operator, as the web's `operatorText` words it.
  public static func operatorText(valueCount: Int, negated: Bool) -> String {
    if valueCount > 1 { return negated ? "is not any of" : "is any of" }
    return negated ? "is not" : "is"
  }

  /// Facets whose values have an order of their own instead of alphabetical.
  var scale: [String]? {
    switch self {
    case .status: SessionGroup.allCases.map(\.rawValue)
    case .size: ["s", "m", "l"]
    case .needs: SessionNeed.allCases.map(\.rawValue)
    default: nil
    }
  }

  /// The facets in menu order: alphabetical by label.
  public static var menuOrder: [SessionFacet] { allCases.sorted { $0.label < $1.label } }

  public func values(of s: Session) -> [String] {
    switch self {
    case .status: [s.group.rawValue]
    case .needs: s.need.map { [$0.rawValue] } ?? []
    case .label: s.labels.map(\.name)
    case .repository: s.repoOriginURL.isEmpty ? [] : [Repository.key(originURL: s.repoOriginURL)]
    case .organization: s.organizationID.isEmpty ? [] : [s.organizationID]
    case .machine: s.daemonID.isEmpty ? [] : [s.daemonID]
    case .reviewPage: s.prNumber == nil ? [] : [s.prProofURL.isEmpty ? "no" : "yes"]
    case .size: s.sizeBucket.map { [$0] } ?? []
    case .agent: s.agentName.isEmpty ? [] : [s.agentName]
    case .author: s.prAuthorLogin.isEmpty ? [] : [s.prAuthorLogin]
    case .targetBranch: s.prTargetBranch.isEmpty ? [] : [s.prTargetBranch]
    }
  }

  /// A value's name for people; `names` supplies repository, organization and machine names.
  public func valueLabel(_ value: String, names: [String: String] = [:]) -> String {
    switch self {
    case .status: SessionGroup(rawValue: value)?.label ?? value
    case .needs: SessionNeed(rawValue: value)?.label ?? value
    case .reviewPage: value == "yes" ? "Has a review page" : "No review page"
    case .size: ["s": "Under 300 lines", "m": "300 to 1,000 lines", "l": "Over 1,000 lines"][value] ?? value
    case .agent: AgentChoice.agentLabel(value)
    default: names[value] ?? value
    }
  }

  /// How many of `sessions` carry the value, as the filter menu counts it.
  public func count(_ value: String, in sessions: [Session]) -> Int {
    sessions.count { values(of: $0).contains(value) }
  }

  /// The values present in `sessions`, alphabetical by label, or in scale order. Agent always
  /// offers Claude and Codex, as the web's does.
  public func options(in sessions: [Session], names: [String: String] = [:]) -> [String] {
    var present = Set(sessions.flatMap(values(of:)))
    if self == .agent { present.formUnion(["claude", "codex"]) }
    if let scale { return scale.filter(present.contains) }
    return present.sorted {
      let (a, b) = (valueLabel($0, names: names), valueLabel($1, names: names))
      return a.localizedCaseInsensitiveCompare(b) == .orderedAscending
    }
  }
}

public struct FacetFilter: Sendable, Equatable, Codable {
  public var selection: [SessionFacet: Set<String>] = [:]
  public var negated: Set<SessionFacet> = []

  public init() {}

  public var isEmpty: Bool { selection.values.allSatisfy(\.isEmpty) }

  public mutating func toggle(_ facet: SessionFacet, _ value: String) {
    var set = selection[facet] ?? []
    if set.contains(value) { set.remove(value) } else { set.insert(value) }
    selection[facet] = set.isEmpty ? nil : set
    if set.isEmpty { negated.remove(facet) }
  }

  public mutating func setNegated(_ facet: SessionFacet, _ on: Bool) {
    guard facet.isNegatable else { return }
    if on { negated.insert(facet) } else { negated.remove(facet) }
  }

  /// Turns a facet's "is" into "is not" or back, as clicking the web chip's operator does.
  public mutating func flip(_ facet: SessionFacet) {
    guard selection[facet] != nil else { return }
    setNegated(facet, !negated.contains(facet))
  }

  public mutating func clear(_ facet: SessionFacet? = nil) {
    if let facet {
      selection[facet] = nil
      negated.remove(facet)
    } else {
      self = FacetFilter()
    }
  }

  public func matches(_ s: Session) -> Bool {
    selection.allSatisfy { facet, picked in
      guard !picked.isEmpty else { return true }
      let hit = !picked.isDisjoint(with: facet.values(of: s))
      return negated.contains(facet) ? !hit : hit
    }
  }
}

extension SessionFacet {
  /// The facet's name in bosso's ViewFilterClause, as the web's WIRE_FACET maps it.
  public var wireName: String {
    switch self {
    case .machine: "daemon"
    case .reviewPage: "proof_page"
    case .targetBranch: "target_branch"
    default: rawValue
    }
  }

  public init?(wireName: String) {
    guard let f = SessionFacet.allCases.first(where: { $0.wireName == wireName }) else { return nil }
    self = f
  }
}

/// A named filter, saved for the operator.
public struct SavedView: Sendable, Equatable, Codable, Identifiable {
  public var id: String
  public var name: String
  public var description: String
  public var filter: FacetFilter
  /// The view's own grouping and sub-sessions; a part it lacks is the person's.
  public var display: ViewDisplayOptions?
  /// Its tab's place, once the person has put the tabs in an order of their own; nil follows the
  /// placed ones by name.
  public var place: Int?

  public init(
    id: String, name: String, description: String = "", filter: FacetFilter, display: ViewDisplayOptions? = nil, place: Int? = nil
  ) {
    self.id = id
    self.name = name
    self.description = description
    self.filter = filter
    self.display = display
    self.place = place
  }

  /// The favorite target that opens this view.
  public var target: String { "view:\(id)" }

  public static func id(fromTarget target: String) -> String? {
    target.hasPrefix("view:") ? String(target.dropFirst("view:".count)) : nil
  }
}

/// What a saved view holds of the display. It is kept as names, so one a newer app wrote, which this
/// app has no value for, reads as not set and survives a save.
public struct ViewDisplayOptions: Sendable, Equatable, Codable {
  public var groupingName: String?
  public var subSessionsName: String?

  public init(grouping: ListGrouping? = nil, subSessions: SubSessions? = nil) {
    groupingName = grouping?.rawValue
    subSessionsName = subSessions?.rawValue
  }

  public var grouping: ListGrouping? { groupingName.flatMap(ListGrouping.init(rawValue:)) }
  public var subSessions: SubSessions? { subSessionsName.flatMap(SubSessions.init(rawValue:)) }

  /// This with `change` over it; a part neither holds takes `fallback`'s.
  public func applying(_ change: ViewDisplayOptions, fallback: ViewDisplayOptions) -> ViewDisplayOptions {
    var out = self
    out.groupingName = change.groupingName ?? groupingName ?? fallback.groupingName
    out.subSessionsName = change.subSessionsName ?? subSessionsName ?? fallback.subSessionsName
    return out
  }
}

extension Sequence {
  /// Saved views and favorites read in name order, as Finder sorts: case aside, numbers by value,
  /// so "View 2" comes before "View 10".
  public func sortedByName(_ name: (Element) -> String) -> [Element] {
    sorted { name($0).localizedStandardCompare(name($1)) == .orderedAscending }
  }
}
