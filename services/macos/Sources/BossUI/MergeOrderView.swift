import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

// The order the finished pull requests should merge in (MergeOrder.tsx).

/// Opens the merge order, once a repository has more than one pull request to merge.
struct MergeOrderButton: View {
  let sessions: [Session]
  let model: AppModel

  var body: some View {
    if model.canChangeStacks, !MergePlace.all(in: sessions).isEmpty {
      Button("Merge order") { model.isMergeOrderShown = true }
        .pillButton(small: true)
        .fixedSize()
        .help("Merge the finished pull requests with the fewest rebases")
    }
  }
}

struct MergeOrderView: View {
  let model: AppModel
  @SharedReader(.sessions) var list
  @Environment(\.dismiss) var dismiss
  /// A repository stays while its run takes its pull requests off the list.
  @State var places: [MergePlace] = []

  var body: some View {
    let now = MergePlace.all(in: list.sessions)
    VStack(alignment: .leading, spacing: 0) {
      VStack(alignment: .leading, spacing: Scale.sp4) {
        Text("Ready to merge").font(.title3.bold())
        Text("The order with the fewest rebases. One that fails is left out.").foregroundStyle(Palette.secondary)
      }
      .padding(Scale.sp20)
      Divider()
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp24) {
          if places.isEmpty { Text("Nothing waits for a merge.") }
          ForEach(places) { MergePlaceView(place: $0, sessions: list.sessions, model: model) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Scale.sp20)
      }
      .frame(height: 380)
      Divider()
      HStack {
        Spacer()
        Button("Done") { dismiss() }.keyboardShortcut(.defaultAction)
      }
      .padding(Scale.sp12)
    }
    .font(.system(size: Scale.fsSmall))
    .foregroundStyle(Palette.body)
    .frame(width: 560)
    .onChange(of: now, initial: true) { places += now.filter { !places.contains($0) } }
  }
}

/// One repository's order, kept current, and the button that merges it.
struct MergePlaceView: View {
  let place: MergePlace
  let sessions: [Session]
  let model: AppModel
  @SharedReader var reading: MergeOrderReading?

  init(place: MergePlace, sessions: [Session], model: AppModel) {
    (self.place, self.sessions, self.model) = (place, sessions, model)
    _reading = SharedReader(.mergeOrder(place))
  }

  var body: some View {
    let order = reading?.order ?? MergeOrder()
    VStack(alignment: .leading, spacing: 0) {
      HStack {
        Text(place.name).font(.system(size: Scale.fs14, weight: .semibold)).foregroundStyle(Token.text).accessibilityAddTraits(.isHeader)
        Spacer(minLength: Scale.sp12)
        Group {
          if order.isRunning {
            Button("Stop after this one") { model.stopMerging(place) }.secondaryButton()
          } else if !order.groups.isEmpty {
            Button("Merge in this order") { model.startMerging(place, order.picks) }.primaryButton()
          }
        }
        .disabled(model.isChangingStack(place.id))
      }
      .frame(minHeight: Scale.hCtl)
      if let error = $reading.loadError {
        Text(error.localizedDescription).foregroundStyle(Token.red)
      } else if reading == nil {
        HStack(spacing: Scale.sp8) {
          ProgressView().controlSize(.small)
          Text("Working out the order").foregroundStyle(Palette.secondary)
        }
      } else if order.groups.isEmpty {
        Text("Nothing waits for a merge.")
      }
      ForEach(Array(order.groups.enumerated()), id: \.element.id) { at, group in
        heading("\(at + 1). \(group.title)")
        ForEach(group.items) { row($0, note: group.note($0)) }
      }
      if let last = reading?.lastRun {
        heading("Last time")
        Text("\(last.summary.text).")
        ForEach(last.groups) { group in
          ForEach(group.items.filter(\.isSkipped)) { row($0, note: group.note($0)) }
        }
      }
    }
    .accessibilityElement(children: .contain)
    .accessibilityLabel(place.name)
  }

  func heading(_ words: String) -> some View {
    Text(words)
      .font(.system(size: Scale.fsMini, weight: .medium))
      .foregroundStyle(Palette.secondary)
      .padding(.top, Scale.sp12)
      .padding(.bottom, Scale.sp4)
      .accessibilityAddTraits(.isHeader)
  }

  func row(_ item: MergeOrder.Item, note: String) -> some View {
    let session = sessions.first { $0.id == item.sessionID }
    return HStack(alignment: .firstTextBaseline, spacing: Scale.sp12) {
      Button {
        model.isMergeOrderShown = false
        model.open(sessionID: item.sessionID)
      } label: {
        HStack(spacing: Scale.sp6) {
          Text(verbatim: "#\(item.prNumber)").monospacedDigit().foregroundStyle(Palette.secondary)
          if let session {
            if session.isNameLoading {
              LoadingName(seed: session.id)
            } else {
              Text(session.displayTitle).foregroundStyle(Token.text).lineLimit(1).truncationMode(.tail)
            }
          }
        }
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .disabled(session == nil)
      Spacer(minLength: 0)
      Text(note)
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(item.isSkipped ? Token.orange : Palette.secondary)
        .multilineTextAlignment(.trailing)
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: 260, alignment: .trailing)
    }
    .padding(.vertical, Scale.sp4)
  }
}
