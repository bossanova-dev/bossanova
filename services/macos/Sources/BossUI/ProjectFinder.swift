import BossCore
import Foundation

/// A project already on this Mac that the first run can offer.
struct FoundProject: Identifiable, Equatable, Sendable {
  var path: String
  var lastUsed: Date?
  /// The agents whose own history names it, as bossd names them.
  var agents: [String] = []

  var id: String { path }
  var name: String { (path as NSString).lastPathComponent }
}

/// Finds the projects a person already works on: the folders their agents' own histories name, then
/// the repositories in the usual folders for code. It reads only file names, dates and the folder
/// each conversation ran in, and nothing leaves this Mac.
///
/// macOS asks the person before an app may look inside Desktop, Documents, Downloads, iCloud Drive
/// or another disk. A project there is offered from the history alone, without touching it, so that
/// question only comes once they choose it.
enum ProjectFinder {
  static let codeFolders: Set<String> = [
    "code", "projects", "developer", "development", "dev", "src", "source", "repos", "repositories", "git", "github", "work", "workspace", "sites",
  ]
  /// Conversations older than the newest this many say nothing about what the person does now.
  static let historyLimit = 300
  static let headBytes = 256 << 10

  static func find(home: URL = FileManager.default.homeDirectoryForCurrentUser) -> [FoundProject] {
    var found: [String: FoundProject] = [:]
    func add(_ folder: String, used: Date?, agent: String?) {
      guard let root = root(of: folder, home: home) else { return }
      var p = found[root] ?? FoundProject(path: root)
      if let used { p.lastUsed = max(p.lastUsed ?? .distantPast, used) }
      if let agent, !p.agents.contains(agent) { p.agents.append(agent) }
      found[root] = p
    }
    for (agent, conversations) in [("claude", claude(home)), ("codex", codex(home))] {
      for c in conversations { if let folder = folder(in: c.file) { add(folder, used: c.date, agent: agent) } }
    }
    for r in repositories(home) where found[r.path] == nil { found[r.path] = r }
    return found.values.sorted {
      if $0.agents.isEmpty != $1.agents.isEmpty { return !$0.agents.isEmpty }
      let (a, b) = ($0.lastUsed ?? .distantPast, $1.lastUsed ?? .distantPast)
      return a == b ? $0.path < $1.path : a > b
    }
  }

  // MARK: - Histories

  struct Conversation {
    let file: URL
    let date: Date
  }

  /// The newest conversation of each folder Claude Code has worked in.
  static func claude(_ home: URL) -> [Conversation] {
    list(home.appending(path: ".claude/projects")).compactMap { folder in
      list(folder).filter { $0.pathExtension == "jsonl" }.compactMap(dated).max { $0.date < $1.date }
    }
  }

  /// Codex files its conversations by day.
  static func codex(_ home: URL) -> [Conversation] {
    var out: [Conversation] = []
    func newest(_ folder: URL) -> [URL] { list(folder).sorted { $0.lastPathComponent > $1.lastPathComponent } }
    for year in newest(home.appending(path: ".codex/sessions")) {
      for month in newest(year) {
        for day in newest(month) {
          out += list(day).filter { $0.pathExtension == "jsonl" }.compactMap(dated)
          if out.count >= historyLimit { return out }
        }
      }
    }
    return out
  }

  /// The folder a conversation ran in, which its first lines record.
  static func folder(in file: URL) -> String? {
    guard let handle = try? FileHandle(forReadingFrom: file) else { return nil }
    defer { try? handle.close() }
    guard let head = try? handle.read(upToCount: headBytes) else { return nil }
    guard let match = String(decoding: head, as: UTF8.self).firstMatch(of: /"cwd"\s*:\s*("(?:[^"\\]|\\.)*")/) else { return nil }
    return try? JSONDecoder().decode(String.self, from: Data(match.1.utf8))
  }

  // MARK: - Folders

  /// The repositories in the usual folders for code, one or two levels down.
  static func repositories(_ home: URL) -> [FoundProject] {
    var out: [FoundProject] = []
    for parent in list(home) where codeFolders.contains(parent.lastPathComponent.lowercased()) {
      for child in list(parent) {
        if let r = repository(child) { out.append(r) } else { out += list(child).compactMap(repository) }
      }
    }
    return out
  }

  /// A checkout of its own; a linked worktree, whose `.git` is a file, belongs to another.
  static func repository(_ folder: URL) -> FoundProject? {
    var isFolder: ObjCBool = false
    let git = folder.appending(path: ".git")
    guard FileManager.default.fileExists(atPath: git.path, isDirectory: &isFolder), isFolder.boolValue else { return nil }
    let touched = dated(git.appending(path: "logs/HEAD")) ?? dated(git.appending(path: "HEAD"))
    return FoundProject(path: folder.path, lastUsed: touched?.date)
  }

  /// The repository `folder` is in, or nil when it is in none, is gone, or is only scratch space.
  static func root(of folder: String, home: URL) -> String? {
    let home = home.path
    guard folder.hasPrefix(home + "/") || folder.hasPrefix("/Volumes/") else { return nil }
    if isAsked(folder, home: home) { return folder }
    // Tools keep their own checkouts in hidden folders; a linked worktree there leads to its project.
    var at = URL(fileURLWithPath: folder).standardizedFileURL
    while at.path.count > home.count {
      var isFolder: ObjCBool = false
      let git = at.appending(path: ".git")
      if FileManager.default.fileExists(atPath: git.path, isDirectory: &isFolder) {
        guard !isFolder.boolValue else { return isHidden(at.path, home: home) ? nil : at.path }
        guard let main = mainCheckout(git), main != at.path else { return nil }
        return root(of: main, home: URL(fileURLWithPath: home))
      }
      at.deleteLastPathComponent()
    }
    return nil
  }

  /// `gitdir: /project/.git/worktrees/name` leads to `/project`.
  static func mainCheckout(_ git: URL) -> String? {
    guard let text = try? String(contentsOf: git, encoding: .utf8),
      let match = text.firstMatch(of: /gitdir:\s*(\/.+?)\/\.git\/worktrees\//)
    else { return nil }
    return String(match.1)
  }

  /// Whether macOS asks the person before an app may look inside `path`.
  static func isAsked(_ path: String, home: String) -> Bool {
    path.hasPrefix("/Volumes/")
      || ["Desktop", "Documents", "Downloads", "Library/Mobile Documents", "Library/CloudStorage"].contains {
        path == "\(home)/\($0)" || path.hasPrefix("\(home)/\($0)/")
      }
  }

  static func isHidden(_ path: String, home: String) -> Bool {
    path.dropFirst(home.count).contains("/.")
  }

  /// Spelled as `folder` is, so one project found two ways has one path.
  static func list(_ folder: URL) -> [URL] {
    ((try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []).filter { !$0.hasPrefix(".") }.map { folder.appending(path: $0) }
  }

  static func dated(_ file: URL) -> Conversation? {
    (try? file.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate).map { Conversation(file: file, date: $0) }
  }
}
