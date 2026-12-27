import Foundation

/// A link to somewhere outside the app, which a session's owner (or its daemon) controls. Like the
/// web's `httpsHref`, only an https URL with no embedded credentials is opened: anything else
/// could launch a local app, mount a share or hand a custom scheme to its handler.
public func httpsURL(_ value: String?) -> URL? {
  guard let value, let c = URLComponents(string: value), c.scheme?.lowercased() == "https",
    c.host?.isEmpty == false, c.user == nil, c.password == nil
  else { return nil }
  return c.url
}

extension Session {
  /// The PR on its forge, when its URL is safe to open.
  public var prLink: URL? { httpsURL(prURL) }
  /// The ticket, when its URL is safe to open.
  public var trackerLink: URL? { httpsURL(trackerURL) }
  /// The published services that are named and safe to open, in published order, as the web's
  /// `safeServiceLinks` keeps them.
  public var safeServiceLinks: [(label: String, url: URL)] {
    serviceLinks.compactMap { link in
      let label = link.label.trimmingCharacters(in: .whitespaces)
      guard !label.isEmpty, let url = httpsURL(link.url) else { return nil }
      return (label, url)
    }
  }
}

/// A link in an agent's prose, which a prompt-injected agent may have written. Like the web's
/// limitedMarkdown, only http, https and mailto open, and never with embedded credentials.
public func isSafeProseLink(_ url: URL) -> Bool {
  guard let scheme = url.scheme?.lowercased() else { return false }
  switch scheme {
  case "mailto": return true
  case "http", "https": return url.host?.isEmpty == false && url.user == nil && url.password == nil
  default: return false
  }
}

/// Where a session's review page is, as the web's sessionView and reviewLink decide it.
public enum ProofLink {
  /// The page the session names: its PR's newest proof page, else its attention's.
  public static func href(_ s: Session) -> String? {
    let h = s.prProofURL.isEmpty ? s.attention.proofURL : s.prProofURL
    return h.isEmpty ? nil : h
  }

  /// Whether `href` is this session's own hosted review address, `/review/<owner>/<name>/<pr>` on
  /// any origin. Such a page opens only through a view link bosso mints; any other page is framed
  /// as it is.
  public static func isHostedReview(_ href: String, of s: Session) -> Bool {
    guard let path = URLComponents(string: href)?.path, let pr = s.prNumber else { return false }
    let parts = path.split(separator: "/", omittingEmptySubsequences: true).map(String.init)
    guard parts.count == 4, parts[0] == "review", let n = Int(parts[3]), n == pr, parts[3].first != "0" else { return false }
    let own = Repository.key(originURL: s.repoOriginURL).split(separator: "/").dropFirst().joined(separator: "/")
    return "\(parts[1])/\(parts[2])".lowercased() == own.lowercased()
  }

  /// The `#k=` page key an address carries, or "" when it carries none.
  public static func keyFragment(_ href: String) -> String {
    guard let at = href.firstIndex(of: "#") else { return "" }
    let fragment = String(href[at...])
    let key = fragment.dropFirst(3)
    guard fragment.hasPrefix("#k="), key.count == 43,
      key.unicodeScalars.allSatisfy({ ($0.isASCII && CharacterSet.alphanumerics.contains($0)) || $0 == "_" || $0 == "-" })
    else { return "" }
    return fragment
  }

  /// `url` with its fragment replaced by `fragment` ("" drops it).
  public static func with(fragment: String, _ url: URL) -> URL {
    let s = url.absoluteString
    let base = s.firstIndex(of: "#").map { String(s[..<$0]) } ?? s
    return URL(string: base + fragment) ?? url
  }

  /// Whether the session's page is its own hosted review address without the `#k=` key that
  /// opens it, so the page cannot open from that address.
  public static func isMissingKey(_ s: Session) -> Bool {
    guard let href = href(s) else { return false }
    return isHostedReview(href, of: s) && keyFragment(href).isEmpty
  }
}

/// A hosted review page this app has no key for. The key stays on the machine that runs the
/// session, which sends it only to browsers approved there.
public struct ProofKeyMissing: LocalizedError, Equatable {
  public init() {}
  public var errorDescription: String? {
    "This review page can’t open in this app. Its key stays on the computer that runs this session."
  }
}
