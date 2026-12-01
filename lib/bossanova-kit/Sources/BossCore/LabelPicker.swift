import Foundation

/// The label picker's rows (the web's labelPickerState.ts): the labels attached when it opened lead,
/// then the rest, each alphabetical; a typed name no label has offers to create it. Ticking changes
/// the attached set, never the first one, so a row stays put under the pointer while it is open.
public enum LabelPicker {
  public enum Row: Equatable, Sendable {
    case label(SessionLabel, checked: Bool)
    case create(String)
  }

  /// The web's preset colours (mirrors Go models.LabelColorPresets).
  public static let colors: [(name: String, hex: String)] = [
    ("Red", "#eb5757"), ("Orange", "#f2994a"), ("Yellow", "#f2c94c"), ("Green", "#4cb782"), ("Teal", "#26b5ce"),
    ("Blue", "#4ea7fc"), ("Indigo", "#5e6ad2"), ("Purple", "#bb87fc"), ("Pink", "#e272b8"), ("Gray", "#95a2b3"),
  ]

  public static func rows(all: [SessionLabel], attached: Set<String>, first: Set<String>, query: String) -> [Row] {
    let trimmed = query.trimmingCharacters(in: .whitespaces)
    let shown = all.filter { trimmed.isEmpty || $0.name.localizedCaseInsensitiveContains(trimmed) }
    let byName: (SessionLabel, SessionLabel) -> Bool = { $0.name.localizedCompare($1.name) == .orderedAscending }
    var rows = (shown.filter { first.contains($0.id) }.sorted(by: byName) + shown.filter { !first.contains($0.id) }.sorted(by: byName))
      .map { Row.label($0, checked: attached.contains($0.id)) }
    if !trimmed.isEmpty, !all.contains(where: { $0.name.caseInsensitiveCompare(trimmed) == .orderedSame }) {
      rows.append(.create(trimmed))
    }
    return rows
  }

  /// The attached ids with one label ticked or unticked.
  public static func toggled(_ attached: Set<String>, _ id: String) -> Set<String> {
    attached.contains(id) ? attached.subtracting([id]) : attached.union([id])
  }
}
