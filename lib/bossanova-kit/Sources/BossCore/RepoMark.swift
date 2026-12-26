/// The colour and icon names a person chose for a repository; "" follows the default.
public struct RepoMarkChoice: Sendable, Equatable, Codable {
  public var color: String
  public var icon: String

  public init(color: String = "", icon: String = "") {
    self.color = color
    self.icon = icon
  }

  public var isEmpty: Bool { color.isEmpty && icon.isEmpty }
}

/// The small colour and icon mark shown before a repository's name. The default comes from a
/// stable hash of the repository's owner and name, so every device draws the same mark without a
/// write; a person's choice replaces either half.
///
/// The CLI (lib/bossalib/repomark) and the web (services/web/src/shared/lib/repoMark.ts) compute
/// the same thing; lib/bossalib/repomark/testdata/vectors.json holds all three to one answer.
public struct RepoMark: Sendable, Equatable {
  /// The palette, as token names (`--mark-<name>`). It leaves out the greens, reds and ambers
  /// that session states use.
  public enum Tint: String, Sendable, CaseIterable {
    case teal, sky, blue, violet, plum, pink, slate
  }

  /// Names from the line-icon set the web and the Mac share.
  public enum Icon: String, Sendable, CaseIterable {
    case bolt, sparkle, layers, terminal, bookmark, key, card, tag, repo, chat, computer, members
  }

  public var color: Tint
  public var icon: Icon

  public init(color: Tint, icon: Icon) {
    self.color = color
    self.icon = icon
  }

  /// The mark to draw: each chosen name this build knows, else the default for that half.
  public init(originURL: String, displayName: String, choice: RepoMarkChoice? = nil) {
    let hash = Self.fnv1a(Self.key(originURL: originURL, displayName: displayName))
    let count = UInt32(Tint.allCases.count)
    color =
      choice.flatMap { Tint(rawValue: $0.color) } ?? Tint.allCases[Int(hash % count)]
    icon =
      choice.flatMap { Icon(rawValue: $0.icon) }
      ?? Icon.allCases[Int((hash / count) % UInt32(Icon.allCases.count))]
  }

  /// What the default mark hashes: the lowercased owner/name of `originURL`, or the lowercased
  /// display name of a repository with no hosted origin. It works on bytes, as the Go does: only
  /// ASCII is folded and trimmed.
  public static func key(originURL: String, displayName: String) -> String {
    var path = originPath(asciiLower(asciiTrim(Array(originURL.utf8))))
    if let end = path.firstIndex(where: { $0 == UInt8(ascii: "?") || $0 == UInt8(ascii: "#") }) {
      path = path[..<end]
    }
    path = trimSlashes(path)
    if path.suffix(4).elementsEqual(".git".utf8) { path = path.dropLast(4) }
    path = trimSlashes(path)
    let segments = path.split(separator: UInt8(ascii: "/"), omittingEmptySubsequences: false)
    if segments.count >= 2, !segments.contains(where: \.isEmpty) {
      return String(decoding: path, as: UTF8.self)
    }
    return String(decoding: asciiLower(asciiTrim(Array(displayName.utf8))), as: UTF8.self)
  }

  /// The path part of an origin URL: empty for a local path, a file URL or a bare name.
  private static func originPath(_ origin: [UInt8]) -> ArraySlice<UInt8> {
    let slash = UInt8(ascii: "/")
    let colon = UInt8(ascii: ":")
    if let i = origin.indices.dropLast(2).first(where: {
      origin[$0] == colon && origin[$0 + 1] == slash && origin[$0 + 2] == slash
    }) {
      if origin[..<i].elementsEqual("file".utf8) { return [] }
      let rest = origin[(i + 3)...]
      return rest.firstIndex(of: slash).map { rest[($0 + 1)...] } ?? []
    }
    // scp form: user@host:owner/name.
    if let i = origin.firstIndex(of: colon), i > 0, !origin[..<i].contains(slash) {
      return origin[(i + 1)...]
    }
    // host/owner/name, as clients key a repository.
    if let i = origin.firstIndex(of: slash) {
      let host = origin[..<i]
      let path = origin[(i + 1)...]
      if host.first != UInt8(ascii: "."), host.contains(UInt8(ascii: ".")), path.contains(slash) {
        return path
      }
    }
    return []
  }

  private static func asciiLower(_ s: [UInt8]) -> [UInt8] {
    s.map { (UInt8(ascii: "A")...UInt8(ascii: "Z")).contains($0) ? $0 + 32 : $0 }
  }

  private static func asciiTrim(_ s: [UInt8]) -> [UInt8] {
    let space: Set<UInt8> = [UInt8(ascii: " "), UInt8(ascii: "\t"), UInt8(ascii: "\r"), UInt8(ascii: "\n")]
    guard let first = s.firstIndex(where: { !space.contains($0) }),
      let last = s.lastIndex(where: { !space.contains($0) })
    else { return [] }
    return Array(s[first...last])
  }

  private static func trimSlashes(_ s: ArraySlice<UInt8>) -> ArraySlice<UInt8> {
    var s = s
    while s.first == UInt8(ascii: "/") { s = s.dropFirst() }
    while s.last == UInt8(ascii: "/") { s = s.dropLast() }
    return s
  }

  /// 32-bit FNV-1a over the UTF-8 bytes.
  private static func fnv1a(_ value: String) -> UInt32 {
    value.utf8.reduce(0x811c_9dc5) { ($0 ^ UInt32($1)) &* 0x0100_0193 }
  }
}

/// The mark of each repository a screen names without a session: the sidebar, the filters, the
/// pickers and the settings lists. A choice reaches the Mac on the repository's sessions, on a
/// local daemon's repository list, and from settings read or saved this run.
public struct RepoMarks: Sendable {
  private var chosen: [String: RepoMarkChoice] = [:]

  /// `saved` wins over the rest, being what a settings page here just read or wrote; after it,
  /// the first repository or session carrying a choice speaks for the repository.
  public init(sessions: [Session] = [], repositories: [Repository] = [], saved: [String: RepoMarkChoice] = [:]) {
    chosen = saved
    for r in repositories {
      note(r.markChoice, originURL: r.originURL, displayName: r.displayName)
    }
    for s in sessions {
      note(s.repoMarkChoice, originURL: s.repoOriginURL, displayName: s.repoDisplayName)
    }
  }

  private mutating func note(_ choice: RepoMarkChoice?, originURL: String, displayName: String) {
    guard let choice, !choice.isEmpty else { return }
    let key = RepoMark.key(originURL: originURL, displayName: displayName)
    if chosen[key] == nil { chosen[key] = choice }
  }

  public func mark(originURL: String, displayName: String) -> RepoMark {
    RepoMark(
      originURL: originURL, displayName: displayName,
      choice: chosen[RepoMark.key(originURL: originURL, displayName: displayName)])
  }

  public func mark(_ repository: Repository) -> RepoMark {
    mark(originURL: repository.originURL, displayName: repository.displayName)
  }

  /// The session's repository mark, or nil where the session names no repository. A session
  /// shows its own daemon's choice unless a settings page here saved a newer one.
  public static func mark(for session: Session, saved: [String: RepoMarkChoice] = [:]) -> RepoMark? {
    guard !session.repoDisplayName.isEmpty else { return nil }
    let key = RepoMark.key(originURL: session.repoOriginURL, displayName: session.repoDisplayName)
    return RepoMark(
      originURL: session.repoOriginURL, displayName: session.repoDisplayName,
      choice: saved[key] ?? session.repoMarkChoice)
  }
}

extension RepoSettings {
  /// These settings to save, without a mark half left as `saved` had it, so a save cannot undo a
  /// change made elsewhere.
  public func leavingMark(of saved: RepoSettings?) -> RepoSettings {
    var change = self
    if markColor == saved?.markColor { change.markColor = nil }
    if markIcon == saved?.markIcon { change.markIcon = nil }
    return change
  }

  /// Whether `answered` shows a mark half sent in these settings unkept, as a daemon from before
  /// marks answers. A sealed answer says nothing either way.
  public func isMarkIgnored(by answered: RepoSettings?) -> Bool {
    guard let answered, !answered.hasSealedScripts else { return false }
    return (markColor != nil && markColor != answered.markColor) || (markIcon != nil && markIcon != answered.markIcon)
  }
}
