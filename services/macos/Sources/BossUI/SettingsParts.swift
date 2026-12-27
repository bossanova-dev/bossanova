import AppKit
import BossApp
import BossCore
import Sharing
import SwiftUI

// The web's settings building blocks (services/web/src/shared/ui/settings), drawn in its tokens:
// a page is a 640pt column of cards or a full-width list; a card opens on its header band and
// holds 65pt rows split by hairlines, each a title and description beside its control; a list is
// a toolbar over a banded table. Every settings page builds on these and nothing else.

// MARK: - Pages

/// What a drill-in page (a daemon, a trigger) puts in the Settings window's breadcrumb, after
/// the list it was opened from. The window owns it; a page outside the window sees none.
@MainActor @Observable final class SettingsCrumb {
  var drill: String?
}

extension EnvironmentValues {
  @Entry var settingsCrumb: SettingsCrumb?
  /// The space above a page's first card, inside its scroll view.
  @Entry var settingsPageTop: CGFloat = Scale.sp32
  /// Moves the Settings window to another page, as a row that links to one does.
  @Entry var openSettingsPage: (SettingsView.Page) -> Void = { _ in }
}

extension View {
  /// Names a page opened from a list: the breadcrumb ends on it, and its list in the breadcrumb
  /// leads back, so the system's back button is not drawn.
  func settingsDrill(_ title: String) -> some View { modifier(SettingsDrill(title: title)) }
}

struct SettingsDrill: ViewModifier {
  let title: String
  @Environment(\.settingsCrumb) var crumb

  func body(content: Content) -> some View {
    content
      .navigationBarBackButtonHidden(true)
      .onAppear { crumb?.drill = title }
      .onChange(of: title) { crumb?.drill = title }
      .onDisappear { if crumb?.drill == title { crumb?.drill = nil } }
  }
}

/// A form page (SettingsPage.css `.set-page`): a 640pt column of cards 32pt from the top, 16pt
/// apart, with an optional lede over them.
struct SettingsPage<Content: View>: View {
  let title: String
  var lede: String?
  /// Narrows the column to its widest line, up to 640pt, as a page outside the settings frame
  /// does on the web, where `.page-main`'s flex column shrinks `.set-page` to fit.
  var fitsContent = false
  @ViewBuilder let content: Content
  @Environment(\.settingsPageTop) var top

  init(_ title: String, lede: String? = nil, fitsContent: Bool = false, @ViewBuilder content: () -> Content) {
    self.title = title
    self.lede = lede
    self.fitsContent = fitsContent
    self.content = content()
  }

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp16) {
        if let lede, !lede.isEmpty {
          Text(lede)
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .lineSpacing(Scale.fsSmall * (Scale.lhRelaxed - 1.2))
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, Scale.sp16)
        }
        content
      }
      .frame(maxWidth: SettingsMetrics.column, alignment: .leading)
      .fixedSize(horizontal: fitsContent, vertical: false)
      .padding(.horizontal, Scale.sp24)
      .padding(.top, top)
      .padding(.bottom, SettingsMetrics.pageFoot)
      .frame(maxWidth: .infinity)
    }
    .background(Palette.content)
    .navigationTitle(title)
  }
}

/// A list page (`.set-list`): the toolbar and the list under it, 56pt in from each side; a table
/// in it runs to the panel's edges.
struct SettingsListPage<Tools: View, Content: View>: View {
  let title: String
  @ViewBuilder let tools: Tools
  @ViewBuilder let content: Content
  @Environment(\.settingsPageTop) var top

  init(_ title: String, @ViewBuilder tools: () -> Tools, @ViewBuilder content: () -> Content) {
    self.title = title
    self.tools = tools()
    self.content = content()
  }

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp16) {
        tools
        content
      }
      .padding(.horizontal, SettingsMetrics.listInset)
      .padding(.top, top)
      .padding(.bottom, SettingsMetrics.pageFoot)
      .frame(maxWidth: .infinity, alignment: .leading)
    }
    .background(Palette.content)
    .navigationTitle(title)
  }
}

enum SettingsMetrics {
  /// The form column: the web's 688pt page less its 24pt sides.
  static let column: CGFloat = 640
  /// The space under a page's last card.
  static let pageFoot: CGFloat = 80
  /// A list page's sides (`--lp`).
  static let listInset: CGFloat = 56
  /// A row's least height: 16pt above and below a title and its description.
  static let rowHeight: CGFloat = 65
  /// The last row of a group, which holds a note and an action.
  static let emptyRowHeight: CGFloat = 64
  /// A table row's height.
  static let tableRowHeight: CGFloat = 50
  /// The settings input's width (`.set-input`).
  static let inputWidth: CGFloat = 256
  /// The list toolbar's search field.
  static let searchWidth: CGFloat = 300
  /// A table's words' inset from the panel's edge: the list's sides and 4pt more.
  static let tableLead: CGFloat = listInset + Scale.sp4
  /// A table band's and a row's hover inset from the panel's edges.
  static let tableInset: CGFloat = Scale.sp8
}

// MARK: - Cards and rows

extension View {
  /// A settings card (`.set-group`): `--card` with 10pt corners, its ring and a faint drop.
  func settingsCard() -> some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rGroup)
    return
      self
      .frame(maxWidth: .infinity, alignment: .leading)
      .clipShape(shape)
      .background(shape.fill(Palette.card).shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
      .overlay(shape.strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
  }
}

/// Rows 16pt in from the card's sides, each after the first under a hairline.
struct SettingsRows<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Group(subviews: content) { rows in
        ForEach(rows) { row in
          // The rule is drawn over the row's top edge, as the web's inset shadow is, so it adds
          // no height.
          row.overlay(alignment: .top) {
            if row.id != rows.first?.id { Rectangle().fill(Palette.hairline).frame(height: 1) }
          }
        }
      }
    }
    .padding(.horizontal, Scale.sp16)
  }
}

/// A card of rows with no header band.
struct SettingsGroup<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View { SettingsRows { content }.settingsCard() }
}

/// A card of rows under its header band (`SettingsSection`): the title, its note and the
/// card's actions.
struct SettingsSection<Actions: View, Content: View>: View {
  let title: String
  var note: String?
  @ViewBuilder let actions: Actions
  @ViewBuilder let content: Content

  init(_ title: String, note: String? = nil, @ViewBuilder actions: () -> Actions, @ViewBuilder content: () -> Content) {
    self.title = title
    self.note = note
    self.actions = actions()
    self.content = content()
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      SettingsCardHead(title: title, note: note) { actions }
      SettingsRows { content }
    }
    .settingsCard()
  }
}

extension SettingsSection where Actions == EmptyView {
  init(_ title: String, note: String? = nil, @ViewBuilder content: () -> Content) {
    self.init(title, note: note, actions: { EmptyView() }, content: content)
  }
}

/// A card's 40pt header band (services/web/src/shared/ui/CardHead.css): tinted, ruled off from
/// the rows, its actions at the right.
struct SettingsCardHead<Actions: View>: View {
  let title: String
  var note: String?
  @ViewBuilder let actions: Actions

  var body: some View {
    HStack(spacing: Scale.sp8) {
      VStack(alignment: .leading, spacing: 0) {
        Text(title)
          .font(.system(size: Scale.fsSmall, weight: .medium))
          .foregroundStyle(Palette.cardBody)
          .accessibilityAddTraits(.isHeader)
        if let note {
          Text(note).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.cardSecondary)
        }
      }
      .padding(.vertical, Scale.sp6)
      .frame(maxWidth: .infinity, alignment: .leading)
      actions
    }
    .padding(.leading, Scale.sp16)
    .padding(.trailing, Scale.sp10)
    .frame(minHeight: Scale.hCardHead)
    .background(Token.cardHeadBg)
    .overlay(alignment: .bottom) { Rectangle().fill(Token.cardHeadRule).frame(height: 1) }
  }
}

/// A row's words: its 13pt title, then its description 3pt under it.
struct SettingsRowText<Title: View>: View {
  @ViewBuilder let title: Title
  var description: String?

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp3) {
      title
        .font(.system(size: Scale.fsSmall, weight: .medium))
        .foregroundStyle(Palette.title)
        .fixedSize(horizontal: false, vertical: true)
      if let description, !description.isEmpty {
        Text(description)
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.cardSecondary)
          .fixedSize(horizontal: false, vertical: true)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }
}

/// One row (`.set-row`): what it is, then its control or controls at the right.
struct SettingsRow<Title: View, Control: View>: View {
  @ViewBuilder let title: Title
  var description: String?
  @ViewBuilder let control: Control

  init(description: String? = nil, @ViewBuilder title: () -> Title, @ViewBuilder control: () -> Control) {
    self.title = title()
    self.description = description
    self.control = control()
  }

  var body: some View {
    HStack(spacing: Scale.sp12) {
      SettingsRowText(title: { title }, description: description)
      control
    }
    .padding(.vertical, Scale.sp16)
    .frame(minHeight: SettingsMetrics.rowHeight)
  }
}

extension SettingsRow where Title == Text {
  init(_ title: String, description: String? = nil, @ViewBuilder control: () -> Control) {
    self.init(description: description, title: { Text(title) }, control: control)
  }
}

extension SettingsRow where Title == Text, Control == EmptyView {
  init(_ title: String, description: String? = nil) {
    self.init(description: description, title: { Text(title) }, control: { EmptyView() })
  }
}

/// A row that opens another page (`.set-row.is-nav`): an icon tile, the words, a value and a
/// chevron that brightens under the pointer.
struct SettingsNavRowLabel: View {
  /// A status word and its dot, before the chevron.
  struct Status {
    let text: String
    let intent: DisplayIntent
  }

  let icon: WebIconName
  let title: String
  let description: String
  var value: String?
  var status: Status?
  @State var isHovered = false

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Image(web: icon, size: Scale.iconMd)
        .foregroundStyle(Palette.secondary)
        .frame(width: Scale.hCtl, height: Scale.hCtl)
        .background(RoundedRectangle(cornerRadius: Scale.rSm).fill(Token.btn))
      SettingsRowText(title: { Text(title) }, description: description)
      if let value {
        Text(value).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).lineLimit(1)
      }
      if let status { StatusDot(text: status.text, intent: status.intent) }
      Image(web: .right, size: Scale.iconMd).foregroundStyle(isHovered ? Palette.body : Palette.secondary)
    }
    .padding(.vertical, Scale.sp16)
    .frame(minHeight: SettingsMetrics.rowHeight)
    .contentShape(Rectangle())
    .onHover { isHovered = $0 }
  }
}

/// A navigation row that runs an action, such as moving to another settings page.
struct SettingsNavRow: View {
  let icon: WebIconName
  let title: String
  let description: String
  var value: String?
  let action: () -> Void

  var body: some View {
    Button(action: action) { SettingsNavRowLabel(icon: icon, title: title, description: description, value: value) }
      .buttonStyle(.plain)
      .linkCursor()
  }
}

/// A navigation row that pushes a page onto the settings page's stack.
struct SettingsNavLink<Destination: View>: View {
  let icon: WebIconName
  let title: String
  let description: String
  var value: String?
  var status: SettingsNavRowLabel.Status?
  @ViewBuilder let destination: () -> Destination

  var body: some View {
    NavigationLink(destination: destination) {
      SettingsNavRowLabel(icon: icon, title: title, description: description, value: value, status: status)
    }
    .buttonStyle(.plain)
    .linkCursor()
  }
}

/// The last row of a group (`.set-empty`): a note at the left, an action at the right.
struct SettingsEmptyRow<Action: View>: View {
  var note: String
  @ViewBuilder let action: Action

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Text(note)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.cardSecondary)
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
      HStack(spacing: Scale.sp4) { action }
    }
    .frame(minHeight: SettingsMetrics.emptyRowHeight)
  }
}

extension SettingsEmptyRow where Action == EmptyView {
  init(note: String) { self.init(note: note) { EmptyView() } }
}

extension SettingsEmptyRow where Action == ReadAgainButton? {
  init(_ note: EmptyListNote, model: AppModel) {
    self.init(note: note.text) { note.isUnread ? ReadAgainButton(model: model) : nil }
  }
}

/// Reads every polled list again.
struct ReadAgainButton: View {
  let model: AppModel
  var body: some View { Button("Try again") { model.router.readAgain() }.pillButton(small: true) }
}

/// A list still being read, or one that could not be, which is not the same as an empty one.
struct SettingsReadRow: View {
  let loading: String
  let error: String?
  let read: () async -> Void

  var body: some View {
    SettingsEmptyRow(note: error ?? loading) {
      if error != nil { Button("Try again") { Task { await read() } }.pillButton(small: true) }
    }
  }
}

extension AppModel {
  /// Makes a change, and says so when it could not be made.
  func attempt(_ work: () async throws -> Void) async {
    do { try await work() } catch { banner = Banner(text: error.localizedDescription, isError: true) }
  }
}

/// A row whose fields stack full width (`.set-row.is-stack`), as a form inside a card does.
struct SettingsStackRow<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) { content }
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.vertical, Scale.sp16)
  }
}

/// A command or secret in the mono face on `--code-bg`, selectable.
struct SettingsCode: View {
  let text: String

  var body: some View {
    Text(text)
      .font(.system(size: Scale.fsMini, design: .monospaced))
      .foregroundStyle(Palette.cardBody)
      .textSelection(.enabled)
      .lineLimit(2)
      .truncationMode(.middle)
      .padding(.horizontal, Scale.sp6)
      .padding(.vertical, Scale.sp4)
      .frame(maxWidth: .infinity, minHeight: Scale.hCtlXs, alignment: .leading)
      .background(RoundedRectangle(cornerRadius: Scale.rXs).fill(Token.codeBg))
  }
}

/// A secret shown once, right after it was made (`SecretReveal`): copy it now, then Done drops
/// it.
struct SettingsSecretRow: View {
  let title: String
  var description = "Copy it now. You won’t be able to see it again."
  let value: String
  let done: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      SettingsRowText(title: { Text(title) }, description: description)
      HStack(spacing: Scale.sp6) {
        SettingsCode(text: value).lineLimit(1)
        CopyButton(text: value)
        Button("Done", action: done).pillButton(small: true)
      }
    }
    .padding(.vertical, Scale.sp16)
  }
}

/// Cancel and the primary action under a form (`.set-fbtns`), with the failed check's reason at
/// the left.
struct SettingsFormButtons<Buttons: View>: View {
  var error: String?
  @ViewBuilder let buttons: Buttons

  var body: some View {
    HStack(spacing: Scale.sp8) {
      if let error {
        Text(error)
          .font(.system(size: Scale.fsSmall))
          .foregroundStyle(Color.bossDanger)
          .fixedSize(horizontal: false, vertical: true)
      }
      Spacer(minLength: 0)
      buttons
    }
  }
}

// MARK: - Controls

/// The 30×20 settings switch (`.set-tog`). `label` names it for VoiceOver.
struct SettingsToggle: View {
  let label: String
  @Binding var isOn: Bool

  var body: some View {
    Toggle(label, isOn: $isOn).toggleStyle(WebSwitchStyle()).labelsHidden()
  }
}

struct WebSwitchStyle: ToggleStyle {
  func makeBody(configuration: Configuration) -> some View { WebSwitch(configuration: configuration) }
}

/// The switch itself: the accent when on, `--tog-off` when off, its knob leaning toward the
/// middle under the pointer.
struct WebSwitch: View {
  let configuration: ToggleStyleConfiguration
  @Environment(\.isEnabled) var isEnabled
  @State var isHovered = false

  var body: some View {
    let isOn = configuration.isOn
    let lean: CGFloat = isEnabled && isHovered ? (isOn ? -2 : 2) : 0
    Capsule()
      .fill(isOn ? Token.accent : Token.togOff)
      .frame(width: 30, height: 20)
      .overlay(alignment: .leading) {
        Circle().fill(Token.togKnob).frame(width: 14, height: 14).offset(x: Scale.sp3 + (isOn ? 10 : 0) + lean)
      }
      .animation(.easeOut(duration: 0.15), value: isOn)
      .animation(.easeOut(duration: 0.1), value: isHovered)
      .opacity(isEnabled ? 1 : 0.6)
      .contentShape(Capsule())
      .onTapGesture { if isEnabled { configuration.isOn.toggle() } }
      .onHover { isHovered = $0 }
      .accessibilityRepresentation { Toggle(isOn: configuration.$isOn) { configuration.label } }
  }
}

extension View {
  /// The settings input (`.set-input`): 256×32 on `--card`, its border `--chip-border`, or the
  /// accent while it is being typed in. A nil width fills the row.
  func settingsField(width: CGFloat? = SettingsMetrics.inputWidth, isFocused: Bool = false, isInvalid: Bool = false) -> some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rControl)
    return
      self
      .textFieldStyle(.plain)
      .font(.system(size: Scale.fsSmall))
      .foregroundStyle(Palette.title)
      .padding(.horizontal, Scale.sp12)
      .padding(.vertical, Scale.sp6)
      .frame(minHeight: Scale.hCtlLg)
      .frame(width: width)
      .frame(maxWidth: width == nil ? .infinity : nil, alignment: .leading)
      .background(shape.fill(Palette.card))
      .overlay(shape.strokeBorder(isInvalid ? Color.bossDanger : isFocused ? Token.accent : Token.chipBorder, lineWidth: 1))
  }
}

/// The settings select (shared/ui/Select's `.ui-select`): the choice on `--field` with a chevron,
/// opening the app's menu of the choices under it, a tick on the current one.
struct SettingsSelect<Value: Hashable>: View {
  let label: String
  @Binding var selection: Value
  let options: [(value: Value, label: String)]
  /// The list toolbar's 32pt form, on `--btn`.
  var isTool = false
  /// Takes no more than the width offered, cutting a long choice short.
  var isCut = false

  var current: String { options.first { $0.value == selection }?.label ?? "" }

  var body: some View {
    DropdownMenu {
      ForEach(options.indices, id: \.self) { i in
        MenuCheckRow(options[i].label, isOn: options[i].value == selection) { selection = options[i].value }
      }
    } label: {
      SelectFace(text: current, isTool: isTool)
    }
    .buttonStyle(.plain)
    .fixedSize(horizontal: !isCut, vertical: true)
    .help(isCut ? current : label)
    .accessibilityLabel(label)
  }
}

/// A select's closed face: its value, then the chevron 11pt from the right.
struct SelectFace: View {
  let text: String
  var isTool = false
  @State var isHovered = false

  var body: some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rControl)
    HStack(spacing: Scale.sp8) {
      Text(text).lineLimit(1)
      Image(web: .down, size: Scale.iconXs).foregroundStyle(Palette.secondary)
    }
    .font(.system(size: Scale.fsSmall))
    .foregroundStyle(Palette.cardBody)
    .padding(.leading, Scale.sp10)
    .padding(.trailing, Scale.sp10 + 1)
    .frame(height: isTool ? Scale.hCtlLg : 30)
    .background(shape.fill(isTool ? Token.btn : Token.field).shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
    .overlay(shape.strokeBorder(isHovered ? Token.ringCardStrong : Token.ringCard, lineWidth: Scale.strokeHair))
    .contentShape(shape)
    .onHover { isHovered = $0 }
  }
}

/// A button's tone: plain, the accent for the page's main action, or red words for one that
/// removes something.
enum PillTone { case plain, accent, danger }

extension View {
  /// The design's pill button (`.set-pbtn`): 32pt, or 28pt when small.
  func pillButton(_ tone: PillTone = .plain, small: Bool = false) -> some View {
    buttonStyle(PillButtonStyle(tone: tone, isSmall: small))
  }

  /// The borderless 28pt action (`.set-ghost`), such as New token or Open.
  func ghostButton() -> some View { buttonStyle(GhostButtonStyle()) }
}

struct PillButtonStyle: ButtonStyle {
  let tone: PillTone
  let isSmall: Bool
  func makeBody(configuration: Configuration) -> some View { PillButtonBody(configuration: configuration, tone: tone, isSmall: isSmall) }
}

struct PillButtonBody: View {
  let configuration: ButtonStyleConfiguration
  let tone: PillTone
  let isSmall: Bool
  @Environment(\.isEnabled) var isEnabled
  @State var isHovered = false

  var body: some View {
    let lit = isEnabled && (isHovered || configuration.isPressed)
    let height = isSmall ? Scale.hCtl : Scale.hCtlLg
    // One under half the height: a radius of exactly half leaves slivers at the ends.
    let shape = RoundedRectangle(cornerRadius: height / 2 - 1)
    // A disabled accent pill is a plain one faded: faded, its words on the accent can't be read.
    let isAccent = tone == .accent && isEnabled
    let ground = isAccent ? (lit ? Token.accentHover : Token.accent) : (lit ? Token.btnHover : Token.btn)
    let ink = isAccent ? Palette.onAccent : tone == .danger ? Color.bossDanger : Palette.cardBody
    HStack(spacing: Scale.sp6) { configuration.label }
      .font(.system(size: isSmall ? Scale.fsMini : Scale.fsSmall, weight: .medium))
      .foregroundStyle(ink)
      .lineLimit(1)
      .padding(.horizontal, Scale.sp12)
      .frame(height: height)
      .background(shape.fill(ground).shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
      .overlay(shape.strokeBorder(isAccent ? Color.clear : Token.ring, lineWidth: Scale.strokeHair))
      .contentShape(shape)
      .opacity(isEnabled ? 1 : 0.45)
      .onHover { isHovered = $0 }
      .fixedSize()
  }
}

struct GhostButtonStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View { GhostButtonBody(configuration: configuration) }
}

struct GhostButtonBody: View {
  let configuration: ButtonStyleConfiguration
  @Environment(\.isEnabled) var isEnabled
  @State var isHovered = false

  var body: some View {
    let lit = isEnabled && (isHovered || configuration.isPressed)
    HStack(spacing: Scale.sp6) { configuration.label }
      .font(.system(size: Scale.fsSmall, weight: .medium))
      .foregroundStyle(Palette.cardBody)
      .lineLimit(1)
      .padding(.horizontal, Scale.sp8)
      .frame(height: Scale.hCtl)
      .background(Capsule().fill(lit ? Token.btnHover : Color.clear))
      .contentShape(Capsule())
      .opacity(isEnabled ? 1 : 0.45)
      .onHover { isHovered = $0 }
      .fixedSize()
  }
}

/// An icon and words for a pill or ghost button, the icon at 14pt.
struct ButtonLabel: View {
  let title: String
  let icon: WebIconName

  var body: some View {
    Image(web: icon, size: Scale.iconMd)
    Text(title)
  }
}

/// A read-only value at a row's right (`.set-val`), for settings only the machine or an owner
/// changes.
struct SettingsValue: View {
  let text: String

  var body: some View {
    Text(text)
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.cardSecondary)
      .lineLimit(1)
      .textSelection(.enabled)
  }
}

/// A role on the accent's tint (`.set-rpill`), or muted for anyone but an owner.
struct RolePill: View {
  let text: String
  var isMuted = false

  var body: some View {
    Text(text)
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(isMuted ? Palette.cardBody : Token.accentTint)
      .padding(.horizontal, Scale.sp6)
      .padding(.vertical, Scale.sp2)
      .background(RoundedRectangle(cornerRadius: Scale.r2xs).fill(isMuted ? Token.btnHover : Palette.accentSoft))
      .fixedSize()
  }
}

/// A status word after a coloured dot (`.set-dot`): green on, yellow warn, red bad, grey off.
struct StatusDot: View {
  let text: String
  let intent: DisplayIntent

  var body: some View {
    HStack(spacing: Scale.sp6) {
      StatusMark(intent: intent)
      Text(text).foregroundStyle(Palette.cardSecondary)
    }
    .font(.system(size: Scale.fsMini, weight: .medium))
    .fixedSize()
  }
}

/// The dot alone, named by its label; with none, text beside it says the status.
struct StatusMark: View {
  let intent: DisplayIntent
  var label: String?

  var dot: Color {
    switch intent {
    case .success: Token.green
    case .warning: Token.yellow
    case .danger: Token.red
    case .info: Token.accent
    case .muted, .unspecified: Palette.tertiary
    }
  }

  var body: some View {
    Circle().fill(dot).frame(width: Scale.icon2xs, height: Scale.icon2xs)
      .accessibilityElement()
      .accessibilityLabel(label ?? "")
      .accessibilityHidden(label == nil)
      .help(label ?? "")
  }
}

/// Copy, then Copied for a moment (`CopyButton`): a small pill that puts the text on the
/// pasteboard.
struct CopyButton: View {
  let text: String
  var label = "Copy"
  @State var copied = false

  var body: some View {
    Button {
      NSPasteboard.general.clearContents()
      NSPasteboard.general.setString(text, forType: .string)
      copied = true
      Task {
        try? await Task.sleep(for: .seconds(1.5))
        copied = false
      }
    } label: {
      ButtonLabel(title: copied ? "Copied" : label, icon: copied ? .check : .copy)
    }
    .pillButton(small: true)
    .help("Copy \(text)")
  }
}

/// The ⋯ button that opens a row's menu (shared/ui/RoundButton), under it at its trailing edge.
struct RowMenuButton<Items: View>: View {
  let label: String
  @ViewBuilder let items: Items
  @State var isHovered = false

  var body: some View {
    DropdownMenu(edge: .trailing) { items } label: {
      Image(web: .more, size: Scale.iconLg)
        .foregroundStyle(isHovered ? Palette.body : Palette.secondary)
        .frame(width: Scale.hCtl, height: Scale.hCtl)
        .background(Circle().fill(isHovered ? Token.btnHover : Color.clear))
        .contentShape(Circle())
    }
    .buttonStyle(.plain)
    .fixedSize()
    .onHover { isHovered = $0 }
    .accessibilityLabel(label)
  }
}

// MARK: - Lists

/// The list toolbar (`SettingsTools`): search, then the filter, then the page's actions at the
/// right.
struct SettingsTools<Filter: View, Actions: View>: View {
  let placeholder: String
  @Binding var query: String
  @ViewBuilder let filter: Filter
  @ViewBuilder let actions: Actions

  var body: some View {
    HStack(spacing: Scale.sp8) {
      SettingsSearchField(placeholder: placeholder, text: $query)
      filter
      Spacer(minLength: 0)
      actions
    }
    .padding(.bottom, Scale.sp4)
  }
}

extension SettingsTools where Filter == EmptyView {
  init(placeholder: String, query: Binding<String>, @ViewBuilder actions: () -> Actions) {
    self.init(placeholder: placeholder, query: query, filter: { EmptyView() }, actions: actions)
  }
}

/// The toolbar's 300×32 search field, whose whole box takes the text cursor.
struct SettingsSearchField: View {
  let placeholder: String
  @Binding var text: String
  @FocusState var isFocused: Bool

  var body: some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rControl)
    HStack(spacing: Scale.sp6) {
      Image(web: .search, size: Scale.iconLg).foregroundStyle(Palette.secondary)
      TextField(placeholder, text: $text)
        .textFieldStyle(.plain)
        .font(.system(size: Scale.fsSmall, weight: .medium))
        .foregroundStyle(Palette.title)
        .focused($isFocused)
    }
    .padding(.horizontal, Scale.sp10)
    .frame(width: SettingsMetrics.searchWidth, height: Scale.hCtlLg)
    .background(shape.fill(Token.btn))
    .overlay(shape.strokeBorder(isFocused ? Token.focusRing : Token.chipSep, lineWidth: isFocused ? 1 : Scale.strokeHair))
    .contentShape(shape)
    .onTapGesture { isFocused = true }
  }
}

/// A list's filter (`SettingsListFilter`): a 32pt select naming the current choice ("All
/// repositories", or the one picked).
struct SettingsListFilter: View {
  let allLabel: String
  let options: [String]
  @Binding var selection: String?

  var body: some View {
    let all: [(value: String?, label: String)] = [(nil, allLabel)]
    SettingsSelect(label: "Filter", selection: $selection, options: all + options.map { (Optional($0), $0) }, isTool: true)
  }
}

/// The note a list shows in place of its table (`.set-list-empty`).
struct SettingsListEmpty: View {
  let text: String
  /// Reads the list again; set only where it could not be read.
  var retry: (() async -> Void)?

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Text(text)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.secondary)
        .fixedSize(horizontal: false, vertical: true)
      if let retry { Button("Try again") { Task { await retry() } }.pillButton(small: true) }
    }
    .frame(minHeight: SettingsMetrics.emptyRowHeight, alignment: .leading)
  }
}

/// Why a polled list shows no rows: it is still being read, it could not be read, or it has none.
/// Only the last says so.
struct EmptyListNote: Equatable {
  let text: String
  let isUnread: Bool

  init(_ none: String, isLoading: Bool, error: (any Error)?) {
    text = error?.localizedDescription ?? (isLoading ? "Loading…" : none)
    isUnread = error != nil
  }
}

extension SharedReader {
  func emptyNote(_ none: String) -> EmptyListNote { EmptyListNote(none, isLoading: isLoading, error: loadError) }
}

extension SettingsListEmpty {
  init(_ note: EmptyListNote, model: AppModel) {
    self.init(text: note.text, retry: note.isUnread ? { model.router.readAgain() } : nil)
  }
}

/// A table column: its heading and its share of the width the fixed columns leave.
struct SettingsColumn: Hashable {
  let title: String
  var weight: CGFloat = 1
  /// A fixed width, as the trailing ⋯ column has.
  var width: CGFloat?
}

/// One band of a table: a labelled, counted group of rows.
struct SettingsBand<Row: Identifiable> {
  let label: String
  let rows: [Row]
}

/// Lays a row's cells, one subview per column, across the columns' widths, each cell 16pt
/// short of the next column.
struct SettingsColumnsLayout: Layout {
  let columns: [SettingsColumn]
  static let gap: CGFloat = 16

  func widths(_ total: CGFloat) -> [CGFloat] {
    let fixed = columns.compactMap(\.width).reduce(0, +)
    let weights = columns.filter { $0.width == nil }.map(\.weight).reduce(0, +)
    let share = max(total - fixed, 0) / max(weights, 1)
    return columns.map { $0.width ?? share * $0.weight }
  }

  func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
    let total = proposal.width ?? 600
    let ws = widths(total)
    let height = zip(subviews, ws).map { s, w in s.sizeThatFits(ProposedViewSize(width: max(w - Self.gap, 0), height: nil)).height }.max() ?? 0
    return CGSize(width: total, height: height)
  }

  func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
    var x = bounds.minX
    for (s, w) in zip(subviews, widths(bounds.width)) {
      let cell = max(w - Self.gap, 0)
      s.place(at: CGPoint(x: x, y: bounds.midY), anchor: .leading, proposal: ProposedViewSize(width: cell, height: nil))
      x += w
    }
  }
}

/// A banded table (`SettingsTable`): its headings, then each band that has rows opening on its
/// label and count. The table runs to the panel's edges, its words in line with the toolbar's.
/// `cells` gives one view per column, an empty one for a column a row leaves blank.
struct SettingsTable<Row: Identifiable, Cells: View>: View {
  let columns: [SettingsColumn]
  let bands: [SettingsBand<Row>]
  /// What pressing a row does: opens it.
  var open: ((Row) -> Void)?
  @ViewBuilder let cells: (Row) -> Cells

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      SettingsColumnsLayout(columns: columns) {
        ForEach(columns, id: \.self) { c in
          Text(c.title).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).lineLimit(1)
        }
      }
      .padding(.leading, SettingsMetrics.tableLead)
      .padding(.trailing, SettingsMetrics.tableInset + Scale.sp16)
      .frame(height: Scale.hCtlLg)
      ForEach(bands.filter { !$0.rows.isEmpty }, id: \.label) { band in
        SettingsBandRow(label: band.label, count: band.rows.count)
        ForEach(band.rows) { row in
          SettingsTableRow(open: open.map { f in { f(row) } }) {
            SettingsColumnsLayout(columns: columns) { cells(row) }
          }
        }
      }
    }
    .padding(.horizontal, -SettingsMetrics.listInset)
  }
}

/// A band's row: its label and count on `--bg-2`, 8pt in from the panel's edges.
struct SettingsBandRow: View {
  let label: String
  let count: Int

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Text(label).foregroundStyle(Palette.secondary)
      Text("\(count)").foregroundStyle(Palette.tertiary)
    }
    .font(.system(size: Scale.fsMini, weight: .medium))
    .padding(.leading, SettingsMetrics.tableLead - SettingsMetrics.tableInset)
    .frame(maxWidth: .infinity, minHeight: Scale.hCtlLg, alignment: .leading)
    .background(RoundedRectangle(cornerSize: CGSize(width: Scale.r2xl, height: Scale.rMd)).fill(Token.bg2))
    .padding(.horizontal, SettingsMetrics.tableInset)
  }
}

/// A table row (`.set-trow`): 50pt, filling on hover inset 8pt from the panel's edges; pressing
/// it opens it.
struct SettingsTableRow<Content: View>: View {
  var open: (() -> Void)?
  @ViewBuilder let content: Content
  @State var isHovered = false

  var body: some View {
    content
      .padding(.leading, SettingsMetrics.tableLead - SettingsMetrics.tableInset)
      .padding(.trailing, Scale.sp16)
      .frame(maxWidth: .infinity, minHeight: SettingsMetrics.tableRowHeight, alignment: .leading)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(isHovered ? Token.bg4 : Color.clear))
      .contentShape(Rectangle())
      .onTapGesture { open?() }
      .onHover { isHovered = $0 }
      .padding(.horizontal, SettingsMetrics.tableInset)
  }
}

/// A table's first cell (`SettingsNameCell`): a 24pt avatar holding a letter or an icon, the
/// name, and a line under it.
struct SettingsNameCell: View {
  enum Avatar {
    case letter(String)
    case icon(WebIconName)
  }

  var avatar: Avatar?
  let title: String
  var sub: String?

  var body: some View {
    HStack(spacing: Scale.sp10) {
      if let avatar {
        Group {
          switch avatar {
          case .letter(let l): Text(l.prefix(1).uppercased()).font(.system(size: Scale.fsMicro, weight: .semibold))
          case .icon(let i): Image(web: i, size: Scale.iconLg)
          }
        }
        .foregroundStyle(Palette.body)
        .frame(width: Scale.hCtlSm, height: Scale.hCtlSm)
        .background(Circle().fill(Token.btnHover))
      }
      VStack(alignment: .leading, spacing: 0) {
        Text(title).font(.system(size: Scale.fsSmall, weight: .medium)).foregroundStyle(Palette.body)
        if let sub, !sub.isEmpty {
          Text(sub).font(.system(size: Scale.fsMini, weight: .medium)).foregroundStyle(Palette.secondary)
        }
      }
      .lineLimit(1)
    }
  }
}

/// A plain table cell: 12pt words in `--text-3`, on one line.
struct SettingsCell: View {
  let text: String
  var isMono = false

  var body: some View {
    Text(text)
      .font(isMono ? .system(size: Scale.fsMini, design: .monospaced) : .system(size: Scale.fsMini))
      .foregroundStyle(Palette.secondary)
      .lineLimit(1)
  }
}

/// A settings list's dates, as the web writes them: "Dec 1" this year, "Dec 1, 2025" before.
enum SettingsDate {
  static func monthDay(_ date: Date, now: Date, calendar: Calendar = .current) -> String {
    let months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
    let c = calendar.dateComponents([.year, .month, .day], from: date)
    let day = "\(months[(c.month ?? 1) - 1]) \(c.day ?? 1)"
    return c.year == calendar.component(.year, from: now) ? day : "\(day), \(c.year ?? 0)"
  }
}
