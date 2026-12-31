import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// Everything that needs the person, one thing at a time over the list: what it is, and its
/// action at the bottom, under the thumb. Opening a session steps out of the pass, and coming back
/// to the list picks it up where it was.
struct CatchUpLayer: View {
  @Bindable var model: AppModel
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    ZStack {
      if model.isCatchUpShown, let pass = model.catchUp {
        CatchUpScreen(pass: pass, model: model)
          .transition(reduceMotion ? .opacity : .move(edge: .bottom))
          .accessibilityAddTraits(.isModal)
          .accessibilityAction(.escape) { model.catchUp = nil }
      }
    }
    .animation(.snappy(duration: 0.35), value: model.isCatchUpShown)
  }
}

private struct CatchUpScreen: View {
  let pass: CatchUp
  let model: AppModel
  @SharedReader(.sessions) var list
  @Dependency(\.date.now) private var now
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  /// The finger is pulling the last skipped session back in, so the cards move the other way.
  @State private var isGoingBack = false

  /// The session being merged, as it was when it asked: once merged it asks nothing, and its card
  /// has to stay whole for the tick.
  @State private var merging: Session?

  var current: Session? { pass.currentID.flatMap { id in list.sessions.first { $0.id == Need.sessionID(of: id) } } }
  var isMergingHere: Bool { pass.currentID.map { model.merges[$0] != nil } ?? false }

  var shown: Session? { isMergingHere && merging?.id == pass.currentID ? merging : current }

  var body: some View {
    VStack(spacing: 0) {
      bar
      if !pass.isDone, !pass.isAlone { progress }
      ZStack {
        if pass.isDone, !pass.isAnswer {
          swipeable { CaughtUp(summary: pass.summary) { model.catchUp = nil } }
        } else if let offer = model.ruleOffer, offer.id == pass.currentID {
          swipeable { RuleCard(offer: offer, model: model, now: now) }.id(offer.id)
        } else if let s = shown, let need = s.need(pass.currentID ?? "") {
          swipeable { CatchUpCard(session: s, need: need, model: model) }.id(need.id)
        } else {
          PageLoading()
        }
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .clipped()
    }
    .background(Palette.content.ignoresSafeArea())
    .closesKeyboard()
    .animation(.snappy(duration: 0.35), value: pass)
    .sensoryFeedback(trigger: pass) { old, new in feel(from: old, to: new) }
    .onChange(of: isMergingHere) { if isMergingHere { merging = current } }
    .onChange(of: list, initial: true) { passSettled() }
    .onChange(of: pass) {
      isGoingBack = false
      passSettled()
      model.closeAnswered()
    }
  }

  /// One tap for each step. A merge, a send back, a resolve and Mark ready are felt as their banner shows, and an answer as
  /// it is given.
  func feel(from old: CatchUp, to new: CatchUp) -> SensoryFeedback? {
    let last = new.outcomes.first { old.outcomes[$0.key] != $0.value }?.value
    if last == .merged || last == .sentBack || last == .resolving || last == .markedReady { return nil }
    if new.isDone, !old.isDone { return .success }
    return last == .answered ? nil : .selection
  }

  /// Swiping left skips, as the button does; swiping right goes back to the last one skipped.
  func swipeable(@ViewBuilder _ card: () -> some View) -> some View {
    SwipeCard(
      isGoingBack: $isGoingBack,
      skip: pass.isAlone ? nil : pass.currentID.map { id in { model.catchUp?.finish(id, .skipped) } },
      back: pass.canGoBack ? { model.catchUp?.goBack() } : nil,
      content: card()
    )
    .transition(reduceMotion ? .opacity : .push(from: isGoingBack ? .leading : .trailing))
  }

  /// Moves past what stopped needing the person, or left the list, while it waited.
  func passSettled() {
    // One merged from here stays for its tick, and moves on by itself.
    guard !list.isAwaitingAnswer, let id = pass.currentID, !CatchUp.isRule(id), current?.need(id) == nil, model.merges[id] == nil else { return }
    model.catchUp?.finish(id, .settled)
  }

  var bar: some View {
    HStack {
      GlassIconButton(icon: .x, label: pass.isAnswer ? "Close" : "Close Catch up") { model.catchUp = nil }
      Spacer()
      if let id = pass.currentID, !pass.isAlone {
        Button("Skip") { model.catchUp?.finish(id, .skipped) }
          .font(Face.bodyMedium).foregroundStyle(Palette.body).buttonStyle(.plain)
          .padding(.horizontal, Scale.sp16)
          .frame(height: Phone.target)
          .glassEffect(.regular.interactive(), in: .capsule)
          .accessibilityHint(CatchUp.isRule(id) ? "" : "Leaves it in Needs you")
      }
    }
    .overlay {
      if !pass.isDone {
        Text(pass.isAlone ? "Answer" : "\(pass.index + 1) of \(pass.ids.count)").font(Face.heading).monospacedDigit().foregroundStyle(Palette.title)
          .contentTransition(.numericText())
          .accessibilityAddTraits(.isHeader)
      }
    }
    .padding(.horizontal, Phone.gutter)
    .padding(.top, Scale.sp4)
    .padding(.bottom, Scale.sp10)
  }

  var progress: some View {
    HStack(spacing: Scale.sp4) {
      ForEach(Array(pass.ids.enumerated()), id: \.element) { i, id in
        Capsule().fill(pass.outcomes[id] != nil ? Token.accent : i == pass.index ? Token.accent.opacity(0.45) : Palette.tertiary.opacity(0.35)).frame(height: 4)
      }
    }
    .padding(.horizontal, Phone.gutter)
    .padding(.bottom, Scale.sp10)
    .accessibilityHidden(true)
  }
}

/// A card that follows a sideways swipe and moves on, or back, when let go far enough along. A way
/// that leads nowhere gives a little and springs back.
private struct SwipeCard<Content: View>: View {
  @Binding var isGoingBack: Bool
  let skip: (() -> Void)?
  let back: (() -> Void)?
  let content: Content
  @State private var moved: CGFloat = 0
  @State private var width: CGFloat = 1

  var body: some View {
    content
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .offset(x: moved)
      .contentShape(Rectangle())
      .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = max($0, 1) }
      .gesture(SidewaysPan(changed: follow, ended: letGo))
      .accessibilityActions { if let back { Button("Go back to the last one skipped", action: back) } }
  }

  func follow(_ x: CGFloat) {
    isGoingBack = x > 0
    moved = (x > 0 ? back : skip) == nil ? x / 5 : x
  }

  /// `heading` is where the finger's speed would have carried it.
  func letGo(_ x: CGFloat, _ heading: CGFloat) {
    let go = x > 0 ? back : skip
    // A flick back the other way changes its mind.
    if let go, abs(heading) > width * 0.4, (heading > 0) == (x > 0) { return go() }
    moving(.snappy(duration: 0.3)) { moved = 0 }
    isGoingBack = false
  }
}

/// A drag that is more across than down. Scrolling down the card, and across a wide code block in
/// it, stay as they are.
struct SidewaysPan: UIGestureRecognizerRepresentable {
  let changed: (CGFloat) -> Void
  let ended: (_ moved: CGFloat, _ heading: CGFloat) -> Void

  func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

  func makeUIGestureRecognizer(context: Context) -> UIPanGestureRecognizer {
    let pan = UIPanGestureRecognizer()
    pan.maximumNumberOfTouches = 1
    pan.delegate = context.coordinator
    return pan
  }

  func handleUIGestureRecognizerAction(_ pan: UIPanGestureRecognizer, context: Context) {
    let x = pan.translation(in: pan.view?.window).x
    switch pan.state {
    case .changed: changed(x)
    case .ended: ended(x, x + pan.velocity(in: pan.view?.window).x * 0.2)
    case .cancelled, .failed: ended(x, 0)
    default: break
    }
  }

  final class Coordinator: NSObject, UIGestureRecognizerDelegate {
    func gestureRecognizerShouldBegin(_ gesture: UIGestureRecognizer) -> Bool {
      guard let pan = gesture as? UIPanGestureRecognizer else { return false }
      let speed = pan.velocity(in: pan.view)
      return abs(speed.x) > abs(speed.y)
    }

    private func scrollsSideways(_ gesture: UIGestureRecognizer) -> Bool? {
      guard let scroll = gesture.view as? UIScrollView, gesture === scroll.panGestureRecognizer else { return nil }
      return scroll.contentSize.width > scroll.bounds.width + 1
    }

    func gestureRecognizer(_ gesture: UIGestureRecognizer, shouldRequireFailureOf other: UIGestureRecognizer) -> Bool {
      scrollsSideways(other) == true
    }

    func gestureRecognizer(_ gesture: UIGestureRecognizer, shouldBeRequiredToFailBy other: UIGestureRecognizer) -> Bool {
      scrollsSideways(other) == false
    }
  }
}

/// One need of the pass.
private struct CatchUpCard: View {
  let session: Session
  let need: Need
  let model: AppModel
  @SharedReader var chats: ChatList
  @Dependency(\.date.now) var now

  init(session: Session, need: Need, model: AppModel) {
    self.session = session
    self.need = need
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  var chat: Chat? { chats.chats.first { $0.id == need.task?.chatID ?? session.attention.targetChatID } }
  /// A question is answered in place where this phone can read the chat that asked it.
  var isAnswerable: Bool {
    need.task != nil || session.ask?.kind == .question && !session.attention.targetChatID.isEmpty && model.capabilities.contains(.machineContent)
  }

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp14) {
        heading
        if let task = need.task {
          TaskPane(task: task, session: session, model: model)
        } else if isAnswerable {
          QuestionPane(session: session, chat: chat, model: model) {}
        } else {
          facts
        }
      }
      .padding(.horizontal, Phone.gutter)
      .padding(.vertical, Scale.sp10)
      .frame(maxWidth: Scale.panelWChat)
      .frame(maxWidth: .infinity)
    }
    // A short card bounces too: one that took no part in a drag would read it as a tap on its picture.
    .scrollDismissesKeyboard(.interactively)
    .safeAreaBar(edge: .bottom, spacing: 0) { if !isAnswerable { actions } }
  }

  @ViewBuilder var heading: some View {
    if let kind = need.task == nil ? session.ask?.kind : .question {
      VStack(alignment: .leading, spacing: Scale.sp6) {
        HStack(spacing: Scale.sp6) {
          StatusGlyph(kind: StatusGlyph.Kind(kind))
          Text(kind.label).font(Face.miniMedium).foregroundStyle(Palette.body)
          Spacer(minLength: 0)
          Text(RelativeTime.rowAge(need.task?.createdAt ?? session.updatedAt, now: now)).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary)
        }
        // A question is what is read, and the session only says where it comes from.
        Text(session.displayTitle).font(isAnswerable ? Face.bodyMedium : .title2.weight(.semibold))
          .foregroundStyle(isAnswerable ? Palette.body : Palette.title).fixedSize(horizontal: false, vertical: true)
        HStack(spacing: Scale.sp6) {
          Text([session.reference, isAnswerable ? chat?.title ?? "" : ""].filter { !$0.isEmpty }.joined(separator: " · "))
          if !isAnswerable, session.prAddedLines + session.prDeletedLines > 0 {
            Text(verbatim: "·")
            ChangeSize(added: session.prAddedLines, deleted: session.prDeletedLines)
          }
          if !isAnswerable, session.prChangedFiles > 0 {
            Text("· \(session.prChangedFiles) \(session.prChangedFiles == 1 ? "file" : "files")")
          }
        }
        .font(Face.small).foregroundStyle(Palette.secondary).lineLimit(1)
      }
      .accessibilityElement(children: .combine)
    }
  }

  @ViewBuilder var facts: some View {
    // A merge that is ready says no more than its checks and confidence do.
    if let ask = session.ask, !ask.reason.isEmpty, ask.kind != .merge || session.attention.isUnverified || session.checks != .passed {
      Text(ask.reason).font(Face.body).foregroundStyle(Palette.body)
    }
    if session.ask?.showsProof == true { ProofThumbnail(session: session, model: model, isLarge: true) }
    VStack(alignment: .leading, spacing: Scale.sp10) {
      switch session.checks {
      case .passed: fact("Checks pass", .check, Token.green)
      // A fix says which in its reason.
      case .failed: if session.ask?.kind != .fix { fact("Checks fail", .x, Token.red) }
      case .pending: fact("Checks are running", .clock, Token.yellow)
      case .unknown: EmptyView()
      }
      if let mark = session.confidence.mark {
        HStack(spacing: Scale.sp10) {
          ConfidenceIcon(glyph: mark.glyph).frame(width: Scale.fs18)
          Text(mark.label)
        }
      }
    }
    .font(Face.body)
    .foregroundStyle(Palette.body)
  }

  func fact(_ text: String, _ icon: WebIconName, _ color: Color) -> some View {
    HStack(spacing: Scale.sp10) {
      Image(web: icon, size: Scale.iconLg).foregroundStyle(color).frame(width: Scale.fs18)
      Text(text)
    }
  }

  var actions: some View {
    let actions = session.ask?.thumbActions { model.canPerform($0, on: session) && ($0 != .openProof || model.applies(.proof, to: session)) } ?? []
    let stage = model.mergeStage(of: session)
    return HStack(spacing: Scale.sp10) {
      if let stage {
        Button {} label: {
          HStack(spacing: Scale.sp8) {
            MergeIcon(stage: stage)
            Text(stage == .merged ? "Merged" : "Merging")
          }
        }
        .buttonStyle(PillButton(kind: stage == .merged ? .done : .filled, isWide: true))
        .allowsHitTesting(false)
      } else {
        ForEach(actions, id: \.self) { a in
          Button(a.label) { run(a) }.buttonStyle(a == actions.last ? .widePrimary : .wide)
        }
      }
    }
    .moves(value: stage)
    .padding(.horizontal, Phone.gutter)
    .padding(.vertical, Scale.sp10)
  }

  func run(_ action: AskAction) {
    if let url = session.page(for: action) { return model.openExternal(url) }
    model.perform(action, on: session)
  }
}

private struct CaughtUp: View {
  let summary: String
  let done: () -> Void

  var body: some View {
    EmptyNote(title: "You’re all caught up", message: summary, icon: .check)
      .safeAreaBar(edge: .bottom, spacing: 0) {
        Button("Done", action: done).buttonStyle(.widePrimary)
          .padding(.horizontal, Phone.gutter)
          .padding(.vertical, Scale.sp10)
      }
  }
}
