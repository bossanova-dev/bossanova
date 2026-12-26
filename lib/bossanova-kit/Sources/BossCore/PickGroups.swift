import Foundation

/// One choice in a composer pill's menu (services/web/src/features/sessions/lib/composerChips.ts):
/// its value, its words, what it means, and the web icon name it leads with.
public struct PickRow: Sendable, Equatable, Identifiable {
  public var value: String
  public var label: String
  public var detail: String
  public var icon: String?
  /// A repository row's mark, drawn in place of an icon.
  public var mark: RepoMark?
  /// A row shown but not chosen, such as a pull request that has a session already.
  public var isEnabled: Bool
  public var id: String { value }

  public init(
    value: String, label: String, detail: String = "", icon: String? = nil, mark: RepoMark? = nil,
    isEnabled: Bool = true
  ) {
    self.value = value
    self.label = label
    self.detail = detail
    self.icon = icon
    self.mark = mark
    self.isEnabled = isEnabled
  }

  /// A tracker issue's row: its key, what can be read of it, and whether it can be chosen.
  public init(issue: IssueOption) {
    self.init(value: issue.id, label: issue.id, detail: issue.summary, isEnabled: !issue.isUnreadable)
  }
}

/// Rows under one heading; nil for rows under none.
public struct PickGroup: Sendable, Equatable {
  public var label: String?
  public var rows: [PickRow]

  public init(label: String?, rows: [PickRow]) {
    self.label = label
    self.rows = rows
  }
}

public enum PickGroups {
  /// What the menus call the empty id: the agent's or daemon's own choice.
  public static let defaultLabel = "Default"

  static func matches(_ query: String, _ texts: String...) -> Bool {
    let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
    return needle.isEmpty || texts.contains { $0.lowercased().contains(needle) }
  }

  /// The rows whose words hold the query, under no heading; none when nothing matches.
  public static func menu(_ rows: [PickRow], query: String) -> [PickGroup] {
    let shown = rows.filter { matches(query, $0.label) }
    return shown.isEmpty ? [] : [PickGroup(label: nil, rows: shown)]
  }

  /// The model menu (agentModels.ts modelGroups): Default with what it resolves to, the agent's
  /// models in name order under the agent's own heading, then the typed id when it names none of them.
  public static func models(agent: String, _ models: [AgentModel], query: String) -> [PickGroup] {
    let listed = models.filter { !$0.id.isEmpty }
    let defaultEntry = models.first { $0.id.isEmpty } ?? models.first(where: \.isDefault)
    let defaultDetail =
      defaultEntry.map { $0.id.isEmpty ? $0.detail : ($0.displayName.isEmpty ? $0.id : $0.displayName) } ?? "the CLI picks"
    var groups = [
      PickGroup(label: nil, rows: matches(query, "default") ? [PickRow(value: "", label: defaultLabel, detail: defaultDetail)] : []),
      PickGroup(
        label: ["claude": "Aliases", "codex": "Available to this account"][agent] ?? "Models",
        rows: listed.filter { matches(query, $0.id, $0.displayName) }.map {
          PickRow(value: $0.id, label: $0.displayName.isEmpty ? $0.id : $0.displayName, detail: $0.detail)
        }.sortedByName(\.label)),
    ]
    let typed = query.trimmingCharacters(in: .whitespaces)
    if !typed.isEmpty, typed.lowercased() != "default", !listed.contains(where: { $0.id == typed }) {
      groups.append(PickGroup(label: nil, rows: [PickRow(value: typed, label: "Use “\(typed)”")]))
    }
    return groups.filter { !$0.rows.isEmpty }
  }

  /// The effort menu (agentModels.ts effortGroups): Default with what it falls back to, then each
  /// effort the model takes, its own default marked.
  public static func efforts(_ efforts: [String], defaultEffort: String, query: String) -> [PickGroup] {
    let rows =
      [PickRow(value: "", label: defaultLabel, detail: defaultEffort.isEmpty ? "the CLI or daemon setting" : defaultEffort)]
      + efforts.map { PickRow(value: $0, label: $0, detail: $0 == defaultEffort ? "Model default" : "") }
    return menu(rows, query: query)
  }
}
