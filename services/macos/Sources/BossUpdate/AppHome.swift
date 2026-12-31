import AppKit
import Foundation

/// Where the app sits, and whether it can be updated there.
public enum AppHome: Equatable, Sendable {
  case updatable
  /// Opened from a folder macOS keeps apps from changing, such as Downloads, named when known.
  case movable(folder: String?)
  /// In Applications, which this Mac account may not change.
  case locked

  static func of(_ app: URL, home: URL = FileManager.default.homeDirectoryForCurrentUser) -> AppHome {
    let path = app.resolvingSymlinksInPath().path
    // macOS runs an app it has not seen moved from a read-only copy under this folder.
    if path.contains("/AppTranslocation/") { return .movable(folder: originalFolder(of: app)) }
    // Changing anything in these asks the person first.
    for folder in ["Downloads", "Desktop", "Documents"] where path.hasPrefix(home.appendingPathComponent(folder).path + "/") {
      return .movable(folder: folder)
    }
    if path.hasPrefix("/Volumes/") { return .movable(folder: nil) }
    let isWritable = [app.path, app.deletingLastPathComponent().path].allSatisfy(FileManager.default.isWritableFile)
    return isWritable ? .updatable : .locked
  }

  /// The folder a moved-aside app was really opened from. The call is Apple's own but in no header.
  private static func originalFolder(of app: URL) -> String? {
    typealias Original = @convention(c) (CFURL, UnsafeMutableRawPointer?) -> Unmanaged<CFURL>?
    guard let security = dlopen("/System/Library/Frameworks/Security.framework/Security", RTLD_LAZY),
      let symbol = dlsym(security, "SecTranslocateCreateOriginalPathForURL")
    else { return nil }
    let url = unsafeBitCast(symbol, to: Original.self)(app as CFURL, nil)?.takeRetainedValue() as URL?
    return url?.deletingLastPathComponent().lastPathComponent
  }
}

/// Moves the app into Applications, where it can update itself.
@MainActor
public enum AppMover {
  static let declined = "update.moveDeclined"

  /// Offers the move on a first open from anywhere else, and reopens the app from there. True when
  /// this copy is about to quit, so nothing more should start.
  public static func offerMove(_ updater: AppUpdater, defaults: UserDefaults = .standard) -> Bool {
    guard updater.isRelease, case .movable(let folder) = updater.home else { return false }
    // The copy already in Applications is the one to use, unless this one is newer.
    if let installed = installedCopy(), let own = AppVersion(updater.version), let theirs = UpdateInstaller.version(of: installed), theirs >= own {
      reopen(installed)
      return true
    }
    if defaults.bool(forKey: declined) { return false }
    let alert = NSAlert()
    alert.messageText = "Move Bossanova to Applications?"
    alert.informativeText = folder.map { "It’s in your \($0) folder, and it can’t update itself from there." } ?? "It can’t update itself from where it is now."
    alert.addButton(withTitle: "Move to Applications")
    alert.addButton(withTitle: "Not now")
    NSApp.activate()
    guard alert.runModal() == .alertFirstButtonReturn else {
      defaults.set(true, forKey: declined)
      return false
    }
    return move()
  }

  /// Copies the app to Applications and reopens it from there; false when it could not.
  @discardableResult
  public static func move() -> Bool {
    do {
      reopen(try copy(Bundle.main.bundleURL, into: folder()))
      return true
    } catch {
      let alert = NSAlert()
      alert.messageText = "Bossanova couldn’t be moved"
      alert.informativeText = "Quit Bossanova, then drag it to the Applications folder in Finder."
      alert.runModal()
      return false
    }
  }

  static func installedCopy() -> URL? {
    folders().map { $0.appendingPathComponent("Bossanova.app") }
      .first { UpdateInstaller.isSigned($0, as: UpdateInstaller.ours, deeply: false) }
  }

  static func folders() -> [URL] {
    [URL(fileURLWithPath: "/Applications"), FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Applications")]
  }

  /// The Mac's Applications, or the person's own where their account may not change it.
  static func folder() throws -> URL {
    let all = folders()
    if FileManager.default.isWritableFile(atPath: all[0].path) { return all[0] }
    try FileManager.default.createDirectory(at: all[1], withIntermediateDirectories: true)
    return all[1]
  }

  /// Puts a copy of `app` in `folder`, over an older Bossanova but never over another app.
  static func copy(_ app: URL, into folder: URL) throws -> URL {
    let fm = FileManager.default
    let target = folder.appendingPathComponent("Bossanova.app")
    let staging = try fm.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: folder, create: true)
    defer { try? fm.removeItem(at: staging) }
    let copy = staging.appendingPathComponent("Bossanova.app")
    try fm.copyItem(at: app, to: copy)
    clearQuarantine(copy)
    if fm.fileExists(atPath: target.path) {
      guard UpdateInstaller.info("CFBundleIdentifier", of: target) == UpdateInstaller.bundleID else { throw CocoaError(.fileWriteFileExists) }
      for other in NSRunningApplication.runningApplications(withBundleIdentifier: UpdateInstaller.bundleID)
      where other != .current && isSame(other.bundleURL, target) { other.terminate() }
      try UpdateInstaller.swap(copy, with: target)
    } else {
      try fm.moveItem(at: copy, to: target)
    }
    return target
  }

  /// Whether an open app runs from the copy about to be replaced. Any other copy stays open.
  nonisolated static func isSame(_ running: URL?, _ target: URL) -> Bool {
    running?.resolvingSymlinksInPath().path == target.resolvingSymlinksInPath().path
  }

  /// The person has opened the app, so macOS has asked its question; a copy still marked as a
  /// download would be asked about again.
  static func clearQuarantine(_ app: URL) {
    let files = FileManager.default.enumerator(at: app, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
    for file in [app] + files { removexattr(file.path, "com.apple.quarantine", XATTR_NOFOLLOW) }
  }

  static func reopen(_ app: URL) {
    UpdateInstaller.openAfterExit(app, inBackground: false)
    NSApp.terminate(nil)
  }
}
