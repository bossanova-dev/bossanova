import Foundation

/// A release version, such as 1.237.0. Anything else, a development build's included, is not one.
public struct AppVersion: Comparable, Hashable, Sendable, CustomStringConvertible {
  let parts: [Int]

  /// Reads `text` as a version, with or without its leading `v`.
  public init?(_ text: String) {
    let digits = text.hasPrefix("v") ? text.dropFirst() : text[...]
    let parts = digits.split(separator: ".", omittingEmptySubsequences: false).map { Int($0) ?? -1 }
    guard parts.count == 3, parts.allSatisfy({ $0 >= 0 }) else { return nil }
    self.parts = parts
  }

  /// The version a program names on a line of its own, as `bossd v1.237.0 (…)`, whatever it logs
  /// around it.
  public init?(programOutput: String) {
    for line in programOutput.split(whereSeparator: \.isNewline) where line.hasPrefix("boss") {
      let words = line.split(separator: " ")
      if words.count > 1, let version = AppVersion(String(words[1])) {
        self = version
        return
      }
    }
    return nil
  }

  public var description: String { parts.map(String.init).joined(separator: ".") }

  public static func < (a: AppVersion, b: AppVersion) -> Bool { a.parts.lexicographicallyPrecedes(b.parts) }
}
