import Foundation
import Security

/// Unpacks a downloaded app, proves it is a newer Bossanova, and swaps it for the one in place.
enum UpdateInstaller {
  static let bundleID = "dev.bossanova.mac"
  /// Signed with Bossanova's own Developer ID, under the Mac app's name.
  static let ours = """
    anchor apple generic and identifier "\(bundleID)" and certificate 1[field.1.2.840.113635.100.6.2.6] exists \
    and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "TG6HTN42C9"
    """
  /// The same, and passed by Apple's malware check.
  static let release = ours + " and notarized"

  static func unpack(_ offer: UpdateOffer, zip: URL, replacing app: URL) async throws -> URL {
    let fm = FileManager.default
    // On the app's own volume, so the swap is a rename and never a half-finished copy.
    let folder = try fm.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: app, create: true)
    do {
      try await run("/usr/bin/ditto", ["-x", "-k", zip.path, folder.path])
      let staged = folder.appendingPathComponent("Bossanova.app", isDirectory: true)
      guard isSigned(staged, as: release, deeply: true), version(of: staged) == AppVersion(offer.version) else {
        throw UpdateProblem.damaged(offer.version)
      }
      return staged
    } catch {
      try? fm.removeItem(at: folder)
      try? fm.removeItem(at: zip)
      throw error is UpdateProblem ? error : UpdateProblem.damaged(offer.version)
    }
  }

  /// Read from the file, since `Bundle` keeps what it read of a path that has since changed.
  static func info(_ key: String, of app: URL) -> String? {
    NSDictionary(contentsOf: app.appendingPathComponent("Contents/Info.plist"))?[key] as? String
  }

  static func version(of app: URL) -> AppVersion? {
    info("CFBundleShortVersionString", of: app).flatMap { AppVersion($0) }
  }

  /// Whether the app at `url` meets `requirement`. Deeply checks every architecture and every
  /// program inside it as well.
  static func isSigned(_ url: URL, as requirement: String, deeply: Bool) -> Bool {
    var code: SecStaticCode?
    var need: SecRequirement?
    guard SecStaticCodeCreateWithPath(url as CFURL, [], &code) == errSecSuccess, let code,
      SecRequirementCreateWithString(requirement as CFString, [], &need) == errSecSuccess, let need
    else { return false }
    let flags = deeply ? kSecCSCheckAllArchitectures | kSecCSCheckNestedCode | kSecCSStrictValidate : kSecCSDoNotValidateResources
    return SecStaticCodeCheckValidity(code, SecCSFlags(rawValue: flags), need) == errSecSuccess
  }

  /// Exchanges the two apps in one step, so there is a whole app in place at every moment.
  static func swap(_ staged: URL, with app: URL) throws {
    guard renamex_np(staged.path, app.path, UInt32(RENAME_SWAP)) == 0 else {
      throw CocoaError(.fileWriteUnknown, userInfo: [NSUnderlyingErrorKey: POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)])
    }
    // What came out is the old app.
    try? FileManager.default.removeItem(at: staged.deletingLastPathComponent())
  }

  static func run(_ tool: String, _ args: [String]) async throws {
    try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
      let p = Process()
      p.executableURL = URL(fileURLWithPath: tool)
      p.arguments = args
      p.standardOutput = FileHandle.nullDevice
      p.standardError = FileHandle.nullDevice
      p.terminationHandler = { p in
        if p.terminationStatus == 0 { c.resume() } else { c.resume(throwing: CocoaError(.fileReadCorruptFile)) }
      }
      do { try p.run() } catch { c.resume(throwing: error) }
    }
  }

  /// Opens `app` once this process has gone.
  static func openAfterExit(_ app: URL, inBackground: Bool) {
    let p = Process()
    p.executableURL = URL(fileURLWithPath: "/bin/sh")
    // Given up on after a minute, when this app is still open and there is nothing to reopen.
    let wait = "pid=$1; shift; n=0; while kill -0 $pid 2>/dev/null; do n=$((n+1)); [ $n -lt 600 ] || exit 1; sleep 0.1; done; exec /usr/bin/open \"$@\""
    p.arguments = ["-c", wait, "sh", "\(ProcessInfo.processInfo.processIdentifier)"]
      + (inBackground ? ["-g", "--env", "BOSS_LAUNCH_IN_BACKGROUND=1"] : []) + [app.path]
    try? p.run()
  }
}
