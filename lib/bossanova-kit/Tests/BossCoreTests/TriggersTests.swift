import Foundation
import Testing

@testable import BossCore

@Suite struct TriggersTests {
  @Test func decisionsReadAsTheWebWordsThem() {
    #expect(TriggerRun.reasonText("matched") == "Matched every filter")
    #expect(TriggerRun.reasonText("gate_failed:exit 2") == "The gate script could not run (exit 2)")
    // The server documents the field as open-ended: an unknown code shows raw, never hidden.
    #expect(TriggerRun.reasonText("brand_new_reason") == "brand_new_reason")
    #expect(TriggerRun.reasonText("") == "")
  }

  @Test func firesOnNamesGitHubEventsFromTheCatalog() {
    let gh = OrgTrigger(
      id: "t", name: "n", isEnabled: true, typeName: "github",
      kind: .github(eventTypes: ["issues.labeled", "push"]), repoOriginURL: "")
    #expect(gh.firesOn(eventNames: ["issues.labeled": "Issue labeled"]) == "Issue labeled, push")
    let http = OrgTrigger(id: "h", name: "n", isEnabled: true, typeName: "http", kind: .http(endpointPath: "/x"), repoOriginURL: "")
    #expect(http.firesOn() == "HTTP request")
  }

  @Test func statusesReadLikeTheWeb() {
    #expect(TriggerRun.Status(rawValue: 7) == .launched && TriggerRun.Status.launched.intent == .success)
    #expect(TriggerRun.Status.failed.label == "Failed" && TriggerRun.Status.failed.intent == .danger)
    #expect(TriggerRun.Status(rawValue: 99) == nil)
  }
}
