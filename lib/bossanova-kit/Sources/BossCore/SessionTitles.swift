import Foundation

/// The sessions' titles, kept where the iPhone app's notification extension can read them. A push
/// notification names a session only by its id, because its title is encrypted for the person's own
/// devices; the extension looks the title up here, as does the Lock Screen card.
public struct SessionTitles: Sendable {
  private struct Entry: Codable {
    let title: String
    /// Who works in it, as "Claude".
    let agent: String
  }

  let url: URL

  public init(directory: URL) { url = directory.appendingPathComponent("session-titles.json") }

  /// The titles the app and its extension share; nil in a build without their app group.
  public static var shared: SessionTitles? {
    #if canImport(Darwin)
      FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: "group.dev.bossanova.ios").map(SessionTitles.init)
    #else
      nil
    #endif
  }

  public func save(_ sessions: [Session]) {
    let titles = Dictionary(
      sessions.map { ($0.id, Entry(title: $0.displayTitle, agent: $0.agentName.isEmpty ? "The agent" : AgentChoice.agentLabel($0.agentName))) }, uniquingKeysWith: { first, _ in first })
    guard let data = try? JSONEncoder().encode(titles) else { return }
    try? data.write(to: url, options: .atomic)
  }

  public func title(of sessionID: String) -> String? { entries()[sessionID]?.title }

  public func agent(of sessionID: String) -> String? { entries()[sessionID]?.agent }

  private func entries() -> [String: Entry] {
    guard let data = try? Data(contentsOf: url) else { return [:] }
    let decoder = JSONDecoder()
    if let entries = try? decoder.decode([String: Entry].self, from: data) { return entries }
    // Written before titles came with an agent, until the updated app is first opened.
    return ((try? decoder.decode([String: String].self, from: data)) ?? [:]).mapValues { Entry(title: $0, agent: "The agent") }
  }

  /// Forgets every title, as signing out must.
  public func clear() { try? FileManager.default.removeItem(at: url) }
}
