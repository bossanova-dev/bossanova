import BossCore
import SwiftUI
import WatchKit

/// An answer from the first word to the tick, in one place, so nothing jumps between screens.
struct ExchangeScreen: View {
  let exchange: Exchange
  let model: WatchModel

  private var item: WatchItem { exchange.item }

  var body: some View {
    NavigationStack {
      ZStack {
        switch exchange.phase {
        case .listening: ListeningScreen(item: item, canHear: model.state?.hears == true) { model.send($0, to: item) }
        case .confirming: ConfirmMerge(item: item, merge: { model.send(.merge, to: item) }, cancel: { model.exchange = nil })
        case .sending: Outcome(symbol: nil, title: exchange.busyTitle, words: exchange.quote)
        case .sent: Outcome(symbol: "checkmark.circle.fill", color: Ink.green, title: exchange.doneTitle, words: exchange.doneWords)
        case .waiting:
          Outcome(symbol: "iphone.slash", color: Ink.yellow, title: "Waiting for your iPhone", words: "It goes by itself once your iPhone is back in reach.")
        case .movedOn:
          Outcome(symbol: "arrow.turn.up.right", color: Ink.dim, title: "\(item.agent) moved on", words: "That was answered or changed in the meantime, so nothing was sent.")
        case .failed(let why): Failed(why: why, words: exchange.words, retry: retry) { model.exchange = nil }
        }
      }
      .animation(.snappy(duration: 0.25), value: exchange.phase)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button { model.exchange = nil } label: {
            Label(exchange.phase == .listening || exchange.phase == .confirming ? "Cancel" : "Close", systemImage: "xmark").foregroundStyle(.white)
          }
          .tint(nil)
        }
      }
      // Not a container background, which stops short of the bottom in a stack that isn't the first.
      .background { Rectangle().fill(item.kind.color.gradient.opacity(0.28)).ignoresSafeArea() }
    }
  }

  private var retry: (() -> Void)? { exchange.answer.map { answer in { model.send(answer, to: item) } } }
}

/// Already listening when it opens. The words show as they are heard, and go when the person says so.
struct ListeningScreen: View {
  let item: WatchItem
  let canHear: Bool
  let send: (WatchAnswer) -> Void
  @State private var listener = Listener()
  /// Nothing was made out, so it asks again.
  @State private var missed = false

  var body: some View {
    VStack(alignment: .leading, spacing: 5) {
      Text(item.line).font(.footnote).foregroundStyle(Ink.dim).lineLimit(2).privacySensitive()
      if listener.phase == .unavailable {
        Typing(item: item, missed: missed, send: give)
      } else {
        heard
        bar
      }
    }
    .padding(.horizontal, 8)
    .ignoresSafeArea(edges: .bottom)
    .toolbar {
      if listener.phase != .unavailable {
        ToolbarItem(placement: .topBarTrailing) {
          // For a quiet room.
          TextFieldLink(prompt: Text("Reply to \(item.agent)")) {
            Label("Type instead", systemImage: "keyboard").foregroundStyle(.white)
          } onSubmit: { give($0) }
          .tint(nil)
        }
      }
    }
    .task(id: ObjectIdentifier(listener)) { await listener.start(canHear: canHear) }
    .onDisappear { listener.cancel() }
  }

  private var heard: some View {
    ScrollView {
      Text(listener.words.isEmpty ? (missed ? "Didn’t catch that. Say it again." : "Listening…") : listener.words)
        .font(listener.words.count > (Screen.isNarrow ? 40 : 70) ? .headline : .title3.weight(.semibold))
        .foregroundStyle(listener.words.isEmpty ? Ink.dim : .white)
        .frame(maxWidth: .infinity, alignment: .leading)
        .privacySensitive(!listener.words.isEmpty)
        .contentTransition(.interpolate)
        .animation(.smooth(duration: 0.2), value: listener.words)
    }
    // The newest words stay in view.
    .scrollIndicators(.hidden)
    .scrollBounceBehavior(.basedOnSize)
    .defaultScrollAnchor(.top, for: .alignment)
    .defaultScrollAnchor(.bottom, for: .sizeChanges)
    .frame(maxHeight: .infinity)
  }

  private var bar: some View {
    HStack(spacing: 8) {
      Waveform(levels: listener.levels)
      Button {
        Task {
          let words = await listener.finish().trimmingCharacters(in: .whitespacesAndNewlines)
          guard words.isEmpty else { return give(words) }
          WKInterfaceDevice.current().play(.retry)
          (missed, listener) = (true, Listener())
        }
      } label: {
        Group { if listener.phase == .finishing { ProgressView() } else { Image(systemName: "arrow.up").font(.title3.weight(.bold)) } }
          .foregroundStyle(Ink.onAccent)
          .frame(width: 44, height: 44)
          .background(Circle().fill(Ink.accent))
      }
      .buttonStyle(.plain)
      .handGestureShortcut(.primaryAction)
      .disabled(listener.phase != .listening)
      .accessibilityLabel("Send")
    }
    .padding(.bottom, 6)
  }

  /// "The second one" picks the second answer; anything else goes as it was said.
  private func give(_ words: String) {
    let words = words.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !words.isEmpty else { return }
    listener.cancel()
    send(item.choice(spoken: words).map { .choice($0.index) } ?? .words(words))
  }
}

/// The watch's own dictation and keyboard, for when the iPhone can't listen.
private struct Typing: View {
  let item: WatchItem
  let missed: Bool
  let send: (String) -> Void

  var body: some View {
    VStack(spacing: 8) {
      Spacer(minLength: 0)
      TextFieldLink(prompt: Text("Reply to \(item.agent)")) { Label("Speak or type", systemImage: "mic.fill") } onSubmit: { send($0) }
        .buttonStyle(.pill)
        .handGestureShortcut(.primaryAction)
      Spacer(minLength: 0)
    }
    .task {
      try? await Task.sleep(for: .milliseconds(350))
      WKApplication.shared().visibleInterfaceController?.presentTextInputController(withSuggestions: nil, allowedInputMode: .plain) { said in
        if let words = said?.first as? String { send(words) }
      }
    }
  }
}

private struct Waveform: View {
  let levels: [Double]
  var body: some View {
    HStack(spacing: 3) {
      ForEach(Screen.isNarrow ? 4..<levels.count : 0..<levels.count, id: \.self) { i in
        Capsule().fill(Ink.accent).frame(width: 3, height: 4 + 24 * levels[i])
      }
    }
    .animation(.smooth(duration: 0.16), value: levels)
    .frame(maxWidth: .infinity)
    .frame(height: 44)
    .background(Capsule().fill(Ink.accent.opacity(0.2)))
    .accessibilityHidden(true)
  }
}

private struct Outcome: View {
  /// Nil while it is on its way.
  let symbol: String?
  var color = Ink.green
  let title: String
  let words: String
  @State private var isShown = false

  var body: some View {
    // A scroll view, so that long words fit and the page dots of the screen before go away.
    ScrollView {
      VStack(spacing: 7) {
        ZStack {
          if let symbol {
            Image(systemName: symbol).font(.system(size: 44)).foregroundStyle(color).symbolEffect(.bounce, value: isShown)
          } else {
            ProgressView().controlSize(.large)
          }
        }
        .frame(height: 48)
        Text(title).font(.headline)
        if !words.isEmpty { Text(words).font(.footnote).foregroundStyle(Ink.dim).lineLimit(4).privacySensitive() }
      }
      .multilineTextAlignment(.center)
      .padding(.horizontal, 8)
      .frame(maxWidth: .infinity)
      .accessibilityElement(children: .combine)
    }
    .scrollIndicators(.hidden)
    .scrollBounceBehavior(.basedOnSize)
    .defaultScrollAnchor(.center, for: .alignment)
    .onAppear { isShown = true }
  }
}

private struct Failed: View {
  let why: String
  let words: String
  let retry: (() -> Void)?
  let close: () -> Void

  var body: some View {
    ScrollView {
      VStack(spacing: 7) {
        Image(systemName: "exclamationmark.triangle.fill").font(.system(size: 30)).foregroundStyle(Ink.red)
        Text("Not sent").font(.headline)
        Text(why).font(.footnote).foregroundStyle(Ink.dim)
        if !words.isEmpty { Text("“\(words)”").font(.footnote).lineLimit(3) }
        if let retry { Button("Try again", action: retry).buttonStyle(.pill) }
        Button("Close", action: close).buttonStyle(.quietPill)
      }
      .multilineTextAlignment(.center)
      .padding(.horizontal, 8)
    }
  }
}

/// One more tap before a merge, as a wrist gets bumped.
private struct ConfirmMerge: View {
  let item: WatchItem
  let merge: () -> Void
  let cancel: () -> Void

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 6) {
        Text("Merge this?").font(.footnote).foregroundStyle(Ink.dim)
        Text(item.session).font(.headline)
        if !item.note.isEmpty { Text(item.note).font(.footnote).foregroundStyle(Ink.dim) }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.horizontal, 8)
      .padding(.bottom, 62)
    }
    .scrollIndicators(.hidden)
    .scrollBounceBehavior(.basedOnSize)
    .thumbBar {
      HStack(spacing: 6) {
        Button("Cancel", action: cancel).buttonStyle(.quietPill)
        Button("Merge", action: merge).buttonStyle(Pill(fill: Ink.green))
      }
    }
  }
}
