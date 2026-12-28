import BossCore
import Testing

@testable import BossClient

struct NewSessionNameTests {
  @Test("a session nobody named still has a name, which bossd insists on @onboarding-auth.AC551803") func neverNameless() {
    let web = Repository(id: "github.com/acme/web", displayName: "web", originURL: "")
    func name(_ kind: NewSession.Kind = .quickChat, _ title: String = "", _ message: String = "", pr: Int? = nil, issue: IssueOption? = nil) -> String {
      NewSession(kind: kind, repository: web, machineID: "m", baseBranch: "main", title: title, firstMessage: message, pullRequest: pr, issue: issue).name
    }
    #expect(name(.quickChat, " Tidy up ", "Remove the old flags") == "Tidy up")
    #expect(name(.quickChat, "", "Show me around this project: what it does.") == "Show me around this project")
    #expect(name(.issue, "", "Go", issue: IssueOption(id: "WEB-7", title: "Dark mode")) == "[WEB-7] Dark mode")
    #expect(name(.existingPullRequest, pr: 12) == "Pull request #12")
    #expect(name() == "Quick chat")
    #expect(name(.newPullRequest) == "New session")
  }
}
