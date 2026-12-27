import BossCore
import SwiftUI

/// A composer pill and the web's menu behind it (ComposerChip's picker): a search field over the
/// choices in their groups, each with what it means beside it and a tick on the current one. Typing
/// narrows the list, the arrow keys move through it and Return picks, as the filter panel does.
struct PillMenu: View {
  let title: String
  let icon: WebIconName
  let placeholder: String
  /// The model menu is wide enough for each model's description.
  var isWide = false
  /// The value now chosen, ticked in the menu.
  let selected: String?
  /// The groups for what is typed.
  let groups: (String) -> [PickGroup]
  /// Why there is nothing to choose, when it is not that nothing matches.
  var empty: String?
  let pick: (String) -> Void
  /// Where the typed words go, when the caller looks the choices up as they change.
  var query: Binding<String>?
  @State var isShown = false
  @State var ownQuery = ""

  var body: some View {
    Button { isShown.toggle() } label: { Pill(title: title, icon: icon) }
      .buttonStyle(.plain)
      .menuPanel(isPresented: $isShown) {
        PickPanel(
          placeholder: placeholder, isWide: isWide, selected: selected, groups: groups, empty: empty, query: query ?? $ownQuery
        ) { value in
          pick(value)
          isShown = false
        }
      }
  }
}

struct PickPanel: View {
  let placeholder: String
  let isWide: Bool
  let selected: String?
  let groups: (String) -> [PickGroup]
  var empty: String?
  @Binding var query: String
  let pick: (String) -> Void
  @State var highlight = -1
  @FocusState var isFocused: Bool

  var body: some View {
    let shown = groups(query)
    let rows = shown.flatMap(\.rows)
    VStack(alignment: .leading, spacing: 0) {
      FilterSearchField(placeholder: placeholder, label: placeholder, text: $query)
        .focused($isFocused)
        .onChange(of: query) { highlight = -1 }
        .onKeyPress(.downArrow) { move(by: 1, count: rows.count) }
        .onKeyPress(.upArrow) { move(by: -1, count: rows.count) }
        .onKeyPress(.return) {
          let at = highlight >= 0 ? highlight : (rows.firstIndex(where: \.isEnabled) ?? -1)
          guard rows.indices.contains(at), rows[at].isEnabled else { return .ignored }
          pick(rows[at].value)
          return .handled
        }
      ScrollView {
        VStack(alignment: .leading, spacing: 0) {
          if rows.isEmpty {
            Text(empty ?? "No matches")
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.secondary)
              .fixedSize(horizontal: false, vertical: true)
              .padding(.horizontal, Scale.sp14)
              .padding(.vertical, Scale.sp8)
          }
          ForEach(Array(shown.enumerated()), id: \.offset) { _, group in
            if let label = group.label {
              Text(label)
                .font(.system(size: Scale.fsMini))
                .foregroundStyle(Palette.secondary)
                .padding(.horizontal, Scale.sp14)
                .padding(.top, Scale.sp8)
                .padding(.bottom, Scale.sp4)
            }
            ForEach(group.rows) { row in
              let at = rows.firstIndex { $0.value == row.value } ?? -1
              FilterRow(isHighlighted: at == highlight, action: { if row.isEnabled { pick(row.value) } }) {
                if let icon = row.icon.flatMap(WebIconName.init(rawValue:)) {
                  Image(web: icon, size: Scale.iconLg).foregroundStyle(Palette.secondary)
                }
                Text(row.label).foregroundStyle(row.isEnabled ? Token.text : Palette.secondary)
                Spacer(minLength: Scale.sp16)
                if !row.detail.isEmpty {
                  Text(row.detail).foregroundStyle(Palette.secondary).truncationMode(.tail)
                }
                if row.value == selected {
                  Image(web: .check, size: Scale.iconMd).foregroundStyle(Palette.body)
                }
              }
              .disabled(!row.isEnabled)
              .accessibilityAddTraits(row.value == selected ? .isSelected : [])
            }
          }
        }
        .padding(.vertical, Scale.sp6)
      }
      .frame(maxHeight: 360)
      .scrollBounceBehavior(.basedOnSize)
    }
    .frame(width: isWide ? 420 : 240)
    .background(Palette.menu)
    .onAppear { isFocused = true }
  }

  func move(by step: Int, count: Int) -> KeyPress.Result {
    guard count > 0 else { return .ignored }
    highlight = highlight < 0 ? (step > 0 ? 0 : count - 1) : (highlight + step + count) % count
    return .handled
  }
}
