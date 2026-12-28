import Foundation

/// The app's own git, for a Mac without Apple's developer tools. scripts/release/build-git.sh makes it.
/// Only code may sit in Contents/Helpers and scripts only in Resources, so it is put together here, in
/// the shape macOS looks for: `usr/bin/git` runs `usr/bin/xcrun` of the folder DEVELOPER_DIR names.
extension DaemonSupervisor {
  func installGit(from helpers: URL, to dest: URL = DaemonEndpoint.defaultAppDataDir.appendingPathComponent("developer", isDirectory: true)) throws {
    let fm = FileManager.default
    let files = helpers.deletingLastPathComponent().appendingPathComponent("Resources/developer", isDirectory: true)
    let git = helpers.appendingPathComponent("git")
    // A development build carries none.
    guard fm.fileExists(atPath: git.path), fm.fileExists(atPath: files.path) else { return }
    let xcrun = "usr/bin/xcrun"
    if fm.contentsEqual(atPath: git.path, andPath: dest.appendingPathComponent("usr/bin/git").path),
      fm.contentsEqual(atPath: files.appendingPathComponent(xcrun).path, andPath: dest.appendingPathComponent(xcrun).path)
    { return }
    // Made beside it and moved into place whole, as an agent may be using git meanwhile.
    let next = dest.deletingLastPathComponent().appendingPathComponent("developer.next", isDirectory: true)
    try? fm.removeItem(at: next)
    try fm.createDirectory(at: next.deletingLastPathComponent(), withIntermediateDirectories: true)
    try fm.copyItem(at: files, to: next)
    try fm.copyItem(at: git, to: next.appendingPathComponent("usr/bin/git"))
    let core = next.appendingPathComponent("usr/libexec/git-core", isDirectory: true)
    for name in ["git-remote-http", "git-sh-i18n--envsubst"] {
      try fm.copyItem(at: helpers.appendingPathComponent(name), to: core.appendingPathComponent(name))
    }
    // Git looks here first for the git it runs itself; without it that is macOS's stub.
    try fm.createSymbolicLink(atPath: core.appendingPathComponent("git").path, withDestinationPath: "../../bin/git")
    try fm.createSymbolicLink(atPath: core.appendingPathComponent("git-remote-https").path, withDestinationPath: "git-remote-http")
    try? fm.removeItem(at: dest)
    try fm.moveItem(at: next, to: dest)
  }
}
