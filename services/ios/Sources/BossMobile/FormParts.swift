import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

// The parts every form, list and sheet is made of. A screen takes its rows, notes, pickers and
// buttons from here, so the same thing looks and behaves the same wherever it shows.

// MARK: - Pages and sheets

/// A settings page: a form on the web's ground under its title.
struct SettingsForm<Content: View>: View {
  let title: String
  var lede: String?
  @ViewBuilder let content: Content

  init(_ title: String, lede: String? = nil, @ViewBuilder content: () -> Content) {
    self.title = title
    self.lede = lede
    self.content = content()
  }

  var body: some View {
    TokenForm {
      if let lede, !lede.isEmpty {
        Section { FootNote(lede).listRowBackground(Color.clear).listRowInsets(EdgeInsets(top: 0, leading: Scale.sp16, bottom: 0, trailing: Scale.sp16)) }
          .listSectionSpacing(Scale.sp12)
      }
      content
    }
    .navigationTitle(title)
    .toolbarTitleDisplayMode(.inline)
  }
}

/// The form under every settings page and sheet: rows of one size on the web's card, on its ground.
struct TokenForm<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    Form { Group { content }.listRowBackground(Palette.card) }
      .font(Face.body)
      .contentMargins(.top, Scale.sp8, for: .scrollContent)
      .tokenForm()
  }
}

/// A sheet's frame: its title and close button on glass over the web's ground, with the app's toast
/// over it, since the one under the sheet is out of sight.
struct SheetFrame<Content: View>: View {
  let title: String
  var subtitle = ""
  /// Whether closing would lose something typed, so it asks first. Nil on a sheet that never asks,
  /// which may have its own rule for closing.
  var isUnsaved: Bool?
  @ViewBuilder let content: Content
  @State private var isAsking = false
  @Environment(\.dismiss) private var dismiss
  @Environment(AppModel.self) private var model: AppModel?

  var body: some View {
    NavigationStack {
      content
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Palette.content.ignoresSafeArea())
        .navigationTitle(title)
        .navigationSubtitle(subtitle)
        .toolbarTitleDisplayMode(.inline)
        .toolbar {
          ToolbarItem(placement: .cancellationAction) {
            CloseButton { if isUnsaved == true { isAsking = true } else { dismiss() } }
              .discardDialog(isAsking: $isAsking, title: "Discard what you typed?") { dismiss() }
          }
        }
        .asksBeforeClosing(isUnsaved, isAsking: $isAsking)
    }
    .tint(Token.accent)
    .overlay(alignment: .top) { if let model { BannerHost(model: model, isRoot: false) } }
  }
}

/// A sheet's close button in the web's icon.
struct CloseButton: View {
  let action: () -> Void
  var body: some View {
    Button(action: action) { Image(web: .x, size: Scale.fs18) }.accessibilityLabel("Close")
  }
}

// MARK: - Bar buttons

/// The one action of a form or sheet, filled, at the right of its bar. While it runs it turns.
struct SaveButton: ToolbarContent {
  var title = "Save"
  /// False hides it, on a page where there is nothing to save yet.
  var isShown = true
  var isOff = false
  var isBusy = false
  let action: () -> Void

  var body: some ToolbarContent {
    ToolbarItem(placement: .confirmationAction) {
      if isShown || isBusy {
        Button(action: action) {
          Text(title).opacity(isBusy ? 0 : 1).overlay { if isBusy { Spinner(size: Scale.fs18, color: Token.onAccent) } }
        }
        .buttonStyle(.glassProminent)
        .tint(Token.accent)
        .disabled(isOff || isBusy)
        .accessibilityLabel(isBusy ? "\(title), working" : title)
      }
    }
  }
}

/// The + of a page whose list takes new entries.
struct AddButton: ToolbarContent {
  let label: String
  var isOff = false
  let action: () -> Void

  var body: some ToolbarContent {
    ToolbarItem(placement: .primaryAction) {
      Button(action: action) { Image(web: .plus, size: Scale.iconXl) }.disabled(isOff).accessibilityLabel(label)
    }
  }
}

/// ☰, which opens the sidebar.
struct SidebarButton: ToolbarContent {
  let model: AppModel

  var body: some ToolbarContent {
    ToolbarItem(placement: .topBarLeading) {
      Button { model.isSidebarPopoverShown = true } label: { Image(web: .menu, size: Scale.iconXl) }.accessibilityLabel("Show sidebar")
    }
  }
}

/// ⋯ on a row, at a size a thumb finds.
struct MoreMenu<Items: View>: View {
  let label: String
  @ViewBuilder let items: Items

  init(_ label: String, @ViewBuilder items: () -> Items) {
    self.label = label
    self.items = items()
  }

  var body: some View {
    Menu { items } label: {
      Image(web: .more, size: Scale.iconXl).foregroundStyle(Palette.secondary).frame(width: 36, height: Phone.target).contentShape(Rectangle())
    }
    .plainMenu()
    .accessibilityLabel(label)
  }
}

// MARK: - Rows

/// The quiet title over a card, on a form and on the details alike.
struct CardTitle: View {
  let title: String
  init(_ title: String) { self.title = title }

  var body: some View {
    Text(title).font(Face.smallMedium).foregroundStyle(Palette.secondary).textCase(nil).accessibilityAddTraits(.isHeader)
  }
}

extension Section where Parent == CardTitle?, Content: View, Footer == EmptyView {
  /// A card under its title, or under nothing where there is none.
  init(titled title: String, @ViewBuilder content: () -> Content) {
    self.init(content: content) { title.isEmpty ? nil : CardTitle(title) }
  }
}

/// The words under a group, as quiet as the ones that open a page.
struct FootNote: View {
  let words: String
  init(_ words: String) { self.words = words }
  var body: some View { Text(words).font(Face.small).foregroundStyle(Palette.secondary) }
}

/// Two things at either end of a line, or one over the other at the largest text sizes, where side
/// by side would cut both down to a few letters.
struct Across<Leading: View, Trailing: View>: View {
  let gap: CGFloat
  @ViewBuilder let leading: Leading
  @ViewBuilder let trailing: Trailing
  @Environment(\.dynamicTypeSize) private var size

  var body: some View {
    if size.isAccessibilitySize {
      VStack(alignment: .leading, spacing: Scale.sp6) {
        leading
        trailing
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.vertical, Scale.sp6)
    } else {
      HStack(spacing: 0) {
        leading
        Spacer(minLength: gap)
        trailing
      }
    }
  }
}

/// A row: what it is over a quiet description, then its control.
struct SetRow<Control: View>: View {
  let title: String
  var detail: String?
  @ViewBuilder let control: Control

  init(_ title: String, _ detail: String? = nil, @ViewBuilder control: () -> Control) {
    self.title = title
    self.detail = detail
    self.control = control()
  }

  var body: some View {
    Across(gap: Scale.sp32) {
      RowWords(title: title, detail: detail)
    } trailing: {
      HStack(spacing: Scale.sp12) { control }
    }
  }
}

struct RowWords: View {
  let title: String
  var detail: String?

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Text(title).foregroundStyle(Palette.title)
      if let detail, !detail.isEmpty { Text(detail).font(Face.mini).foregroundStyle(Palette.secondary) }
    }
    .padding(.vertical, Scale.sp3)
  }
}

struct SetToggle: View {
  let title: String
  var detail: String?
  @Binding var isOn: Bool

  init(_ title: String, _ detail: String? = nil, isOn: Binding<Bool>) {
    self.title = title
    self.detail = detail
    _isOn = isOn
  }

  var body: some View { Toggle(isOn: $isOn) { RowWords(title: title, detail: detail) }.tint(Token.accent) }
}

struct SetValue: View {
  let text: String
  var body: some View { Text(text).foregroundStyle(Palette.secondary).multilineTextAlignment(.trailing).textSelection(.enabled) }
}

/// A row that picks one of a few values from a menu. The whole row opens it, and its value is the
/// size of every other row's.
struct SetPicker<Value: Hashable>: View {
  let title: String
  var detail: String?
  @Binding var selection: Value
  let options: [(value: Value, label: String)]
  @Environment(\.isEnabled) private var isEnabled

  init(_ title: String, _ detail: String? = nil, selection: Binding<Value>, options: [(value: Value, label: String)]) {
    self.title = title
    self.detail = detail
    _selection = selection
    self.options = options
  }

  var shown: String { options.first { $0.value == selection }?.label ?? "" }

  var body: some View {
    Menu {
      Picker(title, selection: $selection) { ForEach(options, id: \.value) { Text($0.label).tag($0.value) } }.pickerStyle(.inline).labelsHidden()
    } label: {
      SetRow(title, detail) {
        HStack(spacing: Scale.sp4) {
          Text(shown).lineLimit(1).truncationMode(.middle)
          Image(systemName: "chevron.up.chevron.down").font(Face.micro.weight(.semibold)).foregroundStyle(Palette.tertiary)
        }
        .foregroundStyle(Palette.secondary)
      }
      .frame(minHeight: Scale.sp28)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .opacity(isEnabled ? 1 : 0.5)
    .sensoryFeedback(.selection, trigger: selection)
    .accessibilityLabel(title)
    .accessibilityValue(shown)
  }
}

/// A row's text field under its name, with a line on what it takes.
struct FieldRow: View {
  let title: String
  var detail: String?
  @Binding var text: String
  var isMono = false
  var isSecret = false
  /// Sentences, which the keyboard may correct and capitalize; a name or a path it may not.
  var isProse = false
  var prompt = ""

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp4) {
      Text(title).font(Face.mini).foregroundStyle(Palette.secondary)
      Group {
        if isSecret {
          SecureField(title, text: $text, prompt: Text(prompt).foregroundStyle(Palette.tertiary))
        } else {
          TextField(title, text: $text, prompt: Text(verbatim: prompt).foregroundStyle(Palette.tertiary), axis: .vertical)
        }
      }
      .font(isMono ? Face.mono : Face.body)
      .foregroundStyle(Palette.title)
      .autocorrectionDisabled(!isProse)
      .textInputAutocapitalization(isProse ? .sentences : .never)
      .accessibilityLabel(title)
      if let detail { Text(detail).font(Face.mini).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true) }
    }
    .padding(.vertical, Scale.sp3)
  }
}

/// A row led by one of the web's icons.
struct IconRow: View {
  let icon: WebIconName
  let title: String
  var detail: String?

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Image(web: icon, size: Scale.fs18).foregroundStyle(Palette.secondary).frame(width: Scale.sp24)
      RowWords(title: title, detail: detail)
    }
  }
}

/// A row that does something: blue, or red for what cannot be taken back.
struct RowButton: View {
  let title: String
  var isDanger = false
  let action: () -> Void
  @Environment(\.isEnabled) private var isEnabled

  init(_ title: String, isDanger: Bool = false, action: @escaping () -> Void) {
    self.title = title
    self.isDanger = isDanger
    self.action = action
  }

  var body: some View {
    Button(action: action) { Text(title).frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle()) }
      .foregroundStyle(isDanger ? Token.red : Token.link)
      .opacity(isEnabled ? 1 : 0.5)
  }
}

/// A coloured dot and its word.
struct StatusDot: View {
  let text: String
  let intent: DisplayIntent

  var color: Color {
    switch intent {
    case .success: Token.green
    case .warning: Token.orange
    case .danger: Token.red
    case .info: Token.accentTint
    case .muted, .unspecified: Palette.tertiary
    }
  }

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Circle().fill(color).frame(width: Scale.sp8, height: Scale.sp8)
      if !text.isEmpty { Text(text).font(Face.small).foregroundStyle(Palette.secondary) }
    }
    .fixedSize()
  }
}

// MARK: - Swipes

/// A swiped row's way to turn something off for a while, or on again.
struct TurnButton: View {
  let isOn: Bool
  var on = "Turn on"
  var off = "Turn off"
  let turn: (Bool) -> Void

  var body: some View {
    Button { turn(!isOn) } label: {
      // The web's icons have none for a pause.
      if isOn { Label(off, systemImage: "pause") } else { Label(menu: on, .play) }
    }
    .tint(isOn ? Token.orange : Token.green)
  }
}

extension View {
  /// The question before a swiped row is deleted for good.
  func asksToDelete<Item>(
    _ item: Binding<Item?>, name: @escaping (Item) -> String, says: @escaping (Item) -> String, delete: @escaping (Item) -> Void
  ) -> some View {
    confirmationDialog(
      "Delete “\(item.wrappedValue.map(name) ?? "")”?",
      isPresented: Binding(get: { item.wrappedValue != nil }, set: { if !$0 { item.wrappedValue = nil } }), titleVisibility: .visible,
      presenting: item.wrappedValue
    ) { i in
      Button("Delete", role: .destructive) { delete(i) }
    } message: { Text(says($0)) }
  }
}

// MARK: - Notes

/// A line where a list has nothing.
struct ListNote: View {
  let text: String
  var body: some View { if !text.isEmpty { Text(text).font(Face.small).foregroundStyle(Palette.secondary) } }
}

/// A list or page on its way.
struct LoadingNote: View {
  let text: String
  init(_ text: String = "Loading…") { self.text = text }

  var body: some View {
    HStack(spacing: Scale.sp8) {
      Spinner(size: Scale.iconLg)
      Text(text)
    }
    .font(Face.small)
    .foregroundStyle(Palette.secondary)
    .accessibilityElement(children: .combine)
  }
}

/// What went wrong, on the row or under the field it stopped.
struct ErrorNote: View {
  let text: String
  /// Reads again, where the trouble is something that could not be read.
  let retry: (() -> Void)?
  init(_ text: String, retry: (() -> Void)? = nil) { (self.text, self.retry) = (text, retry) }

  var body: some View {
    if let retry {
      VStack(alignment: .leading, spacing: 0) {
        words
        Button("Try again", action: retry)
          .buttonStyle(.borderless)
          .font(Face.smallMedium)
          .foregroundStyle(Token.link)
          .frame(minHeight: Phone.target)
      }
    } else {
      words
    }
  }

  var words: some View {
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp6) {
      Image(web: .info, size: Scale.iconMd).alignmentGuide(.firstTextBaseline) { $0.height - Scale.sp2 }
      Text(text).fixedSize(horizontal: false, vertical: true)
    }
    .font(Face.small)
    .foregroundStyle(Token.red)
    .accessibilityElement(children: .combine)
  }
}

/// A list that is loading, could not be read or is empty; nothing once it has rows.
struct ListState: View {
  let error: String?
  /// nil until the list has been read.
  let count: Int?
  let loading: String
  let empty: String
  var retry: (() async -> Void)?

  var body: some View {
    if let error { ErrorNote(error, retry: retry.map { read in { Task { await read() } } }) } else if let count { if count == 0 { ListNote(text: empty) } } else { LoadingNote(loading) }
  }
}

/// Why a list that keeps itself up to date shows no rows: it could not be read, it is on its way, or
/// there are none. `none` also covers rows a search has hidden.
struct NoRows<Rows: Collection & Sendable>: View {
  let rows: SharedReader<Rows>
  let none: String
  let model: AppModel
  init(_ rows: SharedReader<Rows>, _ none: String, model: AppModel) { (self.rows, self.none, self.model) = (rows, none, model) }

  var body: some View {
    switch NoRowsReason(isEmpty: rows.wrappedValue.isEmpty, isLoading: rows.isLoading, error: rows.loadError) {
    case .unread(let why): ErrorNote(why) { model.router.readAgain() }
    case .loading: LoadingNote()
    case .none: ListNote(text: none)
    }
  }
}

enum NoRowsReason: Equatable {
  case unread(String), loading, none

  /// `isEmpty` is whether nothing was read, not whether a search has hidden it all.
  init(isEmpty: Bool, isLoading: Bool, error: (any Error)?) {
    self = if !isEmpty { .none } else if let error { .unread(error.localizedDescription) } else if isLoading { .loading } else { .none }
  }
}

/// A whole page on its way.
struct PageLoading: View {
  var body: some View {
    Spinner(size: Scale.sp24).frame(maxWidth: .infinity, maxHeight: .infinity).background(Palette.content.ignoresSafeArea())
      .accessibilityElement().accessibilityLabel("Loading")
  }
}

/// One bar of a page's shape, drawn while the page is on its way.
struct SkeletonBar: View {
  let width: CGFloat
  let height: CGFloat
  var body: some View { RoundedRectangle(cornerRadius: Scale.rSm).fill(Palette.skeleton).frame(width: width, height: height) }
}

private struct Pulsing: ViewModifier {
  let label: String
  @State private var isDim = false
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  func body(content: Content) -> some View {
    content
      .opacity(isDim ? 0.5 : 1)
      .animation(reduceMotion ? nil : .easeInOut(duration: 0.8).repeatForever(), value: isDim)
      .onAppear { isDim = !reduceMotion }
      .accessibilityElement(children: .ignore)
      .accessibilityLabel(label)
  }
}

extension View {
  /// Breathes while it stands in for a page, and says to VoiceOver what is loading.
  func pulsing(_ label: String) -> some View { modifier(Pulsing(label: label)) }
}

// MARK: - Writing

@MainActor enum Keyboard {
  /// Puts the keyboard away, whichever field holds it. Every send does this, so the chat is in view.
  static func close() {
    UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
  }
}

extension View {
  /// A button over the keyboard that puts it away, for the page around a field of several lines,
  /// where Return starts a new one. What the page pins to its foot moves up to make room.
  func closesKeyboard() -> some View { modifier(KeyboardCloser()) }
}

/// Not the keyboard's own toolbar: a bar pinned to the foot of a page only makes room for that once
/// something is typed, and until then the button covers Send.
private struct KeyboardCloser: ViewModifier {
  @State private var isUp = false

  func body(content: Content) -> some View {
    content
      .safeAreaInset(edge: .bottom, alignment: .trailing, spacing: 0) {
        if isUp {
          Button { Keyboard.close() } label: {
            Image(systemName: "keyboard.chevron.compact.down").font(Face.body).foregroundStyle(Palette.title).frame(width: 40, height: 36)
              .glassEffect(.regular.interactive(), in: Capsule())
              .reach(4, 4)
          }
          .buttonStyle(.plain)
          .accessibilityLabel("Close keyboard")
          .padding(.trailing, Phone.gutter)
          .padding(.bottom, Scale.sp6)
          .transition(.opacity)
        }
      }
      .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillChangeFrameNotification)) { note in
        // A keyboard on Bluetooth leaves only a strip on the screen, or nothing.
        let frame = note.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect ?? .zero
        withAnimation(.snappy(duration: 0.25)) { isUp = Phone.screenHeight - frame.minY > 150 }
      }
  }
}

/// The box a message to an agent is written in, on every sheet that sends one.
struct MessageField: View {
  let title: String
  var prompt = ""
  @Binding var text: String
  var focus: FocusState<Bool>.Binding

  var body: some View {
    TextField(title, text: $text, prompt: Text(verbatim: prompt).foregroundStyle(Palette.tertiary), axis: .vertical)
      .font(.body)
      .foregroundStyle(Palette.title)
      .lineLimit(4...14)
      .focused(focus)
      .padding(Scale.sp16)
      .frame(maxWidth: .infinity, minHeight: 120, alignment: .topLeading)
      .card()
      .contentShape(Rectangle())
      .onTapGesture { focus.wrappedValue = true }
      .accessibilityLabel(title)
  }
}

/// × beside something that can be taken off: a file, a quote, a filter, a notice.
struct RemoveButton: View {
  let label: String
  let action: () -> Void

  var body: some View {
    Button(action: action) { Image(web: .x, size: Scale.iconSm).frame(width: 32, height: 32).reach(6, 6) }
      .buttonStyle(.plain)
      .foregroundStyle(Palette.secondary)
      .accessibilityLabel(label)
  }
}

// MARK: - Code and secrets

extension View {
  /// Verbatim text on the web's code ground.
  func codeBox(_ radius: CGFloat = Scale.rXl) -> some View {
    background(RoundedRectangle(cornerRadius: radius, style: .continuous).fill(Token.codeBg))
  }

  /// Words quoted from elsewhere, behind Linear's bar.
  func quoteBar() -> some View {
    padding(.leading, Scale.sp12).overlay(alignment: .leading) { Capsule().fill(Token.quoteBar).frame(width: Scale.sp3) }
  }
}

/// A secret shown once, with Copy and Done.
struct SecretRow: View {
  let title: String
  let detail: String
  let value: String
  let model: AppModel
  let done: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      RowWords(title: title, detail: detail)
      Text(value).font(Face.monoMini).textSelection(.enabled).privacySensitive()
        .padding(Scale.sp12).frame(maxWidth: .infinity, alignment: .leading)
        .codeBox()
      HStack(spacing: Scale.sp8) {
        CopyButton { model.copy(value) } label: { Text($0 ? "Copied" : "Copy") }.buttonStyle(.pillPrimary)
        Button("Done", action: done).buttonStyle(.pill)
      }
    }
    .padding(.vertical, Scale.sp4)
  }
}

/// A page with no native screen: it opens on the web, signed in as the same account.
struct WebPage: View {
  let title: String
  let path: String
  let model: AppModel

  var body: some View {
    EmptyNote(title: title, message: "This page opens in your browser.", icon: .globe) {
      Button("Open in browser") { model.openExternal(model.webURL(path)) }.buttonStyle(.pillPrimary)
    }
    .background(Palette.content.ignoresSafeArea())
    .navigationTitle(title)
    .toolbarTitleDisplayMode(.inline)
  }
}

// MARK: - Words

enum Day {
  /// "Dec 1" this year, "Dec 1, 2025" before.
  static func short(_ d: Date) -> String {
    let isThisYear = Calendar.current.isDate(d, equalTo: Date(), toGranularity: .year)
    return d.formatted(isThisYear ? .dateTime.month(.abbreviated).day() : .dateTime.month(.abbreviated).day().year())
  }
}

extension AppModel {
  /// Runs a settings write, then says so, or says why it failed.
  func write(_ done: String? = nil, _ body: @escaping @MainActor (any BossBackend) async throws -> Void) {
    Task {
      do {
        try await body(router.current)
        if let done { banner = Banner(text: done, isError: false) }
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    }
  }
}
