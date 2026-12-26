import Testing

@testable import BossCore

@Suite struct SettingsFormsTests {
  @Test func inviteEmailsAreSplitLoweredAndDistinct() throws {
    #expect(try InviteEmails.parse("Sam@acme.dev, lee@acme.dev;\nsam@acme.dev") == ["sam@acme.dev", "lee@acme.dev"])
    #expect(throws: InviteEmails.NotAnAddress(entry: "lee")) { try InviteEmails.parse("sam@acme.dev lee") }
  }

  @Test func aWebhookNeedsANameAnHTTPSEndpointAndAnEvent() {
    var draft = WebhookDraft()
    #expect(draft.problem(isNew: true) == "Give the webhook a name")
    draft.name = "Builds"
    draft.url = "http://hooks.acme.dev"
    #expect(draft.problem(isNew: true) == "The endpoint must be an https URL")
    draft.url = "https://hooks.acme.dev/x"
    #expect(draft.problem(isNew: true) == "Choose at least one event")
    draft.eventTypes = ["session.merged"]
    #expect(draft.problem(isNew: true) == nil)
  }
}
