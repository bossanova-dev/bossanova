import Foundation
import Security
import Synchronization

/// A Bossanova Cloud deployment and the WorkOS client that issues its tokens. The values match
/// `lib/bossalib/contract/cloud/cloudorigin`.
public struct CloudEnvironment: Sendable, Equatable, Codable {
  public var name: String
  public var workOSClientID: String
  public var orchestratorURL: URL
  public var webURL: URL

  public static let production = CloudEnvironment(
    name: "production", workOSClientID: "client_01KP805YXXAMZSN2YB4NGXS9XB",
    orchestratorURL: URL(string: "https://orchestrator.bossanova.dev")!,
    webURL: URL(string: "https://app.bossanova.dev")!)
  public static let staging = CloudEnvironment(
    name: "staging", workOSClientID: "client_01KP805YA85J1BJ4FZN39R7MRT",
    orchestratorURL: URL(string: "https://orchestrator-staging.bossanova.dev")!,
    webURL: URL(string: "https://app-staging.bossanova.dev")!)
}

/// A signed-in account's tokens. WorkOS rotates refresh tokens, so every refresh stores the new
/// pair.
public struct CloudTokens: Sendable, Equatable, Codable {
  public var accessToken: String
  public var refreshToken: String
  public var email: String
  public var environment: CloudEnvironment
  /// The person's name as the sign-in provider or a later rename gave it. Absent in sign-ins
  /// stored before the app kept it.
  public var name: String?
  /// The WorkOS organization of `accessToken`, set once a token for another organization was asked
  /// for: WorkOS keeps a session on the last organization it issued a token for.
  public var homeOrganization: String?

  public init(accessToken: String, refreshToken: String, email: String, environment: CloudEnvironment, name: String? = nil) {
    self.accessToken = accessToken
    self.refreshToken = refreshToken
    self.email = email
    self.environment = environment
    self.name = name
  }

  private var jwtClaims: [String: Any]? {
    let parts = accessToken.split(separator: ".")
    guard parts.count >= 2 else { return nil }
    var b64 = String(parts[1]).replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
    while b64.count % 4 != 0 { b64 += "=" }
    guard let data = Data(base64Encoded: b64) else { return nil }
    return try? JSONSerialization.jsonObject(with: data) as? [String: Any]
  }

  /// The access token's `exp` claim, read without verifying the signature (bosso verifies it).
  public var expiresAt: Date? {
    guard let exp = jwtClaims?["exp"] as? Double else { return nil }
    return Date(timeIntervalSince1970: exp)
  }

  /// The access token's `org_id` claim, read without verifying the signature (bosso verifies it).
  public var organization: String? { jwtClaims?["org_id"] as? String }

  /// The access token's `sub` claim, read without verifying the signature (bosso verifies it).
  public var subject: String? {
    guard let sub = jwtClaims?["sub"] as? String, !sub.isEmpty else { return nil }
    return sub
  }
}

public protocol TokenStore: Sendable {
  func load() -> CloudTokens?
  func save(_ tokens: CloudTokens?) throws
}

/// Keeps tokens in the login keychain as one generic password item.
public struct KeychainTokenStore: TokenStore {
  let service: String
  let account = "cloud-tokens"

  public init(service: String = KeychainScope.service("dev.bossanova.app.cloud")) {
    self.service = service
  }

  var query: [String: Any] {
    [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: account]
  }

  public func load() -> CloudTokens? {
    var q = query
    q[kSecReturnData as String] = true
    q[kSecMatchLimit as String] = kSecMatchLimitOne
    var out: CFTypeRef?
    guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let data = out as? Data else { return nil }
    return try? JSONDecoder().decode(CloudTokens.self, from: data)
  }

  public func save(_ tokens: CloudTokens?) throws {
    SecItemDelete(query as CFDictionary)
    guard let tokens else { return }
    var q = query
    q[kSecValueData as String] = try JSONEncoder().encode(tokens)
    q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
    let status = SecItemAdd(q as CFDictionary, nil)
    guard status == errSecSuccess else {
      throw BackendError(.failed, "Could not save the sign-in to the keychain (\(status))")
    }
  }
}

public final class MemoryTokenStore: TokenStore, @unchecked Sendable {
  private let lock = NSLock()
  private var tokens: CloudTokens?

  public init(_ tokens: CloudTokens? = nil) {
    self.tokens = tokens
  }

  public func load() -> CloudTokens? { lock.withLock { tokens } }
  public func save(_ tokens: CloudTokens?) throws { lock.withLock { self.tokens = tokens } }
}

/// WorkOS device authorization, as `boss login` does it: show a code, the person approves it in
/// the browser, and the app polls for tokens.
public actor CloudAuth {
  public struct DeviceCode: Sendable, Equatable {
    public var userCode: String
    public var verificationURL: URL
    public var deviceCode: String
    public var interval: Duration
    public var expiresAt: Date
  }

  let store: TokenStore
  let session: URLSession
  let workOS = URL(string: "https://api.workos.com/user_management")!
  private var refreshing: Task<CloudTokens, Error>?
  /// Tokens for organizations other than the one the person is signed in to, by WorkOS id.
  private var organizationTokens: [String: CloudTokens] = [:]
  /// Bumped by each sign-out, so a refresh that was in flight then does not write tokens back.
  private nonisolated let signOuts = Mutex(0)
  /// Told the refresh token WorkOS refused, which no retry can mend.
  private nonisolated let refused = Mutex<(@Sendable (String) -> Void)?>(nil)

  public init(store: TokenStore = KeychainTokenStore(), session: URLSession = .shared) {
    self.store = store
    self.session = session
  }

  public nonisolated var tokens: CloudTokens? { store.load() }

  public nonisolated func onRefusal(_ act: @escaping @Sendable (String) -> Void) { refused.withLock { $0 = act } }

  func post(_ path: String, _ form: [String: String]) async throws -> (Int, [String: Any]) {
    var req = URLRequest(url: workOS.appendingPathComponent(path))
    req.httpMethod = "POST"
    req.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
    var c = URLComponents()
    c.queryItems = form.sorted { $0.key < $1.key }.map { URLQueryItem(name: $0.key, value: $0.value) }
    req.httpBody = Data((c.percentEncodedQuery ?? "").utf8)
    let (data, response) = try await session.data(for: req)
    let json = (try? JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
    return ((response as? HTTPURLResponse)?.statusCode ?? 0, json)
  }

  public func startDeviceFlow(_ env: CloudEnvironment) async throws -> DeviceCode {
    let (status, j) = try await post("authorize/device", ["client_id": env.workOSClientID])
    guard status == 200, let code = j["device_code"] as? String, let user = j["user_code"] as? String,
      let uri = (j["verification_uri_complete"] as? String).flatMap(URL.init(string:))
    else { throw BackendError(.failed, "Could not start sign-in (HTTP \(status))") }
    return DeviceCode(
      userCode: user, verificationURL: uri, deviceCode: code,
      interval: .seconds((j["interval"] as? Int) ?? 5),
      expiresAt: Date().addingTimeInterval(Double((j["expires_in"] as? Int) ?? 300)))
  }

  /// Polls until the person approves the code, then stores and returns the tokens.
  public func completeDeviceFlow(_ code: DeviceCode, _ env: CloudEnvironment) async throws -> CloudTokens {
    var interval = code.interval
    while Date() < code.expiresAt {
      try await Task.sleep(for: interval)
      let j: [String: Any]
      do {
        (_, j) = try await post("authenticate", [
          "client_id": env.workOSClientID, "grant_type": "urn:ietf:params:oauth:grant-type:device_code",
          "device_code": code.deviceCode,
        ])
      } catch let e as URLError where e.code != .cancelled {
        // A phone drops the connection whenever its app leaves the screen, as it does while the
        // person fetches a code from another app. The next poll picks the sign-in up again.
        continue
      }
      switch j["error"] as? String {
      case nil:
        guard let access = j["access_token"] as? String, let refresh = j["refresh_token"] as? String else {
          throw BackendError(.failed, "Sign-in returned no token")
        }
        let user = j["user"] as? [String: Any]
        let email = user?["email"] as? String ?? ""
        let name = [user?["first_name"] as? String, user?["last_name"] as? String].compactMap { $0 }
          .filter { !$0.isEmpty }.joined(separator: " ")
        let t = CloudTokens(accessToken: access, refreshToken: refresh, email: email, environment: env, name: name)
        try store.save(t)
        return t
      case "authorization_pending": continue
      case "slow_down": interval += .seconds(5)
      case "access_denied": throw BackendError(.unauthenticated, "Sign-in was declined")
      case "expired_token": throw BackendError(.unauthenticated, "The sign-in code expired")
      case let e?: throw BackendError(.failed, "Sign-in failed: \(e)")
      }
    }
    throw BackendError(.unauthenticated, "The sign-in code expired")
  }

  /// A fresh access token, refreshing when it expires within a minute. Concurrent callers share
  /// one refresh, because WorkOS consumes the refresh token.
  public func accessToken() async throws -> String {
    // The tokens and the sign-out count are read together, so a sign-out after this read makes the
    // refresh below discard what it renews instead of saving it over the sign-out.
    let (stored, epoch) = signOuts.withLock { count in (store.load(), count) }
    guard let t = stored else { throw BackendError(.unauthenticated, "Not signed in") }
    if let exp = t.expiresAt, exp.timeIntervalSinceNow > 60 { return t.accessToken }
    if let r = refreshing { return try await r.value.accessToken }
    let task = Task { try await refresh(t, epoch: epoch) }
    refreshing = task
    defer { refreshing = nil }
    return try await task.value.accessToken
  }

  /// An access token for one organization, which bosso asks for before an owner may manage it. The
  /// sign-in itself stays on the organization it is on.
  public func accessToken(organization: String) async throws -> String {
    let current = try await accessToken()
    // Nothing may suspend between the end of this wait and setting `refreshing`: two renewals would
    // spend the same refresh token.
    while let r = refreshing { _ = try? await r.value }
    let (stored, epoch) = signOuts.withLock { count in (store.load(), count) }
    guard let t = stored else { throw BackendError(.unauthenticated, "Not signed in") }
    if t.organization == organization { return current }
    if let held = organizationTokens[organization], held.subject == t.subject, let exp = held.expiresAt,
      exp.timeIntervalSinceNow > 60
    {
      return held.accessToken
    }
    let task = Task { try await refresh(t, epoch: epoch, organization: organization) }
    refreshing = task
    defer { refreshing = nil }
    _ = try await task.value
    guard let issued = organizationTokens[organization] else { throw BackendError(.unauthenticated, "Not signed in") }
    return issued.accessToken
  }

  /// Renews `t`, saving the result only while the sign-out count is still `epoch`, the count read
  /// together with `t`. With an `organization`, the token for it goes to `organizationTokens`, and
  /// the sign-in keeps its access token and takes only the new refresh token.
  func refresh(_ t: CloudTokens, epoch: Int, organization: String? = nil) async throws -> CloudTokens {
    var form = [
      "client_id": t.environment.workOSClientID, "grant_type": "refresh_token", "refresh_token": t.refreshToken,
    ]
    form["organization_id"] = organization ?? t.homeOrganization
    let (status, j) = try await post("authenticate", form)
    // Refused for one organization, the sign-in itself still counts.
    if organization != nil, [400, 401, 403].contains(status), !j.isEmpty {
      throw BackendError(.failed, "This organization could not be opened for changes. Try again.")
    }
    // Only WorkOS itself refuses a sign-in, and it answers in JSON. A page from something on the way,
    // an outage or a rate limit passes, and the stored sign-in still counts.
    if [400, 401, 403].contains(status), !j.isEmpty {
      refused.withLock { $0 }?(t.refreshToken)
      throw BackendError(.unauthenticated, "Your session could not be renewed. Sign in again to continue.")
    }
    guard status == 200, let access = j["access_token"] as? String, let refresh = j["refresh_token"] as? String else {
      throw BackendError(.offline, "Your sign-in could not be renewed just now. Try again.")
    }
    let issued = CloudTokens(
      accessToken: access, refreshToken: refresh, email: t.email, environment: t.environment, name: t.name)
    var kept = issued
    if organization != nil {
      kept.accessToken = t.accessToken
      kept.homeOrganization = t.homeOrganization ?? t.organization
    }
    // Checked and saved under the lock sign-out takes, so the two cannot interleave.
    try signOuts.withLock { count in
      guard count == epoch else { throw BackendError(.unauthenticated, "Not signed in") }
      try store.save(kept)
    }
    if let organization { organizationTokens[organization] = issued }
    return kept
  }

  /// Keeps a rename with the stored sign-in, so the next launch shows it.
  public nonisolated func setName(_ name: String) throws {
    try signOuts.withLock { _ in
      guard var t = store.load() else { return }
      t.name = name
      try store.save(t)
    }
  }

  public nonisolated func signOut() throws {
    try signOuts.withLock { count in
      count += 1
      try store.save(nil)
    }
  }
}
