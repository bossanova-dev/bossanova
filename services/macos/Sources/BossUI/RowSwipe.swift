import AppKit
import BossCore
import SwiftUI

/// A two-finger swipe on a list row, as in Mail and on the iPhone: left archives, with Undo, and
/// right is Not now. The row follows the fingers; let go past `reach`, it does what it shows.
@MainActor
@Observable
final class RowSwipe {
  enum Side: Equatable { case archive, notNow }
  enum Phase { case began, changed, ended, momentum }
  private enum Stage { case idle, deciding, moving, ignoring, coasting }

  /// How far a row goes before letting go does something.
  static let reach: CGFloat = 88

  /// The row that moves, and how far it has: left is below zero.
  private(set) var rowID: String?
  private(set) var offset: CGFloat = 0
  /// The row under the pointer.
  @ObservationIgnored var hoveredID: String?
  /// What a row offers on each side.
  @ObservationIgnored var offers: (String) -> Set<Side> = { _ in [] }
  @ObservationIgnored var act: (String, Side) -> Void = { _, _ in }
  /// Felt in the trackpad as the row passes `reach`.
  @ObservationIgnored var tick: () -> Void = {}
  @ObservationIgnored private var stage = Stage.idle
  @ObservationIgnored private var moved = CGSize.zero
  @ObservationIgnored private var allowed: Set<Side> = []

  /// What letting go now would do.
  var armed: Side? { offset <= -Self.reach ? .archive : offset >= Self.reach ? .notNow : nil }

  /// Takes one scroll event, with `dx` and `dy` as the fingers moved. True when it belongs to the
  /// swipe and must not scroll the list.
  func scroll(_ phase: Phase, dx: CGFloat, dy: CGFloat) -> Bool {
    switch phase {
    case .began:
      if rowID != nil { settle() }
      moved = .zero
      stage = hoveredID == nil ? .ignoring : .deciding
      return scroll(.changed, dx: dx, dy: dy)
    case .changed:
      if stage == .deciding { decide(dx, dy) } else if stage == .moving { move(dx) }
      return stage == .moving
    case .ended:
      guard stage == .moving else {
        stage = .idle
        return false
      }
      stage = .coasting
      finish()
      return true
    case .momentum: return stage == .coasting
    }
  }

  private func decide(_ dx: CGFloat, _ dy: CGFloat) {
    moved.width += dx
    moved.height += dy
    let (across, down) = (abs(moved.width), abs(moved.height))
    guard max(across, down) >= 6 else { return }
    guard across > down * 1.5, let id = hoveredID else {
      stage = .ignoring
      return
    }
    allowed = offers(id)
    stage = .moving
    rowID = id
    move(moved.width)
  }

  private func move(_ dx: CGFloat) {
    let before = armed
    var x = offset + dx
    if !allowed.contains(.archive) { x = max(x, 0) }
    if !allowed.contains(.notNow) { x = min(x, 0) }
    offset = x
    if armed != before { tick() }
  }

  private func finish() {
    let side = armed
    guard let id = rowID, let side else { return withAnimation(.snappy(duration: 0.2)) { settle() } }
    // Archived, the row is gone from the list; put off, it goes once the list says so.
    withAnimation(.snappy(duration: 0.2)) {
      act(id, side)
      settle()
    }
  }

  private func settle() { (rowID, offset) = (nil, 0) }
}

/// Moves with `swipe`, showing in the room it leaves what letting go will do.
struct SwipeableRow: ViewModifier {
  let session: Session
  let swipe: RowSwipe

  func body(content: Content) -> some View {
    let x = swipe.rowID == session.id ? swipe.offset : 0
    content
      .offset(x: x)
      .background(alignment: x < 0 ? .trailing : .leading) { if x != 0 { ground(x) } }
      .clipped()
      .onHover { isOver in
        if isOver { swipe.hoveredID = session.id } else if swipe.hoveredID == session.id { swipe.hoveredID = nil }
      }
  }

  func ground(_ x: CGFloat) -> some View {
    let isArchive = x < 0
    let isArmed = swipe.armed != nil
    return HStack(spacing: Scale.sp6) {
      Image(web: isArchive ? .archive : .belloff, size: Scale.iconLg)
      Text(isArchive ? "Archive" : "Not now").fixedSize()
    }
    .font(.system(size: Scale.fsSmall, weight: .medium))
    .foregroundStyle(Token.onDanger)
    .scaleEffect(isArmed ? 1.08 : 1)
    .animation(.snappy(duration: 0.12), value: isArmed)
    .padding(.horizontal, Scale.sp12)
    .frame(width: max(abs(x) - Scale.sp4, 0), alignment: isArchive ? .trailing : .leading)
    .frame(maxHeight: .infinity)
    .background(isArchive ? Token.redFill : Token.violet)
    .clipShape(RoundedRectangle(cornerRadius: Scale.rControl))
    .padding(.horizontal, Scale.sp8)
    .accessibilityHidden(true)
  }
}

/// Hands a list's sideways scrolls to `swipe`. AppKit sends a scroll to the scroll view under the
/// pointer, which would drop the sideways part, so they are taken before it.
struct HearsSwipes: ViewModifier {
  let swipe: RowSwipe
  let model: AppModel
  let sessions: [Session]
  @State private var monitor: Any?

  func body(content: Content) -> some View {
    content
      .onChange(of: sessions, initial: true) { wire() }
      .onAppear {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [swipe] event in
          MainActor.assumeIsolated { Self.take(event, swipe) } ? nil : event
        }
      }
      .onDisappear {
        monitor.map(NSEvent.removeMonitor)
        monitor = nil
        swipe.hoveredID = nil
      }
  }

  func wire() {
    let find: (String) -> Session? = { [sessions] id in sessions.first { $0.id == id } }
    swipe.offers = { [model] id in
      guard let s = find(id) else { return [] }
      var sides: Set<RowSwipe.Side> = []
      if model.applies(.archive, to: s), !s.archivePending { sides.insert(.archive) }
      if model.applies(.snooze, to: s) { sides.insert(.notNow) }
      return sides
    }
    swipe.act = { [model] id, side in
      guard let s = find(id) else { return }
      switch side {
      case .archive: model.archive(s)
      case .notNow: model.snooze(s)
      }
    }
    swipe.tick = { NSHapticFeedbackManager.defaultPerformer.perform(.levelChange, performanceTime: .now) }
  }

  /// A trackpad's or Magic Mouse's gesture over the main window; a wheel's clicks have no phase.
  static func take(_ event: NSEvent, _ swipe: RowSwipe) -> Bool {
    guard event.window?.isMainWindow == true, event.window?.attachedSheet == nil else { return false }
    let toFingers: CGFloat = event.isDirectionInvertedFromDevice ? 1 : -1
    let (dx, dy) = (event.scrollingDeltaX * toFingers, event.scrollingDeltaY * toFingers)
    if !event.momentumPhase.isEmpty { return swipe.scroll(.momentum, dx: dx, dy: dy) }
    switch event.phase {
    case .began: return swipe.scroll(.began, dx: dx, dy: dy)
    case .changed: return swipe.scroll(.changed, dx: dx, dy: dy)
    case .ended, .cancelled: return swipe.scroll(.ended, dx: dx, dy: dy)
    default: return false
    }
  }
}
