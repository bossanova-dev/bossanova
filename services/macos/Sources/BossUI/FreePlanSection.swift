import BossApp
import BossClient
import BossCore
import SwiftUI

/// The Billing page's card for an account on the Free plan, as the web's: what it covers, what has
/// the places, and the way to move one to another computer.
struct FreePlanSection: View {
  let model: AppModel
  let organizationID: String
  @State var plan: FreePlan
  @State private var error: String?
  @State private var isMoving = false

  var body: some View {
    SettingsSection("Free plan") {
      SettingsRow(plan.covers ?? "", description: error ?? FreePlan.offer) {
        Button("Start Cloud") { model.openExternal(model.webURL("\(organizationID)/subscribe")) }.pillButton(small: true)
      }
      ForEach(plan.computers) { place in
        SettingsRow(place.name, description: FreePlan.computerDetail(place)) {
          status(place)
          if !place.isIncluded {
            Button("Use instead") { show(place) }.pillButton(small: true).disabled(isMoving)
          }
        }
      }
      ForEach(plan.listedDevices) { place in
        SettingsRow(place.name, description: detail(place)) { status(place) }
      }
    }
  }

  func status(_ place: FreePlan.Place) -> some View {
    StatusDot(text: place.isIncluded ? "Included" : "Needs Cloud", intent: place.isIncluded ? .success : .muted)
  }

  func detail(_ place: FreePlan.Place) -> String {
    if !place.isIncluded { return place.isIPhone ? "Open the app on it to switch" : "Open Bossanova in it to switch" }
    return place.lastUsedAt.map { "Last used \(SettingsDate.monthDay($0, now: Date()))" } ?? ""
  }

  func show(_ place: FreePlan.Place) {
    isMoving = true
    Task {
      do {
        if let moved = try await model.router.current.showComputer(id: place.id) { plan = moved }
        error = nil
      } catch { self.error = error.localizedDescription }
      isMoving = false
    }
  }
}
