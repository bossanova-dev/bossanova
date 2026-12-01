import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// An organization's Billing page, owners only, as the web's: its plan, whether cloud features
/// are included, and Stripe's portal for invoices, the payment method and the address. With no
/// subscription it offers the web's subscribe flow.
struct BillingPage: View {
  let model: AppModel
  let organizationID: String
  @Dependency(\.backend) var router
  @Dependency(\.date.now) var now
  @State var billing: OrgBilling?
  @State var error: String?
  @State var isOpening = false

  var body: some View {
    Form {
      if let error { Text(error).foregroundStyle(Color.bossDanger) }
      if let billing {
        Section("Plan") {
          if let plan = billing.summary(now: now) {
            LabeledContent {
              Button("Manage", action: openPortal).disabled(isOpening)
            } label: {
              Text(plan.title)
              Text(plan.detail)
            }
          } else {
            LabeledContent {
              Button("Subscribe") { NSWorkspace.shared.open(webURL("\(organizationID)/subscribe")) }.primaryButton()
            } label: {
              Text("No subscription")
              Text("Subscribe to use daemons, the scheduler, triggers, webhooks and hosted review pages.")
            }
          }
        }
        Section("Cloud features") {
          LabeledContent {
            StatusDot(
              text: billing.isCloudAccessActive ? "Included" : "Not included",
              intent: billing.isCloudAccessActive ? .success : .muted)
          } label: {
            Text("Cloud access")
            Text("Daemons, scheduler, triggers, webhooks and hosted review pages")
          }
        }
        if billing.hasSubscription {
          Section("Billing details") {
            LabeledContent {
              Button("Open", action: openPortal).disabled(isOpening)
            } label: {
              Text("Invoices, payment method and address")
              Text("Managed in Stripe")
            }
          }
        }
      } else if error == nil {
        Text("Loading…").foregroundStyle(Palette.secondary)
      }
    }
    .tokenForm()
    .navigationTitle("Billing")
    .task {
      do {
        billing = try await router.current.billing(organizationID: organizationID)
      } catch {
        self.error = error.localizedDescription
      }
    }
  }

  func webURL(_ path: String) -> URL {
    (model.account?.environment?.webURL ?? CloudEnvironment.production.webURL).appendingPathComponent(path)
  }

  func openPortal() {
    isOpening = true
    Task {
      do {
        let url = try await router.current.billingPortalURL(
          organizationID: organizationID, returnURL: webURL("\(organizationID)/settings/billing"))
        NSWorkspace.shared.open(url)
        error = nil
      } catch {
        self.error = error.localizedDescription
      }
      isOpening = false
    }
  }
}
