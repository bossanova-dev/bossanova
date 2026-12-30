import BossApp
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// In place of the sessions while another phone or browser has the Free plan's place: which one, and
/// the way to use this iPhone instead. Apple takes no app that sells a plan outside its own payments,
/// so this neither offers one nor names a price.
struct NeedsPlaceForm: View {
  let model: AppModel
  @Dependency(\.date.now) var now
  @State private var plan: FreePlan?
  @State private var error: String?
  @State private var isMoving = false

  var body: some View {
    TokenForm {
      Section {
        if let plan {
          ForEach(plan.devices.filter(\.isIncluded)) { place in
            SetRow(place.name, place.lastUsedAt.map { "Last used \(RelativeTime.ago($0, now: now))" }) {
              StatusDot(text: "In use", intent: .success)
            }
          }
        } else if error == nil {
          LoadingNote()
        }
        if let error { ErrorNote(error) { Task { await read() } } }
        Button("Use this iPhone instead", action: move)
          .buttonStyle(.widePrimary)
          .listRowSeparator(.hidden)
          .disabled(isMoving)
      } header: {
        CardTitle(plan?.devicesTitle ?? "In use on another device")
      } footer: {
        FootNote("You can switch any time. Your agents keep working either way.")
      }
    }
    .task { await read() }
  }

  func read() async {
    do {
      let read = try await model.router.current.freePlan()
      plan = read
      error = nil
      // The place is free again, or there is no limit any more.
      if read?.isThisDeviceLeftOut != true { model.router.readAgain() }
    } catch { self.error = error.localizedDescription }
  }

  func move() {
    isMoving = true
    Task {
      do {
        _ = try await model.router.current.takeFreeDevicePlace()
        error = nil
        model.router.readAgain()
      } catch { self.error = error.localizedDescription }
      isMoving = false
    }
  }
}

/// Above the sessions, for somebody with more computers than Free covers: which are shown, and the
/// way to swap them. Closed, it stays away until another computer is left out.
struct ComputersLeftOutLine: View {
  let model: AppModel
  @State private var plan: FreePlan?
  @State private var isMoving = false
  @AppStorage("computersLeftOut.closed") private var closed = ""

  var ids: String { (plan?.leftOut ?? []).map(\.id).sorted().joined(separator: " ") }

  var body: some View {
    // Not a Group: an empty one never starts the task below.
    VStack(spacing: 0) {
      if let plan, let note = plan.leftOutNote, closed != ids {
        VStack(alignment: .leading, spacing: Scale.sp8) {
          Text(note).font(Face.small).foregroundStyle(Palette.title).fixedSize(horizontal: false, vertical: true)
          HStack(spacing: Scale.sp8) {
            // With several to choose from, Settings › Billing has them all.
            if plan.leftOut.count == 1, let only = plan.leftOut.first {
              Button("Show \(only.name) instead") { show(only) }.buttonStyle(.pill).disabled(isMoving)
            }
            Button("Close") { closed = ids }.buttonStyle(.pill)
          }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Phone.gutter)
        .padding(.vertical, Scale.sp6)
      }
    }
    .task { plan = try? await model.router.current.freePlan() }
  }

  func show(_ place: FreePlan.Place) {
    isMoving = true
    model.write("\(place.name) shows here within a minute") {
      defer { isMoving = false }
      plan = try await $0.showComputer(id: place.id)
    }
  }
}

/// The Billing page's card on what has the Free plan's places. It names no price and no way to buy.
struct FreePlanPlaces: View {
  let model: AppModel
  let plan: FreePlan
  let reload: () async -> Void

  var body: some View {
    Section(titled: "In use") {
      ForEach(plan.computers) { place in
        SetRow(place.name, FreePlan.computerDetail(place)) {
          if place.isIncluded {
            StatusDot(text: "Included", intent: .success)
          } else {
            Button("Use instead") {
              model.write("\(place.name) shows here within a minute") {
                _ = try await $0.showComputer(id: place.id)
                await reload()
              }
            }
            .buttonStyle(.pill)
          }
        }
      }
      ForEach(plan.devices.filter(\.isIncluded)) { place in
        SetRow("Phone or browser") { SetValue(text: place.isThisDevice ? "This iPhone" : place.name) }
      }
    }
  }
}
