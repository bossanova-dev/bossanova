import BossCore
import SwiftUI

/// The repository settings rows that pick the mark: each choice drawn as the mark it would give,
/// ringed when it is the one in use (services/web/src/features/repos/components/RepoMarkRows.tsx).
struct RepoMarkRows: View {
  let originURL: String
  @Binding var settings: RepoSettings
  /// The mark the repository's sessions show, drawn where the settings came sealed.
  var knownMark: RepoMark?

  var mark: RepoMark {
    if isLocked, let knownMark { return knownMark }
    return RepoMark(originURL: originURL, displayName: settings.displayName, choice: choice)
  }

  var choice: RepoMarkChoice {
    RepoMarkChoice(color: settings.markColor ?? "", icon: settings.markIcon ?? "")
  }

  /// A sealed mark this Mac has not opened is not edited blind.
  var isLocked: Bool { settings.hasSealedScripts }

  var body: some View {
    row("Color", "Shown before this repository’s name") {
      ForEach(RepoMark.Tint.allCases, id: \.self) { color in
        swatch(RepoMark(color: color, icon: mark.icon), name: color.label, isChosen: color == mark.color) {
          settings.markColor = color.rawValue
        }
      }
    }
    row("Icon", "Shown inside the color before this repository’s name") {
      ForEach(RepoMark.Icon.allCases, id: \.self) { icon in
        swatch(RepoMark(color: mark.color, icon: icon), name: icon.label, isChosen: icon == mark.icon) {
          settings.markIcon = icon.rawValue
        }
      }
      if !choice.isEmpty {
        Button("Use default") {
          settings.markColor = ""
          settings.markIcon = ""
        }
        .pillButton(small: true)
        .padding(.leading, Scale.sp6)
        .disabled(isLocked)
      }
    }
  }

  func row(_ title: String, _ description: String, @ViewBuilder choices: () -> some View) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      SettingsRowText(title: { Text(title) }, description: description)
      HStack(spacing: Scale.sp2) { choices() }
    }
    .padding(.vertical, Scale.sp16)
    .accessibilityElement(children: .contain)
    .accessibilityLabel(title)
  }

  func swatch(_ mark: RepoMark, name: String, isChosen: Bool, choose: @escaping () -> Void) -> some View {
    Button(action: choose) {
      RepoMarkView(mark: mark)
        .frame(width: Scale.hCtl, height: Scale.hCtl)
        .overlay(
          RoundedRectangle(cornerRadius: Scale.rSm)
            .strokeBorder(isChosen ? Palette.secondary : .clear, lineWidth: 1))
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .disabled(isLocked)
    .opacity(isLocked ? 0.5 : 1)
    .help(name)
    .accessibilityLabel(name)
    .accessibilityAddTraits(isChosen ? .isSelected : [])
  }
}
