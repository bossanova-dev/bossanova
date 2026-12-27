import Foundation

/// Files attached to a chat message on the machine the agent runs on. The agent reads them from
/// their paths, which go ahead of the message as bossd types an upload's: separated by single
/// spaces, with spaces inside a path escaped as a terminal's drag and drop does.
public enum LocalAttachments {
  static func typed(_ path: String) -> String {
    path.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: " ", with: "\\ ")
  }

  public static func message(paths: [String], text: String) -> String {
    let typed = paths.map(typed)
    guard !typed.isEmpty else { return text }
    let prefix = typed.joined(separator: " ")
    return text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? prefix : "\(prefix) \(text)"
  }
}
