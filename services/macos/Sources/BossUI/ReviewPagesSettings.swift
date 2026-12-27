import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// An organization's Review pages settings, as the web's: whether Bossanova hosts its review
/// pages and who may open them, set by owners, then each of its daemons and where it publishes.
struct ReviewPagesPage: View {
  let model: AppModel
  let organizationID: String
  @SharedReader(.organizations) var organizations
  @SharedReader(.machines) var allMachines
  @Dependency(\.backend) var router
  @State var hosting: ProofHosting?
  @State var ownBucket: [String: Bool] = [:]
  @State var isSaving = false
  @State var error: String?

  static let hostingTitle = "Host review pages on Bossanova"
  static let hostingNote =
    "On by default; an owner can turn it off. Keeps each page for 90 days. Code from private repositories is stored on Bossanova’s servers"

  var org: Organization? { organizations.first { $0.id == organizationID } }
  var isOwner: Bool { org?.isOwner ?? false }
  var machines: [Machine] { allMachines.filter { $0.organizationID == organizationID } }

  var body: some View {
    SettingsPage("Review pages", lede: hosting == nil ? nil : error) {
      SettingsSection("General") {
        if hosting == nil {
          SettingsReadRow(loading: "Loading…", error: error, read: load)
        } else {
          SettingsRow(Self.hostingTitle, description: Self.hostingNote) {
            if isOwner {
              SettingsToggle(
                label: Self.hostingTitle,
                isOn: Binding(get: { hosting?.isEnabled ?? false }, set: { on in save { $0.isEnabled = on } }))
                .disabled(isSaving)
            } else {
              SettingsValue(text: "Set by owners")
            }
          }
          SettingsRow("Who can view", description: audience) {
            if isOwner {
              SettingsSelect(
                label: "Who can view",
                selection: Binding(get: { hosting?.isLinkSharingEnabled ?? false }, set: { on in save { $0.isLinkSharingEnabled = on } }),
                options: [(false, "Members"), (true, "Anyone with the link")])
                .disabled(isSaving)
            } else {
              SettingsValue(text: hosting?.isLinkSharingEnabled == true ? "Anyone with the link" : "Members")
            }
          }
        }
      }
      SettingsSection("Your own host") {
        ForEach(machines) { m in
          SettingsNavLink(
            icon: .computer, title: m.hostname.isEmpty ? m.id : m.hostname,
            description: ProofHosting.publishing(ownBucket: ownBucket[m.id], hosting: hosting, isOnline: m.isOnline)
          ) {
            MachineSettingsPage(model: model, machine: m)
          }
          .disabled(!m.isOnline)
        }
        if machines.isEmpty { SettingsEmptyRow($allMachines.emptyNote("No computers in this organization."), model: model) }
      }
    }
    .task { await load() }
    .task(id: machines.map(\.id)) {
      // Each daemon's bucket fills in as it answers, so one slow or offline daemon never holds
      // the list back.
      let backend = router.current
      await withTaskGroup(of: (String, Bool?).self) { group in
        for m in machines where m.isOnline {
          group.addTask { (m.id, try? await backend.machineSettings(machineID: m.id).hasOwnProofBucket) }
        }
        for await (id, own) in group { if let own { ownBucket[id] = own } }
      }
    }
  }

  func load() async {
    do {
      hosting = try await router.current.proofHosting(organizationID: organizationID)
      error = nil
    } catch {
      self.error = error.localizedDescription
    }
  }

  var audience: String {
    hosting?.isLinkSharingEnabled == true ? "Anyone with the link" : "Signed-in members of \(org?.name ?? "the organization")"
  }

  func save(_ change: (inout ProofHosting) -> Void) {
    guard var next = hosting else { return }
    change(&next)
    let before = hosting
    hosting = next
    isSaving = true
    Task {
      do {
        hosting = try await router.current.setProofHosting(organizationID: organizationID, next)
        error = nil
      } catch {
        hosting = before
        self.error = error.localizedDescription
      }
      isSaving = false
    }
  }
}
