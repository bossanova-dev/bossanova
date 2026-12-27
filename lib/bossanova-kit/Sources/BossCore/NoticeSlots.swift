import Foundation

/// The names a question's notification goes by. An Apple Watch shows buttons only under names its
/// app declared when it was built, so a question cannot have one of its own: it borrows one of these,
/// from whichever question has had one longest.
public struct NoticeSlots: Sendable {
  public static let names = (0..<20).map { "question:" + ($0 < 10 ? "0" : "") + String($0) }
  /// What a session needs besides an open question, which has no answers of its own to show.
  public static let need = "need"

  private struct Loan: Codable {
    let name: String
    let questionID: String
    let since: Date
  }

  private let url: URL
  /// Two notifications can arrive at once, in one process.
  private static let lock = NSLock()

  public init(directory: URL) { url = directory.appendingPathComponent("notice-slots.json") }

  public static var shared: NoticeSlots? { SessionTitles.shared.map { NoticeSlots(directory: $0.url.deletingLastPathComponent()) } }

  /// The name for this question, the same one each time it is asked for.
  public func borrow(for questionID: String, now: Date = Date()) -> String {
    Self.lock.withLock {
      var loans = ((try? Data(contentsOf: url)).flatMap { try? JSONDecoder().decode([Loan].self, from: $0) } ?? []).filter { Self.names.contains($0.name) }
      let taken = Set(loans.map(\.name))
      let name =
        loans.first { $0.questionID == questionID }?.name ?? Self.names.first { !taken.contains($0) }
        ?? loans.min { $0.since < $1.since }?.name ?? Self.names[0]
      loans.removeAll { $0.name == name }
      loans.append(Loan(name: name, questionID: questionID, since: now))
      try? JSONEncoder().encode(loans).write(to: url, options: .atomic)
      return name
    }
  }
}
