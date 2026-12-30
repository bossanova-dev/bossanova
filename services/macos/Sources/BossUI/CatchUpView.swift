import AppKit
import BossCore
import Carbon.HIToolbox
import Dependencies
import Sharing
import SwiftUI

extension AppModel {
  /// What needs the person on the page, in its order.
  func waitingIDs(_ sessions: [Session]) -> [String] {
    let waiting = visible(staying(sessions), repositories: []).filter { $0.needsPerson && $0.ask != nil }
    return SessionGrouping.sorted(waiting, by: ordering).needIDs
  }
}

/// Begins the pass, over the group of what needs the person.
struct CatchUpButton: View {
  let sessions: [Session]
  let model: AppModel

  var body: some View {
    let ids = sessions.needIDs
    if !ids.isEmpty {
      Button("Catch up") { model.beginCatchUp(ids) }
        .pillButton(small: true)
        .fixedSize()
        .help("Go through them one at a time")
    }
  }
}

struct CatchUpCommand: View {
  let model: AppModel?
  @SharedReader(.sessions) var list

  var body: some View {
    Button("Catch Up") { model?.beginCatchUp(model?.waitingIDs(list.sessions) ?? []) }
      .disabled(model == nil)
  }
}

/// Goes through what needs the person one at a time, over the sessions, as on the web and the
/// iPhone. Opening a session steps out of the pass, and coming back to the list picks it up.
struct CatchUpLayer: ViewModifier {
  let model: AppModel
  @SharedReader(.sessions) var list
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  func body(content: Content) -> some View {
    let isShown = model.isCatchUpShown && !model.isTrashShown
    content
      .accessibilityHidden(isShown)
      .overlay {
        if isShown, let pass = model.catchUp {
          CatchUpPanel(pass: pass, model: model, list: $list)
            .ignoresSafeArea()
            .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.98, anchor: .top)))
        }
      }
      .animation(.snappy(duration: 0.2), value: isShown)
  }
}

struct CatchUpPanel: View {
  let pass: CatchUp
  let model: AppModel
  @SharedReader var list: SessionList
  @Environment(\.accessibilityReduceMotion) var reduceMotion
  /// The session being merged, as it was when it asked: once merged it asks nothing, and its card
  /// stays whole for the tick.
  @State var merging: Session?
  @State var isGoingBack = false
  @State var keys = CardKeys()
  @Dependency(\.date.now) var now

  var current: Session? { pass.currentID.flatMap { id in list.sessions.first { $0.id == Need.sessionID(of: id) } } }
  var isMergingHere: Bool { pass.currentID.map { model.merges[$0] != nil } ?? false }

  var body: some View {
    let shown = isMergingHere && merging?.id == pass.currentID ? merging : current
    let _ = keys.owner = pass.currentID
    ZStack(alignment: .top) {
      // A click beside the card does nothing, as the pass has a close button.
      Rectangle().fill(Palette.scrim).contentShape(Rectangle()).onTapGesture {}
      GeometryReader { window in
        VStack(spacing: Scale.sp12) {
          top
          if !pass.isAlone { progress }
          ZStack {
            if pass.isDone, !pass.isAnswer {
              CaughtUp(pass: pass, fresh: fresh, model: model, keys: keys)
            } else if let offer = model.ruleOffer, offer.id == pass.currentID {
              RuleCard(offer: offer, model: model, keys: keys, now: now)
                .id(offer.id)
                .transition(reduceMotion ? .opacity : .push(from: isGoingBack ? .leading : .trailing))
            } else if let s = shown, let need = s.need(pass.currentID ?? "") {
              CatchUpCard(session: s, need: need, model: model, keys: keys, isAlone: pass.isAlone)
                .id(need.id)
                .transition(reduceMotion ? .opacity : .push(from: isGoingBack ? .leading : .trailing))
            } else {
              ProgressView().controlSize(.small).frame(maxWidth: .infinity, minHeight: pass.isAlone ? nil : Self.cardHeight)
            }
          }
          .clipShape(RoundedRectangle(cornerRadius: Scale.rXl))
        }
        .padding(Scale.sp16)
        .background(RoundedRectangle(cornerRadius: Scale.r2xl).fill(Palette.content))
        .overlay(RoundedRectangle(cornerRadius: Scale.r2xl).strokeBorder(Token.dialogBorder, lineWidth: Scale.strokeHair))
        .shadow(color: Palette.cardShadow, radius: 24, y: 8)
        .frame(maxWidth: Scale.panelWXl)
        .padding(.horizontal, Scale.sp16)
        // Hung from one place, so its top stays still as the cards change height.
        .padding(.top, window.size.height * 0.14)
        .frame(maxWidth: .infinity)
      }
    }
    .background(TakesKeys { keys.take($0) })
    .accessibilityElement(children: .contain)
    .accessibilityAddTraits(.isModal)
    .accessibilityLabel(name)
    .animation(.snappy(duration: 0.3), value: pass)
    .onAppear {
      keys.close = { model.catchUp = nil }
      NSApp?.keyWindow?.makeFirstResponder(nil)
    }
    .onChange(of: isMergingHere) { if isMergingHere { merging = current } }
    .onChange(of: list, initial: true) { passSettled() }
    .onChange(of: pass) { before, now in
      isGoingBack = false
      // Dealt with here, a session is no news in the list behind.
      for (id, outcome) in now.outcomes where before.outcomes[id] != outcome && outcome != .settled && !CatchUp.isRule(id) { LookedAt.shared.did(Need.sessionID(of: id)) }
      passSettled()
      model.closeAnswered()
    }
  }

  var name: String { pass.isAnswer ? "Answer" : "Catch up" }

  static let cardHeight: CGFloat = 256

  /// What has come in since the pass began.
  var fresh: [String] { model.waitingIDs(list.sessions).filter { !pass.ids.contains($0) } }

  /// Moves past what stopped needing the person while it waited. A key pressed for the
  /// card that went must not act on the one that takes its place.
  func passSettled() {
    guard !list.isAwaitingAnswer, let id = pass.currentID, !CatchUp.isRule(id), current?.need(id) == nil, model.merges[id] == nil else { return }
    keys.pause()
    model.catchUp?.finish(id, .settled)
  }

  func goBack() {
    isGoingBack = true
    model.catchUp?.goBack()
  }

  var top: some View {
    HStack {
      Text(name).font(.system(size: Scale.fs14, weight: .semibold)).foregroundStyle(Palette.title)
        .frame(maxWidth: .infinity, alignment: .leading)
      if !pass.isDone, !pass.isAlone {
        Text("\(pass.index + 1) of \(pass.ids.count)")
          .font(.system(size: Scale.fsSmall)).monospacedDigit().foregroundStyle(Palette.secondary)
          .contentTransition(.numericText())
      }
      corner.frame(maxWidth: .infinity, alignment: .trailing)
    }
    .onChange(of: pass.canGoBack, initial: true) { keys.back = pass.canGoBack ? { goBack() } : nil }
  }

  var corner: some View {
    HStack(spacing: Scale.sp4) {
      if pass.canGoBack {
        Button { goBack() } label: { Label("Back to the last one skipped", web: .left) }
          .roundItem()
          .help("Back to the last one skipped (k)")
      }
      Button { model.catchUp = nil } label: { Label(pass.isAnswer ? "Close" : "Close Catch up", web: .x) }
        .roundItem()
        .help(pass.isAnswer ? "Close (Esc)" : "Close Catch up (Esc)")
    }
  }

  var progress: some View {
    HStack(spacing: pass.ids.count > 24 ? 1 : Scale.sp4) {
      ForEach(pass.ids, id: \.self) { id in
        Capsule().fill(Token.accent.opacity(pass.outcomes[id] != nil ? 1 : 0.22)).frame(height: Scale.sp4)
      }
    }
    .accessibilityHidden(true)
  }
}

/// The keys of the card on screen. Every plain key stops here, so none reaches the list behind.
@MainActor
final class CardKeys {
  /// By the key's character; `enter` and `escape` have names.
  private(set) var actions: [String: () -> Void] = [:]
  /// The need whose card has the keys, nil at the end. The card before it is still drawn while
  /// it slides away, and must not take them back.
  var owner: String? { didSet { if owner != oldValue { actions = [:] } } }
  var back: (() -> Void)?
  var close: () -> Void = {}
  nonisolated static let enter = "enter"
  nonisolated static let escape = "escape"
  private var pausedUntil = Date.distantPast

  func set(_ actions: [String: () -> Void], for id: String?) {
    if id == owner { self.actions = actions }
  }

  func pause() { pausedUntil = Date(timeIntervalSinceNow: 0.6) }

  func take(_ event: NSEvent) -> Bool {
    guard event.modifierFlags.isDisjoint(with: [.command, .control, .option]) else { return false }
    switch Int(event.keyCode) {
    // Tab moves between the buttons, and Space presses one.
    case kVK_Tab, kVK_Space: return false
    case kVK_Return, kVK_ANSI_KeypadEnter: press(Self.enter, event)
    case kVK_Escape: press(Self.escape, event)
    default: press(event.charactersIgnoringModifiers ?? "", event)
    }
    return true
  }

  func press(_ key: String, _ event: NSEvent) {
    // A key held down never runs on into the next card.
    if !event.isARepeat { press(key) }
  }

  func press(_ key: String) {
    guard Date() >= pausedUntil else { return }
    if let run = actions[key] { return run() }
    if key == Self.escape { close() }
    if key == "k" { back?() }
  }
}

/// Hears the window's keys before anything in it, except while a text box or a sheet has them.
struct TakesKeys: NSViewRepresentable {
  let take: (NSEvent) -> Bool

  func makeNSView(context: Context) -> Ear { Ear(take: take) }
  func updateNSView(_ ear: Ear, context: Context) { ear.take = take }

  final class Ear: NSView {
    var take: (NSEvent) -> Bool
    private var monitor: Any?

    init(take: @escaping (NSEvent) -> Bool) {
      self.take = take
      super.init(frame: .zero)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    override func viewDidMoveToWindow() {
      monitor.map(NSEvent.removeMonitor)
      monitor = window == nil ? nil : NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
        MainActor.assumeIsolated { self?.hears(event) == true } ? nil : event
      }
    }

    func hears(_ event: NSEvent) -> Bool {
      guard let window, event.window === window, window.attachedSheet == nil, !AppModel.isTextEntry(window.firstResponder)
      else { return false }
      return take(event)
    }
  }
}
