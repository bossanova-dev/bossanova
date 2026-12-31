import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

// A session's stack, the merge order and moving to another computer, as on the web
// (SessionStack.tsx, SameCode.tsx, MoveNotice.tsx, MergeOrder.tsx, MoveSessionDialog.tsx).

/// One part, which opens its session.
struct StackPartRow: View {
  let part: StackPart
  var note = ""
  let isOpen: Bool
  let model: AppModel

  var body: some View {
    let s = part.session
    Button { model.open(sessionID: s.id) } label: {
      Across(gap: Scale.sp10) {
        HStack(spacing: Scale.sp10) {
          if let place = part.place { Text(verbatim: "\(place)").monospacedDigit().foregroundStyle(Palette.secondary) }
          VStack(alignment: .leading, spacing: Scale.sp2) {
            Text(s.displayTitle).fontWeight(isOpen ? .semibold : .regular).foregroundStyle(Palette.title).lineLimit(2)
            HStack(spacing: Scale.sp6) {
              Text(verbatim: "#\(s.prNumber ?? 0)\(note.isEmpty ? "" : ", \(note)")").monospacedDigit().foregroundStyle(Palette.secondary)
              if part.place != nil, s.prAddedLines + s.prDeletedLines > 0 { ChangeSize(added: s.prAddedLines, deleted: s.prDeletedLines) }
            }
            .font(Face.mini)
          }
          .multilineTextAlignment(.leading)
        }
      } trailing: {
        StatusPill(s.status)
      }
      .font(Face.body)
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp8)
      .frame(minHeight: Phone.target)
      .contentShape(Rectangle())
    }
    .buttonStyle(.row)
    .accessibilityAddTraits(isOpen ? .isSelected : [])
  }
}

/// Details' stack: the parts that can merge now, top one first, then what isn't ready.
struct StackSection: View {
  let session: Session
  let model: AppModel
  @SharedReader(.sessions) private var list

  var body: some View {
    if let stack = SessionStack(of: session, in: list.sessions) {
      VStack(alignment: .leading, spacing: Scale.sp8) {
        CardTitle("Stack").padding(.leading, Scale.sp16)
        if !stack.ready.isEmpty {
          CardRows {
            ForEach(stack.ready.reversed()) { row($0, stack) }
            Text("on \(stack.base)").font(Face.mini).foregroundStyle(Palette.secondary)
              .padding(.horizontal, Scale.sp16).padding(.vertical, Scale.sp10).frame(maxWidth: .infinity, alignment: .leading)
            ActionRow(title: stack.mergeLabel, icon: .merge) { model.askMergeStack(stack, of: session) }
              .disabled(!model.canChangeStacks || model.isChangingStack(MergePlace(of: session).id))
          }
        }
        if !stack.waiting.isEmpty {
          Text("Not ready yet").font(Face.miniMedium).foregroundStyle(Palette.secondary).padding(.leading, Scale.sp16).padding(.top, Scale.sp4)
            .accessibilityAddTraits(.isHeader)
          CardRows { ForEach(stack.waiting) { row($0, stack) } }
        }
      }
    }
  }

  func row(_ part: StackPart, _ stack: SessionStack) -> some View {
    StackPartRow(part: part, note: stack.note(part), isOpen: part.id == session.id, model: model)
  }
}

/// At the start of a chat whose pull request builds on another open one, or that went on in a
/// second pull request.
struct StackCard: View {
  let session: Session
  let model: AppModel
  @SharedReader(.sessions) private var list

  var body: some View {
    let parts = session.ownParts(in: list.sessions)
    if !parts.isEmpty {
      card("Bossanova started a stack", action: "Keep it as one pull request", .fold) {
        CardRows { ForEach(parts) { StackPartRow(part: $0, isOpen: $0.id == session.id, model: model) } }
      }
    } else if let parent = session.stackParent(in: list.sessions), let stack = SessionStack(of: session, in: list.sessions) {
      let same = session.sameCode.flatMap { $0.prNumber == parent.prNumber ? $0 : nil }
      card(same?.stackedHead ?? "This builds on #\(parent.prNumber)", action: "Start from \(stack.ground) instead", .unstack) {
        if let same {
          sides(same)
        } else {
          SessionWords(
            parent.title.isEmpty ? "#\(parent.prNumber)" : parent.title,
            " isn’t merged yet. This doesn’t wait for it, and moves by itself once it is.", opens: parent.session?.id, model: model)
        }
      }
    }
  }

  func card(_ title: String, action: String, _ change: StackChange, @ViewBuilder _ content: () -> some View) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      Text(title).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title)
      content()
      Button(action) { model.changeStack(of: session, change) }
        .buttonStyle(.pill)
        .disabled(!model.canChangeStacks || model.isChangingStack(session.id))
    }
    .font(Face.small)
    .foregroundStyle(Palette.body)
    .padding(Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
    .card()
    .padding(.bottom, Scale.sp24)
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Stack")
  }

  /// What each of the two sessions does now.
  func sides(_ same: SameCode) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Text(same.otherTitle).font(Face.smallMedium).foregroundStyle(Palette.title)
      Text("Carries on in #\(same.prNumber).").padding(.bottom, Scale.sp6)
      Text("This session").font(Face.smallMedium).foregroundStyle(Palette.title)
      Text("Is on its branch now, because both change \(Text(same.functionName).monospaced()). Its pull request is stacked on #\(same.prNumber), and moves by itself once that one is merged.")
    }
    .fixedSize(horizontal: false, vertical: true)
  }
}

/// Over the reply box and under the session in the list: it is on its way to another computer or
/// could not go, and an older session changes the same function.
struct SessionNotices: View {
  let session: Session
  let model: AppModel
  @Dependency(\.date.now) private var now

  var body: some View {
    if session.hasNotice(now: now) {
      VStack(alignment: .leading, spacing: Scale.sp12) {
        if let notice = session.move?.notice(now: now) { words(Text(notice.title), Text(notice.detail)) }
        if let same = session.sameCode, same.state != .stacked { code(same) }
      }
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp12)
      .frame(maxWidth: .infinity, alignment: .leading)
      .card()
      .accessibilityElement(children: .contain)
    }
  }

  func words(_ title: Text, _ detail: Text) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      title.font(Face.smallMedium).foregroundStyle(Palette.title)
      detail.font(Face.mini).foregroundStyle(Palette.body)
    }
    .fixedSize(horizontal: false, vertical: true)
  }

  func code(_ same: SameCode) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      VStack(alignment: .leading, spacing: Scale.sp2) {
        Group {
          if same.state == .found { Text("Both change \(Text(same.functionName).monospaced())") } else { Text("Moving onto #\(same.prNumber)") }
        }
        .font(Face.smallMedium)
        .foregroundStyle(Palette.title)
        Button { model.open(sessionID: same.otherSessionID) } label: {
          Text("In \(same.fileName), also in \(Text("“\(same.otherTitle)”").foregroundStyle(Token.link))")
            .font(Face.mini).foregroundStyle(Palette.body).multilineTextAlignment(.leading).lineLimit(2)
        }
        .buttonStyle(.plain)
        if same.isReviewed { Text(SameCode.reviewedNote).font(Face.mini).foregroundStyle(Palette.body) }
      }
      if same.state == .found {
        HStack(spacing: Scale.sp8) {
          Button("Stack on #\(same.prNumber)") { decide(same, shouldIgnore: false) }.buttonStyle(.pillPrimary)
          Button("Ignore") { decide(same, shouldIgnore: true) }.buttonStyle(.pill)
        }
        .disabled(!model.canChangeStacks || model.isChangingStack(session.id))
      }
    }
  }

  func decide(_ same: SameCode, shouldIgnore: Bool) {
    model.changeStack(of: session, .sameCode(otherSessionID: same.otherSessionID, shouldIgnore: shouldIgnore))
  }
}

/// The order the finished pull requests should merge in.
struct MergeOrderSheet: View {
  let model: AppModel
  @SharedReader(.sessions) private var list
  /// A repository stays while its run takes its pull requests off the list.
  @State private var places: [MergePlace] = []

  var body: some View {
    let now = MergePlace.all(in: list.sessions)
    SheetFrame(title: "Ready to merge") {
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp24) {
          Text("Only what its agent has finished. One that fails is left out.").foregroundStyle(Palette.secondary)
          if places.isEmpty { Text("Nothing waits for a merge.") }
          ForEach(places) { MergePlaceSection(place: $0, sessions: list.sessions, model: model) }
        }
        .font(Face.body)
        .foregroundStyle(Palette.body)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Phone.gutter)
      }
    }
    .onChange(of: now, initial: true) { places += now.filter { !places.contains($0) } }
  }
}

/// One repository's order, kept current, and the button that merges it.
struct MergePlaceSection: View {
  let place: MergePlace
  let sessions: [Session]
  let model: AppModel
  @SharedReader private var reading: MergeOrderReading?
  @Dependency(\.date.now) private var now

  init(place: MergePlace, sessions: [Session], model: AppModel) {
    (self.place, self.sessions, self.model) = (place, sessions, model)
    _reading = SharedReader(.mergeOrder(place))
  }

  var body: some View {
    let order = reading?.order ?? MergeOrder()
    VStack(alignment: .leading, spacing: Scale.sp10) {
      Text(place.name).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title).accessibilityAddTraits(.isHeader)
      if let error = $reading.loadError {
        Text(error.localizedDescription).foregroundStyle(Token.red)
      } else if reading == nil {
        HStack(spacing: Scale.sp8) {
          Spinner()
          Text("Working out the order").foregroundStyle(Palette.secondary)
        }
      } else if order.groups.isEmpty {
        Text("Nothing waits for a merge.")
      }
      ForEach(Array(order.groups.enumerated()), id: \.element.id) { at, group in
        CardTitle("\(at + 1). \(group.title)").padding(.leading, Scale.sp16)
        CardRows { ForEach(group.items) { row($0, note: group.note($0)) } }
      }
      Group {
        if order.isRunning {
          Button("Stop after this one") { model.stopMerging(place) }.buttonStyle(.wide)
        } else if !order.groups.isEmpty {
          Button("Merge these \(order.picks.count)") { model.startMerging(place, order.picks) }.buttonStyle(.widePrimary)
        }
      }
      .disabled(model.isChangingStack(place.id))
      let stillBuilt = place.stillBuilt(in: sessions)
      if !stillBuilt.isEmpty {
        CardTitle("Still being built. Not merged.").padding(.leading, Scale.sp16).padding(.top, Scale.sp12)
        CardRows { ForEach(stillBuilt) { row(.init(sessionID: $0.id, prNumber: $0.prNumber ?? 0), note: "", isLater: true) } }
      }
      if let last = reading?.lastRun {
        CardTitle("Last time").padding(.leading, Scale.sp16)
        Text("\(last.summary.text).").padding(.leading, Scale.sp16)
        let leftOut = last.groups.flatMap { group in group.items.filter(\.isSkipped).map { ($0, group.note($0)) } }
        if !leftOut.isEmpty { CardRows { ForEach(leftOut, id: \.0.id) { row($0.0, note: $0.1) } } }
      }
    }
  }

  func row(_ item: MergeOrder.Item, note: String, isLater: Bool = false) -> some View {
    let session = sessions.first { $0.id == item.sessionID }
    let title = session?.displayTitle
    let owner = session?.prBuilder?.owner(now: now) ?? ""
    return Button {
      model.isMergeOrderShown = false
      model.open(sessionID: item.sessionID)
    } label: {
      VStack(alignment: .leading, spacing: Scale.sp2) {
        Text("\(Text(verbatim: "#\(item.prNumber)").foregroundStyle(Palette.secondary)) \(title ?? "")")
          .foregroundStyle(isLater ? Palette.secondary : Palette.title).lineLimit(2)
        if !owner.isEmpty {
          HStack(spacing: Scale.sp4) {
            Image(web: .chat, size: Scale.iconMd)
            Text(owner).lineLimit(1)
          }
          .font(Face.mini)
          .foregroundStyle(Palette.secondary)
        }
        if !note.isEmpty { Text(note).font(Face.mini).foregroundStyle(item.isSkipped ? Token.orange : Palette.secondary) }
      }
      .multilineTextAlignment(.leading)
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp8)
      .frame(maxWidth: .infinity, minHeight: Phone.target, alignment: .leading)
      .contentShape(Rectangle())
    }
    .buttonStyle(.row)
    .disabled(title == nil)
  }
}

/// Asks which computer a session goes on at, and starts its move there.
struct MoveSessionSheet: View {
  let session: Session
  @State private var choice: MoveChoice
  @SharedReader(.machines) private var machines
  @SharedReader(.offlineMachines) private var offline
  @Environment(\.dismiss) private var dismiss

  init(session: Session, model: AppModel) {
    self.session = session
    _choice = State(initialValue: MoveChoice(session, model: model))
  }

  var body: some View {
    let computers = choice.computers(machines, offline: offline.machines)
    let target = choice.target(among: computers)
    SheetFrame(title: MoveChoice.title) {
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp14) {
          Text(MoveChoice.explanation).foregroundStyle(Palette.secondary)
          if !computers.isEmpty { CardRows { ForEach(computers) { row($0, isOn: $0.id == target?.id) } }.disabled(choice.isStarting) }
          if let note = choice.note(to: target) { Text(note).foregroundStyle(Palette.body) }
          Button(target.map { "Move to \($0.hostname)" } ?? "Move") {
            Task { if await choice.start(to: target) { dismiss() } }
          }
          .buttonStyle(.widePrimary)
          .disabled(!choice.canStart(to: target))
        }
        .font(Face.body)
        .fixedSize(horizontal: false, vertical: true)
        .padding(Phone.gutter)
      }
    }
    .task(id: target?.id) { await choice.check(target) }
  }

  func row(_ machine: Machine, isOn: Bool) -> some View {
    Button { choice.choose(machine.id) } label: {
      HStack(spacing: Scale.sp10) {
        Text(MoveChoice.name(machine)).foregroundStyle(machine.isOnline ? Palette.title : Palette.secondary)
        Spacer(minLength: 0)
        if isOn { Image(web: .check, size: Scale.iconLg).foregroundStyle(Token.link) }
      }
      .padding(.horizontal, Scale.sp16)
      .frame(minHeight: Phone.target)
      .contentShape(Rectangle())
    }
    .buttonStyle(.row)
    .disabled(!machine.isOnline)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }
}
