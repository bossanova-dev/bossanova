import Foundation
import Testing

@testable import BossCore

struct SetupWordsTests {
  @Test("no setup check tells a person to run a command @onboarding-auth.AC543003") func plainWords() throws {
    let checks = ["daemon-running", "repo-registered", "agent-runner", "agent-cli-on-path", "gh-auth", "node-on-daemon-path", "tmux-on-daemon-path"]
    for id in checks {
      let words = SetupWords(
        SetupFinding(id: id, title: "Agent CLI on daemon PATH", status: .missing, recommendation: "Run gh auth login.", fixCommand: "gh auth login"))
      #expect(!words.help.isEmpty)
      for text in [words.title, words.help] {
        #expect(!text.contains("PATH") && !text.contains("Run ") && !text.localizedCaseInsensitiveContains("daemon"), "\(id): \(text)")
      }
    }
    #expect(SetupWords(SetupFinding(id: "gh-auth", title: "", status: .missing)).isGitHubSignIn)
    #expect(!SetupWords(SetupFinding(id: "gh-auth", title: "", status: .ok)).isGitHubSignIn)
  }

  @Test("reads a repository from what a person types or pastes @repos.AC543001") func addresses() {
    for typed in ["acme/web", " https://github.com/acme/web.git ", "git@github.com:acme/web.git", "https://github.com/acme/web/"] {
      #expect(RepoAddress.repository(typed)?.id == "github.com/acme/web", "\(typed)")
      #expect(RepoAddress.repository(typed)?.displayName == "web")
    }
    for typed in ["", "web", "acme web", "--upload-pack=x/y", "~/Code/web"] { #expect(RepoAddress.repository(typed) == nil, "\(typed)") }
  }
}
