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
    Form {
      Section("General") {
        if isOwner {
          Toggle(isOn: Binding(get: { hosting?.isEnabled ?? false }, set: { on in save { $0.isEnabled = on } })) {
            Text(Self.hostingTitle)
            Text(Self.hostingNote)
          }
          .disabled(hosting == nil || isSaving)
          Picker(selection: Binding(get: { hosting?.isLinkSharingEnabled ?? false }, set: { on in save { $0.isLinkSharingEnabled = on } })) {
            Text("Members").tag(false)
            Text("Anyone with the link").tag(true)
          } label: {
            Text("Who can view")
            Text(audience)
          }
          .disabled(hosting == nil || isSaving)
        } else {
          LabeledContent {
            Text("Set by owners")
          } label: {
            Text(Self.hostingTitle)
            Text(Self.hostingNote)
          }
          LabeledContent {
            Text(hosting?.isLinkSharingEnabled == true ? "Anyone with the link" : "Members")
          } label: {
            Text("Who can view")
            Text(audience)
          }
        }
        if let error { Text(error).foregroundStyle(Color.bossDanger) }
      }
      Section("Your own host") {
        if machines.isEmpty { Text("No daemons in this organization.").foregroundStyle(Palette.secondary) }
        ForEach(machines) { m in
          NavigationLink {
            MachineSettingsPage(model: model, machine: m)
          } label: {
            LabeledContent {
              Text(ProofHosting.publishing(ownBucket: ownBucket[m.id], hosting: hosting, isOnline: m.isOnline))
                .foregroundStyle(Palette.secondary)
            } label: {
              Label(m.hostname.isEmpty ? m.id : m.hostname, web: .device)
            }
          }
          .disabled(!m.isOnline)
        }
      }
    }
    .tokenForm()
    .navigationTitle("Review pages")
    .task {
      do {
        hosting = try await router.current.proofHosting(organizationID: organizationID)
      } catch {
        self.error = error.localizedDescription
      }
    }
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
