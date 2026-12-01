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
    SettingsPage("Billing", lede: error) {
      if let billing {
        SettingsSection("Plan") {
          if let plan = billing.summary(now: now) {
            SettingsRow(plan.title, description: plan.detail) {
              Button("Manage", action: openPortal).ghostButton().disabled(isOpening)
            }
          } else {
            SettingsEmptyRow(note: "No subscription. Subscribe to use daemons, the scheduler, triggers, webhooks and hosted review pages.") {
              Button("Subscribe") { NSWorkspace.shared.open(webURL("\(organizationID)/subscribe")) }.pillButton(.accent, small: true)
            }
          }
        }
        SettingsSection("Cloud features") {
          SettingsRow("Cloud access", description: "Daemons, scheduler, triggers, webhooks and hosted review pages") {
            StatusDot(
              text: billing.isCloudAccessActive ? "Included" : "Not included",
              intent: billing.isCloudAccessActive ? .success : .muted)
          }
        }
        if billing.hasSubscription {
          SettingsSection("Billing details") {
            SettingsRow("Invoices, payment method and address", description: "Managed in Stripe") {
              Button(action: openPortal) {
                Text("Open")
                Image(web: .ext, size: Scale.iconMd)
              }
              .ghostButton()
              .disabled(isOpening)
            }
          }
        }
      }
    }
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
