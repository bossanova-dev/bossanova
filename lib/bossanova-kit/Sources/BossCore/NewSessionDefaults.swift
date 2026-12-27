import Foundation

/// What a new session starts on until something is picked (draftDefaults.ts resolveDraft): the
/// repository the list is filtered to, else the one last started in here, else the one any session
/// last started in, else the first;
/// then the daemon and the agent that repository's newest session used, else the first offered.
public enum NewSessionDefaults {
  public static func repository(_ repositories: [Repository], sessions: [Session], filteredTo: String?, lastUsed: String = "") -> Repository? {
    func keyed(_ key: String) -> Repository? {
      key.isEmpty ? nil : repositories.first { Repository.key(originURL: $0.originURL) == key }
    }
    if let key = filteredTo, let picked = keyed(key) { return picked }
    if let last = keyed(lastUsed) { return last }
    return newestFirst(sessions).lazy.compactMap { keyed(Repository.key(originURL: $0.repoOriginURL)) }.first
      ?? repositories.first
  }

  public static func machine(_ offered: [String], repository: Repository?, sessions: [Session]) -> String? {
    newest(\.daemonID, in: repository, sessions).flatMap { offered.contains($0) ? $0 : nil } ?? offered.first
  }

  public static func agent(_ offered: [String], repository: Repository?, sessions: [Session]) -> String? {
    newest(\.agentName, in: repository, sessions).flatMap { offered.contains($0) ? $0 : nil } ?? offered.first
  }

  static func newest(_ field: KeyPath<Session, String>, in repository: Repository?, _ sessions: [Session]) -> String? {
    guard let repository else { return nil }
    let key = Repository.key(originURL: repository.originURL)
    return newestFirst(sessions).first { Repository.key(originURL: $0.repoOriginURL) == key && !$0[keyPath: field].isEmpty }?[
      keyPath: field]
  }

  static func newestFirst(_ sessions: [Session]) -> [Session] {
    sessions.sorted { ($0.createdAt ?? .distantPast) > ($1.createdAt ?? .distantPast) }
  }
}
