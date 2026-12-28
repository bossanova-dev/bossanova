import BossCore
import SwiftUI
import WatchKit

/// Whose it is, what kind, and how long it has waited.
struct Byline: View {
  let item: WatchItem

  var body: some View {
    HStack(spacing: 5) {
      Image(systemName: item.kind.symbol).foregroundStyle(item.kind.color).fontWeight(.semibold).accessibilityLabel(item.kind.label)
      Text(item.over).lineLimit(1)
      Spacer(minLength: 2)
      TimelineView(.everyMinute) { Text(RelativeTime.rowAge(item.since, now: $0.date)).monospacedDigit().fixedSize() }
    }
    .font(.footnote)
    .foregroundStyle(Ink.dim)
    .accessibilityElement(children: .combine)
  }
}

/// What is asked, as large as its length allows. The words hide while the screen is dimmed, as anyone
/// near can read them then.
struct Asked: View {
  let item: WatchItem
  var isAlert = false
  /// Set once all of it has been above the thumb bar.
  var isRead: Binding<Bool> = .constant(true)
  @State private var isNoteOpen = false

  /// As it shows, and as it would in full.
  @State private var noteHeight: CGFloat = 0
  @State private var noteWhole: CGFloat = 0
  private var isNoteShort: Bool { !item.choices.isEmpty && !isNoteOpen }

  private var note: some View { Text(item.note).font(.footnote).foregroundStyle(Ink.dim) }

  private var size: Font {
    if item.kind == .working || item.main.count > 160 { return .body }
    if Screen.isNarrow { return item.main.count < 40 ? .title3 : .headline }
    // Small enough that the first answer shows under it.
    let isShort = item.main.count < (item.choices.isEmpty ? 45 : 30)
    return isShort && !isAlert ? .title2 : item.main.count < (isAlert ? 60 : 95) ? .title3 : .headline
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 5) {
      if !item.lead.isEmpty { Text(item.lead).font(.footnote).foregroundStyle(Ink.dim) }
      Group {
        if item.isCode {
          Text(verbatim: item.main).font(.system(item.main.count > 90 ? .footnote : .body, design: .monospaced).weight(.medium))
        } else {
          Text(item.main).font(size.weight(item.kind == .working ? .regular : .semibold))
        }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      .onGeometryChange(for: Bool.self) { text in
        text.bounds(of: .scrollView).map { $0.maxY - ThumbBar.height >= text.size.height } ?? true
      } action: { if $0 { isRead.wrappedValue = true } }
      if !item.note.isEmpty {
        // Short over the answers, and all of it after a tap.
        VStack(alignment: .leading, spacing: 2) {
          note.lineLimit(isNoteShort ? 3 : nil)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { noteHeight = $0 }
            .background(alignment: .top) {
              note.fixedSize(horizontal: false, vertical: true).hidden()
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { noteWhole = $0 }
            }
          if isNoteShort, noteWhole > noteHeight + 1 { Text("More").font(.footnote.weight(.semibold)).foregroundStyle(Ink.accent) }
        }
        .contentShape(.rect)
        .onTapGesture { withAnimation(.snappy) { isNoteOpen.toggle() } }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(item.note)
        .accessibilityAddTraits(.isStaticText)
      }
      if !item.phoneOnly.isEmpty {
        Label { Text("\(item.phoneOnly). Open it on your iPhone.") } icon: { Image(systemName: "iphone") }
          .font(.footnote).foregroundStyle(Ink.dim).padding(.top, 2)
      }
    }
    .fixedSize(horizontal: false, vertical: true)
    .privacySensitive()
  }
}

enum Screen {
  /// 40 and 41 mm, where a line holds some fifteen letters.
  @MainActor static let isNarrow = WKInterfaceDevice.current().screenBounds.width < 180
}

enum ThumbBar {
  /// What of a page's bottom it covers.
  static let height: CGFloat = 60
}

extension View {
  /// Pins `action` to the bottom of the screen, under the thumb, with the page fading out behind it.
  func thumbBar(isShown: Bool = true, @ViewBuilder _ action: () -> some View) -> some View {
    mask {
      VStack(spacing: 0) {
        Color.black
        if isShown {
          LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom).frame(height: 18)
          Color.clear.frame(height: 48)
        }
      }
      .ignoresSafeArea()
    }
    .overlay(alignment: .bottom) { if isShown { action().padding(.horizontal, 8).padding(.bottom, 6) } }
    .ignoresSafeArea(edges: .bottom)
  }
}

/// A wide button, one to a page: the thing most likely wanted.
struct Pill: ButtonStyle {
  var fill = Ink.accent
  var ink = Ink.onAccent
  @Environment(\.isEnabled) private var isEnabled

  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .font(.body.weight(.semibold))
      .foregroundStyle(ink)
      .lineLimit(1)
      .minimumScaleFactor(0.7)
      .padding(.horizontal, 8)
      .frame(maxWidth: .infinity, minHeight: 42)
      .background(Capsule().fill(fill))
      .contentShape(Capsule())
      .opacity(isEnabled ? 1 : 0.4)
      .scaleEffect(configuration.isPressed ? 0.95 : 1)
      .animation(.snappy(duration: 0.18), value: configuration.isPressed)
  }
}

extension ButtonStyle where Self == Pill {
  static var pill: Pill { Pill() }
  static var quietPill: Pill { Pill(fill: Ink.plain, ink: .white) }
}

/// One of the agent's own answers, in full however long it is.
struct ChoiceButton: View {
  let title: String
  /// Nil where a tap answers; else whether it is ticked.
  var isTicked: Bool?
  let act: () -> Void

  var body: some View {
    Button(action: act) {
      HStack(spacing: 7) {
        if let isTicked { Image(systemName: isTicked ? "checkmark.circle.fill" : "circle").foregroundStyle(isTicked ? Ink.accent : Ink.dim) }
        Text(title).font(.body.weight(.medium)).foregroundStyle(.white).multilineTextAlignment(.leading).privacySensitive()
          .frame(maxWidth: .infinity, alignment: .leading)
      }
      .padding(.vertical, 2)
    }
    .buttonBorderShape(.roundedRectangle(radius: 16))
    .accessibilityAddTraits(isTicked == true ? .isSelected : [])
  }
}

/// What sits under the thumb: Reply, the yes and no of a permission, or Merge.
struct MainAction: View {
  let item: WatchItem
  var ticked: Set<Int> = []
  /// False while part of the command is still below the screen, so nobody approves it unread.
  var isRead = true
  let send: (WatchAnswer) -> Void
  let reply: () -> Void
  let merge: () -> Void
  var readOn: () -> Void = {}

  var body: some View {
    if item.kind == .permission, !item.choices.isEmpty {
      HStack(spacing: 6) {
        // The safe one is on the left, where a slipped tap is likelier on the right hand.
        ForEach(item.choices.reversed()) { c in
          if c.title != "Yes" {
            Button(c.title) { send(.choice(c.index)) }.buttonStyle(.quietPill)
          } else if isRead {
            Button(c.title) { send(.choice(c.index)) }.buttonStyle(.pill)
          } else {
            Button("Read on", systemImage: "arrow.down", action: readOn).labelStyle(.iconOnly).buttonStyle(.quietPill)
          }
        }
      }
    } else if item.kind == .merge, item.phoneOnly.isEmpty {
      Button("Merge…", action: merge).buttonStyle(Pill(fill: Ink.green))
    } else if !ticked.isEmpty {
      Button("Send") { send(.choices(ticked.sorted())) }.buttonStyle(.pill)
    } else if item.takesWords {
      ReplyButton(act: reply).buttonStyle(.pill).handGestureShortcut(.primaryAction)
    }
  }

  static func isShown(for item: WatchItem, ticked: Set<Int>) -> Bool {
    !ticked.isEmpty || item.takesWords || (item.kind == .permission && !item.choices.isEmpty) || (item.kind == .merge && item.phoneOnly.isEmpty)
  }
}

struct ReplyButton: View {
  let act: () -> Void
  var body: some View { Button(action: act) { Label("Reply", systemImage: "mic.fill") } }
}

/// The rest of the ways to answer, below the question.
struct OtherActions: View {
  let item: WatchItem
  @Binding var ticked: Set<Int>
  /// An alert has a Dismiss of watchOS's own, which only closes it.
  var isAlert = false
  let send: (WatchAnswer) -> Void
  let reply: () -> Void

  /// The pill at the bottom does something else, so a reply needs a button of its own.
  private var offersReply: Bool { item.takesWords && (item.kind == .permission && !item.choices.isEmpty || item.kind == .merge && item.phoneOnly.isEmpty) }

  var body: some View {
    if item.kind != .permission {
      ForEach(item.choices) { c in
        if item.takesSeveral {
          ChoiceButton(title: c.title, isTicked: ticked.contains(c.index)) { ticked.formSymmetricDifference([c.index]) }
        } else {
          ChoiceButton(title: c.title) { send(.choice(c.index)) }
        }
      }
    }
    if !item.taskID.isEmpty, item.phoneOnly.isEmpty, !isAlert {
      Button { send(.dismiss) } label: { Text("Dismiss").foregroundStyle(Ink.dim).frame(maxWidth: .infinity) }
        .buttonBorderShape(.roundedRectangle(radius: 16))
        .accessibilityHint("\(item.agent) won’t wait for an answer")
    }
    if offersReply { ReplyButton(act: reply).buttonBorderShape(.capsule).font(.body.weight(.medium)) }
  }
}
