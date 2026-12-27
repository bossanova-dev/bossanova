import BossCore
import Sharing
import SwiftUI

/// What needs the person, one after another, from the open session (the web's sessionQueue.ts).
struct SessionQueue {
  /// How many sessions need them.
  let count: Int
  /// The open session's place among them, from 1, or nil when it is not one.
  let position: Int?
  /// The sessions either side, going round at the ends; nil when no other one waits.
  let previous: Session?
  let next: Session?

  /// `waiting` in the board's order. A session that no longer waits, such as one just merged, still
  /// stands where it was, `lastPlace` from 0, so next is the one after it.
  init(_ waiting: [Session], from id: String?, lastPlace: Int) {
    let at = waiting.firstIndex { $0.id == id }
    let count = waiting.count
    let gap = min(lastPlace, count)
    let isAlone = count == (at == nil ? 0 : 1)
    func pick(_ index: Int) -> Session? { isAlone ? nil : waiting[(index + count) % count] }
    self.count = count
    position = at.map { $0 + 1 }
    previous = pick((at ?? gap) - 1)
    next = pick(at.map { $0 + 1 } ?? gap)
  }

  var words: String {
    if let position { return "\(position) of \(count)" }
    return count == 1 ? "1 needs you" : "\(count) need you"
  }
}

extension AppModel {
  /// The queue among the sessions the list shows.
  func queue(_ sessions: [Session]) -> SessionQueue {
    let waiting = visible(staying(sessions), repositories: []).filter(\.needsPerson)
    return SessionQueue(SessionGrouping.sorted(waiting, by: ordering), from: selectedSessionID, lastPlace: queuePlace)
  }

  /// Opens the next session that needs the person, or the previous; false when there is none.
  @discardableResult
  func step(_ way: KeyPath<SessionQueue, Session?>, in sessions: [Session]) -> Bool {
    guard let s = queue(sessions)[keyPath: way] else { return false }
    isTrashShown = false
    selectedSessionID = s.id
    return true
  }

  /// The key that steps: a letter on the review page, where letters are free, else the menu's.
  func stepKey(_ letter: String, _ chord: String) -> String {
    detailTab == .proof && windowLayout != .compact ? letter : chord
  }
}

/// "‹ 3 of 9 ›" in the header: the open session's place among those that need the person, and the
/// way to the others.
struct SessionPager: View {
  let model: AppModel
  @SharedReader(.sessions) var list

  var body: some View {
    let queue = model.queue(list.sessions)
    if let previous = queue.previous, let next = queue.next {
      HStack(spacing: Scale.sp2) {
        step(.left, "Previous that needs you", key: model.stepKey("k", "⌥⌘↑"), to: previous)
        Text(queue.words)
          .font(.system(size: Scale.fsMini))
          .monospacedDigit()
          .foregroundStyle(Palette.secondary)
          .fixedSize()
        step(.right, "Next that needs you", key: model.stepKey("j", "⌥⌘↓"), to: next)
      }
      .accessibilityElement(children: .contain)
      .accessibilityLabel("Sessions that need you")
    }
  }

  func step(_ icon: WebIconName, _ label: String, key: String, to s: Session) -> some View {
    Button { model.selectedSessionID = s.id } label: { Label(label, web: icon) }
      .roundItem()
      .foregroundStyle(Palette.secondary)
      .help("\(label) (\(key))")
  }
}

/// Where Merge was, once the merge is in.
struct MergedMark: View {
  var body: some View {
    HStack(spacing: Scale.sp6) {
      Image(web: .check, size: Scale.iconMd)
      Text("Merged")
    }
    .font(.system(size: Scale.fsMini, weight: .medium))
    .foregroundStyle(Token.onAccent)
    .padding(.horizontal, Scale.sp10)
    .frame(height: Scale.hCtl)
    .background(Capsule().fill(Token.green))
    .fixedSize()
    .accessibilityElement(children: .combine)
  }
}

/// What to do after a merge, under the header: the next session that needs the person, or that
/// none does.
struct NextUp: View {
  let model: AppModel
  @SharedReader(.sessions) var list
  @State var isHovered = false

  var body: some View {
    if let next = model.queue(list.sessions).next {
      Button { model.selectedSessionID = next.id } label: {
        HStack(spacing: Scale.sp12) {
          VStack(alignment: .leading, spacing: Scale.sp2) {
            Text("Next that needs you").font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
            Text(next.displayTitle).fontWeight(.medium).lineLimit(1).truncationMode(.tail)
          }
          Spacer(minLength: 0)
          KeyChip(key: model.stepKey("j", "⌥⌘↓"))
        }
        .modifier(Card(isLit: isHovered))
      }
      .buttonStyle(.plain)
      .onHover { isHovered = $0 }
    } else {
      Text("Nothing needs you").fontWeight(.medium)
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(Card(isLit: false))
    }
  }

  private struct Card: ViewModifier {
    let isLit: Bool

    func body(content: Content) -> some View {
      let shape = RoundedRectangle(cornerRadius: Scale.rLg)
      content
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Token.text)
        .padding(.horizontal, Scale.sp12)
        .padding(.vertical, Scale.sp10)
        .frame(width: 312)
        .background(shape.fill(isLit ? Token.menuHover : Palette.menu))
        .overlay(shape.strokeBorder(Token.menuBorder, lineWidth: Scale.strokeHair))
        .shadow(color: Palette.cardShadow, radius: 8, y: 2)
        .contentShape(shape)
    }
  }
}

/// Keeps the open session's place in the queue, and once its merge is in, offers the next one.
struct MergeFinish: ViewModifier {
  let model: AppModel
  let hasMerged: Bool
  @SharedReader(.sessions) var list
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  func body(content: Content) -> some View {
    content
      .overlay(alignment: .topTrailing) {
        if hasMerged {
          NextUp(model: model)
            .padding(Scale.sp8)
            .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
        }
      }
      .animation(.snappy(duration: 0.25), value: hasMerged)
      .onChange(of: model.queue(list.sessions).position, initial: true) { _, position in
        if let position { model.queuePlace = position - 1 }
      }
  }
}
