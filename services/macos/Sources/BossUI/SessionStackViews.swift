import BossApp
import BossCore
import Dependencies
import Sharing
import SwiftUI

// A session's stack (SessionStack.tsx, SessionStack.css): its parts in the details panel, and the
// card at the start of a chat that says what its pull request builds on.

/// One part, which opens its session.
struct StackPartRow: View {
  let part: StackPart
  var note = ""
  let isOpen: Bool
  let model: AppModel
  @State var isHovered = false

  var body: some View {
    let s = part.session
    Button { model.open(sessionID: s.id) } label: {
      HStack(spacing: Scale.sp10) {
        if let place = part.place {
          Text(verbatim: "\(place)").monospacedDigit().foregroundStyle(Palette.secondary).frame(width: Scale.sp12)
        }
        VStack(alignment: .leading, spacing: 0) {
          if s.isNameLoading {
            LoadingName(seed: s.id)
          } else {
            Text(s.displayTitle).fontWeight(.medium).foregroundStyle(Token.text).lineLimit(1).truncationMode(.tail)
          }
          HStack(spacing: Scale.sp4) {
            Text(verbatim: "#\(s.prNumber ?? 0)\(note.isEmpty ? "" : ", \(note)")").foregroundStyle(Palette.secondary)
            if part.place != nil, s.prAddedLines + s.prDeletedLines > 0 {
              Text(verbatim: "+\(s.prAddedLines.formatted())").foregroundStyle(Token.green)
              Text(verbatim: "−\(s.prDeletedLines.formatted())").foregroundStyle(Token.red)
            }
          }
          .font(.system(size: Scale.fsMini))
          .monospacedDigit()
          .lineLimit(1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        StatusPill(status: s.status).fixedSize()
      }
      .font(.system(size: Scale.fsSmall))
      .padding(.vertical, Scale.sp6)
      .padding(.horizontal, Scale.sp8)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isOpen || isHovered ? Token.hover : .clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .padding(.horizontal, -Scale.sp8)
    .accessibilityAddTraits(isOpen ? .isSelected : [])
  }
}

/// The details panel's stack: the parts that can merge now, top one first, then what isn't ready.
struct StackGroup: View {
  let session: Session
  let model: AppModel
  @SharedReader(.sessions) var list

  var body: some View {
    if let stack = SessionStack(of: session, in: list.sessions) {
      VStack(alignment: .leading, spacing: 0) {
        HStack {
          Text("Stack")
            .font(.system(size: Scale.fsSmall, weight: .medium))
            .foregroundStyle(Palette.secondary)
            .accessibilityAddTraits(.isHeader)
          Spacer(minLength: Scale.sp8)
          if !stack.ready.isEmpty {
            Button(stack.mergeLabel) { model.askMergeStack(stack, of: session) }
              .primaryButton()
              .disabled(!model.canChangeStacks || model.isChangingStack(MergePlace(of: session).id))
          }
        }
        .frame(minHeight: Scale.hCtl)
        .padding(.bottom, Scale.sp4)
        ForEach(stack.ready.reversed()) { row($0, stack) }
        if !stack.ready.isEmpty { Divider().overlay(Token.border).padding(.top, Scale.sp4) }
        Text("on \(stack.base)")
          .font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).padding(.top, Scale.sp6)
        if !stack.waiting.isEmpty {
          Text("Not ready yet")
            .font(.system(size: Scale.fsMini, weight: .medium))
            .foregroundStyle(Palette.secondary)
            .padding(.top, Scale.sp12)
            .padding(.bottom, Scale.sp4)
            .accessibilityAddTraits(.isHeader)
          ForEach(stack.waiting) { row($0, stack) }
        }
      }
      .padding(.bottom, Scale.sp18)
      .accessibilityElement(children: .contain)
      .accessibilityLabel("Stack")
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
  @SharedReader(.sessions) var list

  var body: some View {
    let parts = session.ownParts(in: list.sessions)
    if !parts.isEmpty {
      card("Bossanova started a stack", action: "Keep it as one pull request", .fold) {
        VStack(spacing: 0) {
          ForEach(parts) { StackPartRow(part: $0, isOpen: $0.id == session.id, model: model) }
        }
        .padding(.horizontal, Scale.sp8)
      }
    } else if let parent = session.stackParent(in: list.sessions), let stack = SessionStack(of: session, in: list.sessions) {
      let same = session.sameCode.flatMap { $0.prNumber == parent.prNumber ? $0 : nil }
      card(same?.stackedHead ?? "This builds on #\(parent.prNumber)", action: "Start from \(stack.ground) instead", .unstack) {
        if let same { sides(same) } else { builds(on: parent) }
      }
    }
  }

  func card(_ title: String, action: String, _ change: StackChange, @ViewBuilder _ content: () -> some View) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      Text(title).fontWeight(.semibold).foregroundStyle(Token.text)
      content()
      Button(action) { model.changeStack(of: session, change) }
        .secondaryButton()
        .disabled(!model.canChangeStacks || model.isChangingStack(session.id))
    }
    .font(.system(size: Scale.fs14))
    .foregroundStyle(Palette.body)
    .padding(.vertical, Scale.sp14)
    .padding(.horizontal, Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
    .background(RoundedRectangle(cornerRadius: Scale.rXl).fill(Palette.card))
    .overlay(RoundedRectangle(cornerRadius: Scale.rXl).strokeBorder(Token.border))
    .padding(.bottom, Scale.sp24)
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Stack")
  }

  func builds(on parent: StackParent) -> some View {
    SessionWords("\(parent.title.isEmpty ? "#\(parent.prNumber)" : parent.title)", " isn’t merged yet. This doesn’t wait for it, and moves by itself once it is.", opens: parent.session?.id, model: model)
  }

  /// What each of the two sessions does now.
  func sides(_ same: SameCode) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Text(same.otherTitle).fontWeight(.medium).foregroundStyle(Token.text)
      Text("Carries on in #\(same.prNumber).").padding(.bottom, Scale.sp6)
      Text("This session").fontWeight(.medium).foregroundStyle(Token.text)
      Text("Is on its branch now, because both change \(Text(same.functionName).monospaced()). Its pull request is stacked on #\(same.prNumber), and moves by itself once that one is merged.")
    }
    .fixedSize(horizontal: false, vertical: true)
  }
}

/// Over the reply box, and under the session in the list and on the board: it is on its way to
/// another computer or could not go, and an older session changes the same function.
struct SessionNotices: View {
  enum Place { case chat, row, card }

  let session: Session
  let model: AppModel
  var place = Place.chat
  @Dependency(\.date.now) var now

  var body: some View {
    if let notice = session.move?.notice(now: now) {
      framed("Move to another computer") { words(Text(notice.title), Text(notice.detail)) }
    }
    if let same = session.sameCode, same.state != .stacked {
      framed("Same code") {
        ViewThatFits(in: .horizontal) {
          HStack(spacing: Scale.sp12) {
            found(same).frame(minWidth: 192, idealWidth: 192, maxWidth: .infinity, alignment: .leading)
            buttons(same)
          }
          VStack(alignment: .leading, spacing: Scale.sp8) {
            found(same)
            buttons(same)
          }
        }
      }
    }
  }

  func framed(_ label: String, @ViewBuilder _ content: () -> some View) -> some View {
    content()
      .font(.system(size: Scale.fsSmall))
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.vertical, Scale.sp10)
      .padding(.horizontal, place == .card ? 0 : Scale.sp14)
      .background { if place != .card { RoundedRectangle(cornerRadius: Scale.rGroup).fill(Palette.card) } }
      .overlay {
        if place != .card { RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.border) }
      }
      .overlay(alignment: .top) { if place == .card { Token.border.frame(height: 1) } }
      .padding(.horizontal, place == .row ? Scale.sp20 : place == .card ? Scale.sp4 : 0)
      .padding(.bottom, place == .row ? Scale.sp8 : 0)
      .accessibilityElement(children: .contain)
      .accessibilityLabel(label)
  }

  func words(_ title: Text, _ detail: Text) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      title.fontWeight(.medium).foregroundStyle(Token.text)
      detail.font(.system(size: Scale.fsMini)).foregroundStyle(Palette.body)
    }
    .fixedSize(horizontal: false, vertical: true)
  }

  func found(_ same: SameCode) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Group {
        if same.state == .found { Text("Both change \(Text(same.functionName).monospaced())") } else { Text("Moving onto #\(same.prNumber)") }
      }
      .fontWeight(.medium)
      .foregroundStyle(Token.text)
      HStack(spacing: 0) {
        Text("In \(same.fileName), also in ").help(same.file).fixedSize()
        Button("“\(same.otherTitle)”") { model.open(sessionID: same.otherSessionID) }
          .buttonStyle(.plain).foregroundStyle(Token.link).lineLimit(1).truncationMode(.tail)
      }
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.body)
      if same.isReviewed { Text(SameCode.reviewedNote).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.body) }
    }
  }

  @ViewBuilder func buttons(_ same: SameCode) -> some View {
    if same.state == .found {
      HStack(spacing: Scale.sp4) {
        Button("Stack on #\(same.prNumber)") { decide(same, shouldIgnore: false) }.secondaryButton()
        Button("Ignore") { decide(same, shouldIgnore: true) }.plainButton()
      }
      .fixedSize()
      .disabled(!model.canChangeStacks || model.isChangingStack(session.id))
    }
  }

  func decide(_ same: SameCode, shouldIgnore: Bool) {
    model.changeStack(of: session, .sameCode(otherSessionID: same.otherSessionID, shouldIgnore: shouldIgnore))
  }
}
