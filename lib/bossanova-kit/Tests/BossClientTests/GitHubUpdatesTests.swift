import BossApp
import BossCore
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

@MainActor @Suite struct GitHubUpdatesTests {
  func repo(_ origin: String) -> Repository { Repository(id: Repository.key(originURL: origin), displayName: "web", originURL: origin) }

  func cloud(freeTier: Bool) throws -> (CloudBackend, RecordingHTTPClient) {
    var access = Bossanova_V1_GetCloudAccessStatusResponse()
    access.status.isFreeTier = freeTier
    var app = Bossanova_V1_ListGitHubAppReposResponse()
    app.repos = [("github.com/acme/web", true), ("github.com/acme/gone", false)].map { origin, installed in
      .with { ($0.repoOriginURL, $0.installed) = (origin, installed) }
    }
    app.unverifiedInstallations = [.with { $0.accountLogin = "Globex" }]
    let (status, repos): (Data, Data) = (try access.serializedBytes(), try app.serializedBytes())
    let http = RecordingHTTPClient(responder: { request in
      switch request.url.lastPathComponent {
      case "GetCloudAccessStatus": RecordingHTTPClient.ok(status)
      case "ListGitHubAppRepos": RecordingHTTPClient.ok(repos)
      default: RecordingHTTPClient.ok()
      }
    })
    let claims = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "")
    let tokens = CloudTokens(accessToken: "h.\(claims).s", refreshToken: "r", email: "user@example.com", environment: .production)
    return (CloudBackend(environment: .production, auth: CloudAuth(store: MemoryTokenStore(tokens)), httpClient: http), http)
  }

  @Test("the App's list says how fast a repository is @web-dashboard.AC558701") func theCloudReadsTheSpeed() async throws {
    let (backend, http) = try cloud(freeTier: false)
    #expect(try await backend.gitHubUpdates(repo("git@github.com:Acme/web.git")).speed == .instant(origin: "github.com/acme/web"))
    #expect(try await backend.gitHubUpdates(repo("https://github.com/acme/gone")).speed == .withinAMinute)
    #expect(try await backend.gitHubUpdates(repo("https://github.com/globex/site")).speed == .paused(account: "Globex"))
    try await backend.turnOffInstantUpdates(origin: "github.com/acme/web")
    let sent = try Bossanova_V1_DisconnectGitHubAppRepoRequest(serializedBytes: http.bodies(for: "DisconnectGitHubAppRepo")[0])
    #expect(sent.repoOriginURL == "github.com/acme/web")
    #expect(!GitHubUpdates.applies(to: repo("https://gitlab.com/acme/web")))
  }

  @Test("the free plan is not asked for the App's list, and needs Cloud @web-dashboard.AC558702") func theFreePlanNeedsCloud() async throws {
    let (backend, http) = try cloud(freeTier: true)
    #expect(try await backend.gitHubUpdates(repo("https://github.com/acme/web")) == GitHubUpdates(speed: .withinAMinute, needsCloud: true))
    #expect(http.bodies(for: "ListGitHubAppRepos").isEmpty)
  }

  @Test("after GitHub was opened the page turns instant by itself @web-dashboard.AC558701") func theReaderNoticesTheInstall() async throws {
    let fake = FakeBackend()
    var opened: [URL] = []
    let web = repo("https://github.com/acme/web")
    let reader = GitHubUpdatesReader(repository: web, pause: .milliseconds(1), backend: { fake }, open: { opened.append($0) })
    await reader.load()
    #expect(reader.updates?.label == "Within a minute")
    await reader.openGitHub()
    #expect(opened.map(\.host) == ["github.com"])
    fake.update { $0.gitHubUpdates[web.id] = GitHubUpdates(speed: .instant(origin: "github.com/acme/web")) }
    while reader.updates?.isInstant != true { await Task.yield() }
    await reader.turnOff()
    #expect(reader.updates?.speed == .withinAMinute)
  }
}
