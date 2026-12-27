#if canImport(Security)
import Foundation
import Security

/// Where this build keeps its keychain items. macOS shows its own password dialog whenever an app
/// reads an item that a differently signed app saved, such as a development build of this one, and
/// refuses to let it replace or delete that item. So the downloaded Mac app keeps its items under
/// names of its own and never asks: an item it cannot read counts as absent, and the person signs in.
public enum KeychainScope {
  #if os(macOS)
  /// Whether this is the downloaded app: signed by a team, and not the sandboxed TestFlight one,
  /// whose items are its own already. Every release has the same signature, so each reads what the
  /// one before it saved.
  static let isDownloadedApp: Bool = {
    guard ProcessInfo.processInfo.environment["APP_SANDBOX_CONTAINER_ID"] == nil else { return false }
    var code: SecCode?
    var file: SecStaticCode?
    var info: CFDictionary?
    guard SecCodeCopySelf([], &code) == errSecSuccess, let code,
      SecCodeCopyStaticCode(code, [], &file) == errSecSuccess, let file,
      SecCodeCopySigningInformation(file, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess
    else { return false }
    return (info as? [String: Any])?[kSecCodeInfoTeamIdentifier as String] is String
  }()

  /// Keeps macOS from ever showing its keychain dialog for the downloaded app; reads that would
  /// have asked fail instead. A development build has a new signature each time and may still ask.
  public static func neverAsk() {
    if isDownloadedApp { _ = SecKeychainSetUserInteractionAllowed(false) }
  }
  #else
  static let isDownloadedApp = false
  #endif

  /// The name this build keeps `name` under.
  public static func service(_ name: String) -> String { service(name, isDownloadedApp: isDownloadedApp) }

  static func service(_ name: String, isDownloadedApp: Bool) -> String { isDownloadedApp ? name + ".release" : name }
}
#endif
