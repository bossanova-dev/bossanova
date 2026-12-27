import Foundation

/// The newest release, as `latest.json` beside the Mac app's fixed download link describes it.
/// `scripts/release/macos-release.sh` writes it.
///
/// It is not signed, so nothing in it is trusted on its own: the app it names is installed only
/// once its own signature proves it is Bossanova and newer than the one running.
public struct UpdateOffer: Codable, Equatable, Sendable {
  public var version: String
  public var url: URL
  public var size: Int64
  public var sha256: String
  /// The oldest macOS it runs on.
  public var minimumSystem: String
  /// What's new, in plain lines.
  public var notes: [String]

  public init(version: String, url: URL, size: Int64, sha256: String, minimumSystem: String = "26.0", notes: [String] = []) {
    self.version = version
    self.url = url
    self.size = size
    self.sha256 = sha256
    self.minimumSystem = minimumSystem
    self.notes = notes
  }

  static let releases = "https://github.com/bossanova-dev/bossanova/releases/download/"
  static let feed = URL(string: releases + "mac/latest.json")!
  /// The newest Mac app, for a person to download by hand.
  public static let download = URL(string: releases + "mac/Bossanova.zip")!

  /// Whether it names a release of ours, of a size a Mac app could be.
  var isSound: Bool {
    AppVersion(version) != nil && url.absoluteString.hasPrefix(Self.releases) && !url.absoluteString.contains("..")
      && (1...2_000_000_000).contains(size) && sha256.count == 64 && sha256.allSatisfy(\.isHexDigit)
  }

  func runs(on system: OperatingSystemVersion) -> Bool {
    let need = minimumSystem.split(separator: ".").map { Int($0) ?? 0 }
    return need.isEmpty || !([system.majorVersion, system.minorVersion, system.patchVersion].lexicographicallyPrecedes(need))
  }
}

/// Why an update did not happen, in the words the Updates page shows.
public enum UpdateProblem: Error, Equatable, Sendable {
  case offline
  case unreachable
  case interrupted(String)
  case damaged(String)
  case notInstalled(String)
  case needsSystem(version: String, system: String)
  /// This Mac account may not change apps where Bossanova sits.
  case locked(String)

  public var message: String {
    switch self {
    case .offline: "Couldn’t check for updates. You’re offline."
    case .unreachable: "Couldn’t check for updates."
    case .interrupted(let v): "The \(v) download didn’t finish."
    case .damaged(let v): "The \(v) download was damaged, so it wasn’t installed."
    case .notInstalled(let v): "Bossanova \(v) couldn’t be installed."
    case .needsSystem(let v, let system): "Bossanova \(v) needs macOS \(system) or later."
    case .locked(let v): "Bossanova \(v) is ready to download. This Mac account can’t change apps in Applications."
    }
  }
}
