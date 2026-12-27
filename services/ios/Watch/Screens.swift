import BossCore
import SwiftUI

/// The app: a list, one page for each thing that needs the person, and an answer over either.
struct WatchRoot: View {
  @Bindable var model: WatchModel
  @Environment(\.scenePhase) private var phase
  @Environment(\.isLuminanceReduced) private var isDimmed

  var body: some View {
    // An answer takes the screen's place and is not presented over it, because watchOS will not open
    // its dictation from under a cover.
    ZStack {
      if let exchange = model.exchange {
        ExchangeScreen(exchange: exchange, model: model).id(exchange.id).transition(.opacity)
      } else {
        NavigationStack {
          ListScreen(model: model).navigationDestination(isPresented: $model.isPageOpen) { SessionPages(model: model) }
        }
        .transition(.opacity)
      }
    }
    .animation(.smooth(duration: 0.25), value: model.exchange?.id)
    .redacted(reason: isDimmed ? .privacy : [])
    .tint(Ink.accent)
    .onOpenURL { model.open($0) }
    .task(id: phase == .active) {
      guard phase == .active else { return }
      while !Task.isCancelled {
        await model.refresh()
        try? await Task.sleep(for: .seconds(15))
      }
    }
  }
}

struct ListScreen: View {
  let model: WatchModel

  var body: some View {
    Group {
      if let state = model.state {
        if state.isSignedIn { list(state) } else { Notice(symbol: "iphone", title: "Sign in on your iPhone", text: "Then whatever needs you shows up here.") }
      } else if model.isInReach {
        ProgressView().controlSize(.large)
      } else {
        Notice(symbol: "iphone.slash", title: "Your iPhone is out of reach", text: "Bossanova on your watch works through it.")
      }
    }
    .navigationTitle("Bossanova")
    .navigationBarTitleDisplayMode(.inline)
  }

  private func list(_ state: WatchState) -> some View {
    List {
      if state.needs.isEmpty {
        VStack(spacing: 6) {
          Image(systemName: "checkmark.circle.fill").font(.system(size: 34)).foregroundStyle(Ink.green)
          Text("Nothing needs you").font(.headline)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, state.working.isEmpty ? 26 : 8)
        .listRowBackground(Color.clear)
        .accessibilityElement(children: .combine)
      } else {
        Section("Needs you") {
          ForEach(state.needs) { row($0) }
          if state.needsLeftOut > 0 { more(state.needsLeftOut) }
        }
      }
      if !state.working.isEmpty {
        Section("Working") {
          ForEach(state.working) { row($0) }
          if state.workingCount > state.working.count { more(state.workingCount - state.working.count) }
        }
      }
      if !model.isInReach { OutOfReach(since: state.asOf) }
    }
    .animation(.snappy, value: state.needs.map(\.id))
  }

  private func row(_ item: WatchItem) -> some View {
    Button { model.open(item.id) } label: {
      VStack(alignment: .leading, spacing: 2) {
        Byline(item: item)
        Text(item.line).lineLimit(2).privacySensitive()
      }
      .padding(.vertical, 4)
    }
    .accessibilityElement(children: .combine)
  }

  private func more(_ count: Int) -> some View {
    Text("\(count) more on your iPhone").font(.footnote).foregroundStyle(Ink.dim).listRowBackground(Color.clear)
  }
}

private struct OutOfReach: View {
  let since: Date
  var body: some View {
    TimelineView(.everyMinute) {
      Text("Your iPhone is out of reach. This is from \(RelativeTime.ago(since, now: $0.date)).")
    }
    .font(.footnote).foregroundStyle(Ink.dim).listRowBackground(Color.clear)
  }
}

struct Notice: View {
  let symbol: String
  let title: String
  let text: String
  var body: some View {
    VStack(spacing: 6) {
      Image(systemName: symbol).font(.system(size: 34)).foregroundStyle(Ink.dim)
      Text(title).font(.headline)
      Text(text).font(.footnote).foregroundStyle(Ink.dim)
    }
    .multilineTextAlignment(.center)
    .padding(.horizontal, 8)
    .accessibilityElement(children: .combine)
  }
}

/// Everything that needs the person, a page each, turned with the Digital Crown. One at work has a
/// page to itself.
struct SessionPages: View {
  @Bindable var model: WatchModel

  private var needs: [WatchItem] { model.state?.needs ?? [] }

  var body: some View {
    Group {
      if needs.contains(where: { $0.id == model.page }) {
        TabView(selection: $model.page) {
          ForEach(Array(needs.enumerated()), id: \.element.id) { i, item in
            SessionPage(item: item, place: needs.count > 1 ? "\(i + 1) of \(needs.count)" : "", model: model)
              .containerBackground(item.kind.color.gradient.opacity(0.32), for: .tabView)
              .tag(item.id)
          }
        }
        .tabViewStyle(.verticalPage)
      } else if let item = model.state?.item(model.page) {
        SessionPage(item: item, place: "", model: model).containerBackground(item.kind.color.gradient.opacity(0.22), for: .navigation)
      } else {
        Notice(symbol: "checkmark.circle", title: "All done here", text: "This session needs nothing more from you.")
      }
    }
    .navigationBarTitleDisplayMode(.inline)
  }
}

struct SessionPage: View {
  let item: WatchItem
  /// "2 of 5", or empty for the only one.
  let place: String
  let model: WatchModel
  @State private var ticked: Set<Int> = []
  @State private var isRead = false
  @State private var scroll = ScrollPosition()

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 7) {
        Byline(item: item)
        Asked(item: item, isRead: $isRead)
        OtherActions(item: item, ticked: $ticked, send: { model.send($0, to: item) }, reply: { model.reply(to: item) })
      }
      // The Digital Crown's dots are on the right.
      .padding(.leading, 6)
      .padding(.trailing, 11)
      .padding(.bottom, MainAction.isShown(for: item, ticked: ticked) ? 62 : 24)
    }
    .scrollPosition($scroll)
    .thumbBar(isShown: MainAction.isShown(for: item, ticked: ticked)) {
      MainAction(
        item: item, ticked: ticked, isRead: isRead, send: { model.send($0, to: item) }, reply: { model.reply(to: item) },
        merge: { model.askMerge(item) }, readOn: { withAnimation { scroll.scrollTo(edge: .bottom) } })
    }
    .toolbar {
      if !place.isEmpty {
        ToolbarItem(placement: .topBarTrailing) {
          Text(place).font(.footnote.weight(.semibold)).monospacedDigit().foregroundStyle(Ink.dim).fixedSize().accessibilityLabel("Page \(place)")
        }
      }
    }
    .onChange(of: item.mark) { (ticked, isRead) = ([], false) }
    // The iPhone's app switcher and Dock offer this session while it is on the wrist.
    .userActivity(WatchItem.activity) { activity in
      activity.title = item.session
      activity.userInfo = ["session_id": item.sessionID]
      activity.isEligibleForHandoff = true
    }
  }
}
