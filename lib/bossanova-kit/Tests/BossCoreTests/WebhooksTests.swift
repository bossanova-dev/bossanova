import Foundation
import Testing

@testable import BossCore

@Suite struct WebhooksTests {
  @Test func aWebhookIsNamedByItsDescriptionElseItsEndpoint() {
    #expect(OrgWebhook(id: "w", url: "https://ci.acme.dev/hook").title == "ci.acme.dev/hook")
    #expect(OrgWebhook(id: "w", url: "https://ci.acme.dev/hook", description: " Team ").title == "Team")
  }

  @Test func aWithheldURLIsNeverShownAndTwoNeverShareAName() {
    let a = OrgWebhook(id: "w1", url: "", isRetireOnly: true)
    let b = OrgWebhook(id: "w2", url: "", description: "Old CI", isRetireOnly: true)
    #expect(a.endpointName == "URL hidden (w1)")
    #expect(b.endpointName == "Old CI (URL hidden, w2)")
  }

  @Test func deliveryStatusesReadLikeTheWeb() {
    #expect(WebhookDelivery(id: "d", eventType: "e", status: "in_flight").statusLabel == "Sending")
    #expect(WebhookDelivery(id: "d", eventType: "e", status: "succeeded").statusIntent == .success)
    // A status this build does not know reads as Unknown rather than failing the row.
    #expect(WebhookDelivery(id: "d", eventType: "e", status: "brand_new").statusLabel == "Unknown")
    #expect(WebhookDelivery(id: "d", eventType: "e", status: "failed").responseText == "No response")
    #expect(WebhookDelivery(id: "d", eventType: "e", status: "failed", lastResponseCode: 502).responseText == "502")
  }
}
