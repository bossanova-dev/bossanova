import Foundation

/// A repository from what a person types or pastes: `owner/name`, a link, or a git address.
public enum RepoAddress {
  public static func repository(_ typed: String) -> Repository? {
    let text = typed.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !text.isEmpty, !text.contains(where: \.isWhitespace), !text.hasPrefix("-") else { return nil }
    let isShort = text.wholeMatch(of: /[A-Za-z0-9-]+\/[A-Za-z0-9._-]+/) != nil
    let origin = isShort ? "https://github.com/\(text)" : text
    let id = Repository.key(originURL: origin)
    // A host, an owner and a name, whatever way they were written.
    let parts = id.split(separator: "/")
    guard parts.count >= 3, parts[0].contains("."), let name = parts.last.map(String.init) else { return nil }
    // The computer reads the default branch once it has the repository.
    return Repository(id: id, displayName: name, originURL: origin, defaultBranch: "")
  }
}
