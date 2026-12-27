/// Names that other devices or the cloud chose, made safe to show in one line.
public enum DisplayText {
  public static let maxScalars = 80
  public static let quotedMaxScalars = 40

  /// The rule of Go's `deviceroster.DisplayText`: no control, format or separator characters, one
  /// space for a run of blanks, no blank at either end, at most `maxScalars` long.
  public static func clean(_ value: String) -> String {
    var out = String.UnicodeScalarView()
    var isAfterBlank = false
    for scalar in value.unicodeScalars {
      if isRemoved(scalar) { continue }
      if isBlank(scalar) {
        isAfterBlank = !out.isEmpty
        continue
      }
      if out.count + (isAfterBlank ? 2 : 1) > maxScalars { break }
      if isAfterBlank { out.append(" ") }
      out.append(scalar)
      isAfterBlank = false
    }
    return String(out)
  }

  /// A name to stand between “ and ”. It carries no double quotation mark, which would end the quote
  /// early and pass the rest of the name off as the app's own words.
  public static func quoted(_ value: String) -> String {
    let name = clean(String(String.UnicodeScalarView(value.unicodeScalars.filter { !doubleQuotes.contains($0) })))
    guard name.unicodeScalars.count > quotedMaxScalars else { return name }
    return clean(String(name.unicodeScalars.prefix(quotedMaxScalars - 1))) + "…"
  }

  private static let doubleQuotes = Set("\"“”„‟″‶«»〝〞〟＂".unicodeScalars)

  private static func isRemoved(_ scalar: Unicode.Scalar) -> Bool {
    switch scalar.properties.generalCategory {
    case .control, .format, .lineSeparator, .paragraphSeparator: true
    default: scalar == "\u{FFFD}"
    }
  }

  /// Also the letters and symbols that draw nothing but take up a column.
  private static func isBlank(_ scalar: Unicode.Scalar) -> Bool {
    switch scalar {
    case "\u{115F}", "\u{1160}", "\u{2800}", "\u{3164}", "\u{FFA0}": true
    default: scalar.properties.isWhitespace
    }
  }
}
