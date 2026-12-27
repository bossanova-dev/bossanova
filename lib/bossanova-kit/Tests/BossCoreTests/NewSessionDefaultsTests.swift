import Foundation
import Testing

@testable import BossCore

/// After services/web/src/features/sessions/lib/draftDefaults.test.ts (resolveDraft).
@Suite struct NewSessionDefaultsTests {
  let repositories = ["api", "studio", "web"].map {
    Repository(id: $0, displayName: $0, originURL: "https://github.com/acme/\($0)")
  }

  func session(_ repo: String, daemon: String, agent: String, at seconds: TimeInterval) -> Session {
    var s = Session(id: "\(repo)-\(seconds)", title: repo, repoOriginURL: "https://github.com/acme/\(repo)")
    s.daemonID = daemon
    s.agentName = agent
    s.createdAt = Date(timeIntervalSince1970: seconds)
    return s
  }

  var sessions: [Session] {
    [
      session("web", daemon: "kamikai", agent: "claude", at: 100),
      session("studio", daemon: "delta", agent: "codex", at: 300),
      session("studio", daemon: "kamikai", agent: "claude", at: 200),
    ]
  }

  @Test func theRepositoryIsTheFilteredOneElseTheLastUsedElseTheFirst() {
    let filtered = Repository.key(originURL: "https://github.com/acme/web")
    #expect(NewSessionDefaults.repository(repositories, sessions: sessions, filteredTo: filtered)?.id == "web")
    #expect(NewSessionDefaults.repository(repositories, sessions: sessions, filteredTo: nil)?.id == "studio")
    #expect(NewSessionDefaults.repository(repositories, sessions: [], filteredTo: nil)?.id == "api")
    // The one last used here wins over a newer session, such as a schedule's, until it is gone.
    let last = Repository.key(originURL: repositories.first { $0.id == "api" }!.originURL)
    #expect(NewSessionDefaults.repository(repositories, sessions: sessions, filteredTo: nil, lastUsed: last)?.id == "api")
    #expect(NewSessionDefaults.repository(repositories, sessions: sessions, filteredTo: nil, lastUsed: "gone")?.id == "studio")
  }

  @Test func theDaemonAndAgentAreTheRepositorysNewestWhileOfferedElseTheFirst() {
    let studio = repositories[1]
    #expect(NewSessionDefaults.machine(["alpha", "delta", "kamikai"], repository: studio, sessions: sessions) == "delta")
    #expect(NewSessionDefaults.machine(["alpha", "kamikai"], repository: studio, sessions: sessions) == "alpha")
    #expect(NewSessionDefaults.agent(["claude", "codex"], repository: studio, sessions: sessions) == "codex")
    #expect(NewSessionDefaults.agent(["claude"], repository: studio, sessions: sessions) == "claude")
    #expect(NewSessionDefaults.agent(["claude", "codex"], repository: repositories[0], sessions: sessions) == "claude")
  }
}
