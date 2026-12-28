import Foundation
import Testing

@testable import BossCore

struct RepoAddressTests {
  @Test("reads a repository from what a person types or pastes @repos.AC543001") func addresses() {
    for typed in ["acme/web", " https://github.com/acme/web.git ", "git@github.com:acme/web.git", "https://github.com/acme/web/"] {
      #expect(RepoAddress.repository(typed)?.id == "github.com/acme/web", "\(typed)")
      #expect(RepoAddress.repository(typed)?.displayName == "web")
    }
    for typed in ["", "web", "acme web", "--upload-pack=x/y", "~/Code/web"] { #expect(RepoAddress.repository(typed) == nil, "\(typed)") }
  }
}
