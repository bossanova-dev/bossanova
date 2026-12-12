import BossCore
import SwiftUI

/// Under the board or the list (services/web/src/features/sessions/components/SessionsFoot.tsx):
/// how many sessions the filters hide, with Clear filters, and how many are snoozed until they
/// change, with Show them, centred on one 48pt line. Boxed, it is the empty state's box, one 56pt
/// row per note.
struct SessionsFoot: View {
  let hidden: Int
  let snoozed: [Session]
  let clear: () -> Void
  let unsnooze: ([Session]) async -> Void
  var canUnsnooze = true
  var isBoxed = false
  @State var isUnsnoozing = false

  var body: some View {
    if hidden > 0 || !snoozed.isEmpty {
      if isBoxed {
        VStack(spacing: 0) {
          if hidden > 0 { hiddenNote.boxedRow() }
          if hidden > 0, !snoozed.isEmpty { Rectangle().fill(Token.fieldBorder).frame(height: Scale.strokeHair) }
          if !snoozed.isEmpty { snoozedNote.boxedRow() }
        }
        .frame(width: Scale.panelWMd)
        .overlay(RoundedRectangle(cornerRadius: Scale.rXs).strokeBorder(Token.fieldBorder, lineWidth: Scale.strokeHair))
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.secondary)
      } else {
        HStack(spacing: Scale.sp20) {
          if hidden > 0 { hiddenNote }
          if !snoozed.isEmpty { snoozedNote }
        }
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.secondary)
        .frame(maxWidth: .infinity)
        .frame(height: 48)
      }
    }
  }

  @ViewBuilder var hiddenNote: some View {
    HStack(spacing: 0) {
      Text(hidden == 1 ? "1 session" : "\(hidden) sessions").fontWeight(.medium).foregroundStyle(Token.text)
      Text(" hidden by filters")
    }
    // Boxed, the action sits at the row's end.
    if isBoxed { Spacer(minLength: Scale.sp8) }
    Button(action: clear) {
      HStack(spacing: Scale.sp4) {
        Text("Clear filters")
        Image(web: .x, size: isBoxed ? Scale.sp12 : Scale.iconLg)
      }
    }
    .buttonStyle(FootButtonStyle())
  }

  @ViewBuilder var snoozedNote: some View {
    let isOne = snoozed.count == 1
    HStack(spacing: 0) {
      Text("\(snoozed.count) snoozed").fontWeight(.medium).foregroundStyle(Token.text)
      Text(isOne ? " until it changes" : " until they change")
    }
    if isBoxed { Spacer(minLength: Scale.sp8) }
    Button(isOne ? "Show it" : "Show them") {
      isUnsnoozing = true
      Task {
        await unsnooze(snoozed)
        isUnsnoozing = false
      }
    }
    .buttonStyle(FootButtonStyle())
    .disabled(isUnsnoozing || !canUnsnooze)
  }
}

extension View {
  /// One note of the boxed foot: its words, then its action at the end.
  fileprivate func boxedRow() -> some View {
    HStack { self }
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.leading, Scale.sp16 + Scale.sp5)
      .padding(.trailing, Scale.sp16)
      .frame(height: Scale.sp24 * 2 + Scale.sp8)
  }
}

/// The foot's actions: medium words in `--text-2`, `--text` under the pointer.
struct FootButtonStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View { FootButtonBody(configuration: configuration) }
}

struct FootButtonBody: View {
  let configuration: ButtonStyleConfiguration
  @State var isHovered = false

  var body: some View {
    configuration.label
      .fontWeight(.medium)
      .foregroundStyle(isHovered || configuration.isPressed ? Token.text : Palette.body)
      .contentShape(Rectangle())
      .onHover { isHovered = $0 }
  }
}

/// Filters that leave nothing (the web's NoSessions in SessionsContent.tsx): the title, then the
/// foot boxed under it.
struct NoSessions: View {
  let hidden: Int
  let snoozed: [Session]
  let clear: () -> Void
  let unsnooze: ([Session]) async -> Void
  var canUnsnooze = true

  var body: some View {
    VStack(spacing: Scale.sp20) {
      Text("No sessions match the selected filters")
        .font(.system(size: Scale.fsRegular, weight: .semibold))
        .foregroundStyle(Palette.secondary)
      SessionsFoot(hidden: hidden, snoozed: snoozed, clear: clear, unsnooze: unsnooze, canUnsnooze: canUnsnooze, isBoxed: true)
    }
    .padding(Scale.sp24)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .accessibilityElement(children: .contain)
  }
}
