import BossApp
import BossCore
import SwiftUI

// The phone's shared parts. Content sits on the web's tokens; only the chrome that floats over it,
// bars, tabs and round buttons, is Liquid Glass.

/// The web's type steps as the system's text styles, so every screen follows Dynamic Type.
enum Face {
  /// `--fs-regular` 15.
  static let body = Font.subheadline
  static let bodyMedium = Font.subheadline.weight(.medium)
  static let heading = Font.headline
  /// `--fs-small` 13.
  static let small = Font.footnote
  static let smallMedium = Font.footnote.weight(.medium)
  /// `--fs-mini` 12.
  static let mini = Font.caption
  static let miniMedium = Font.caption.weight(.medium)
  static let micro = Font.caption2
  static let mono = Font.system(.footnote, design: .monospaced)
  static let monoMini = Font.system(.caption, design: .monospaced)
}

/// The phone's own measures; everything else is `Scale`'s.
enum Phone {
  /// What a card over the reply box can take a share of, from the iPhone SE to the largest.
  @MainActor static var screenHeight: CGFloat {
    UIApplication.shared.connectedScenes.compactMap { ($0 as? UIWindowScene)?.screen.bounds.height }.first ?? 852
  }
  /// Text starts here from either edge.
  static let gutter: CGFloat = 16
  /// The corner of a card holding text, concentric with the glass bars over it.
  static let card: CGFloat = 20
  /// Apple's smallest comfortable target.
  static let target: CGFloat = 44
  static let drawer: CGFloat = 300
}

/// An icon that turns while something works. Still under Reduce Motion. The turn is a Core Animation
/// on the icon's own layer, as the Mac app's is: redrawing it from SwiftUI kept the phone busy with
/// the list at rest, and a repeating SwiftUI animation also swept up any move of the row around it.
struct Spinner: UIViewRepresentable {
  var name = WebIconName.spin
  var size: CGFloat = Scale.iconSm
  var color = Palette.secondary

  func makeUIView(context: Context) -> Icon { Icon() }

  func updateUIView(_ icon: Icon, context: Context) {
    icon.image = WebIconImage.image(name, size: size).withRenderingMode(.alwaysTemplate)
    icon.tintColor = UIColor(cgColor: color.resolve(in: context.environment).cgColor)
    icon.turns = !context.environment.accessibilityReduceMotion
  }

  func sizeThatFits(_ proposal: ProposedViewSize, uiView: Icon, context: Context) -> CGSize? { CGSize(width: size, height: size) }

  final class Icon: UIImageView {
    static let turnKey = "turn"
    var turns = false {
      didSet { if turns != oldValue { updateTurn() } }
    }

    init() {
      super.init(frame: .zero)
      contentMode = .center
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    /// A layer leaving its window drops its animations, so a return starts the turn again.
    override func didMoveToWindow() {
      super.didMoveToWindow()
      updateTurn()
    }

    func updateTurn() {
      guard turns, window != nil else { return layer.removeAnimation(forKey: Self.turnKey) }
      guard layer.animation(forKey: Self.turnKey) == nil else { return }
      let turn = CABasicAnimation(keyPath: "transform.rotation.z")
      turn.fromValue = 0
      turn.toValue = 2 * Double.pi
      turn.duration = 1.1
      turn.repeatCount = .infinity
      // Kept while the app is in the background, which otherwise drops it for good.
      turn.isRemovedOnCompletion = false
      layer.add(turn, forKey: Self.turnKey)
    }
  }
}

/// The web's status pill: its glyph or spinner, then its label, on its intent's tint.
struct StatusPill: View {
  let text: String
  let intent: DisplayIntent
  var spinner = false

  init(text: String, intent: DisplayIntent, spinner: Bool = false) {
    self.text = text
    self.intent = intent
    self.spinner = spinner
  }

  init(_ status: SessionStatus) { self.init(text: status.text, intent: status.intent, spinner: status.spinner) }

  var ink: Color {
    switch intent {
    case .success: Token.pOk
    case .warning: Token.pWarn
    case .danger: Token.pBad
    case .info: Token.link
    case .muted, .unspecified: Palette.secondary
    }
  }

  /// The label with its leading mark: a cross in any of its forms reads as ×.
  var words: String {
    var label = text
    var mark = ""
    if let first = text.first, "?xX✓⨯×✕✗".contains(first), text.dropFirst().first == " " {
      mark = ("xX⨯✕✗".contains(first) ? "×" : String(first)) + " "
      label = String(text.dropFirst(2))
    }
    return mark + label.prefix(1).uppercased() + label.dropFirst()
  }

  var body: some View {
    if !text.isEmpty {
      HStack(spacing: Scale.sp4) {
        if spinner { Spinner(size: Scale.iconXs, color: ink) }
        Text(words).font(Face.micro.weight(.semibold)).lineLimit(1)
      }
      .foregroundStyle(ink)
      .padding(.horizontal, Scale.sp8)
      .padding(.vertical, Scale.sp3)
      .background(Capsule().fill(ink.opacity(0.13)))
      .fixedSize()
    }
  }
}

/// How many lines a pull request adds and takes away.
struct ChangeSize: View {
  let added: Int
  let deleted: Int

  var body: some View {
    Text("\(Text(verbatim: "+\(added.formatted())").foregroundStyle(Token.green)) \(Text(verbatim: "−\(deleted.formatted())").foregroundStyle(Token.red))")
      .monospacedDigit()
      .accessibilityLabel("\(added) lines added, \(deleted) deleted")
  }
}

/// One line of a list, for a session or a chat: its name, with its status and age at the right.
struct LineItem<Leading: View, Detail: View>: View {
  let title: String
  let pill: StatusPill
  let age: String
  @ViewBuilder var leading: Leading
  @ViewBuilder var detail: Detail

  var body: some View {
    Across(gap: Scale.sp10) {
      HStack(spacing: Scale.sp10) {
        leading
        VStack(alignment: .leading, spacing: Scale.sp2) {
          Text(title).font(Face.bodyMedium).foregroundStyle(Palette.title).lineLimit(2)
          detail
        }
        .multilineTextAlignment(.leading)
      }
    } trailing: {
      HStack(spacing: Scale.sp10) {
        pill
        if !age.isEmpty { Text(age).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary).fixedSize() }
      }
    }
    .lineItem()
    .accessibilityElement(children: .combine)
  }
}

extension View {
  /// The room a line of a list takes.
  func lineItem() -> some View {
    padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp6)
      .frame(minHeight: Phone.target + Scale.sp4)
      .contentShape(Rectangle())
  }
}

extension View {
  /// For a sideways strip of glass buttons, whose shadows it would cut off in a line along the page.
  /// It still ends at its sides.
  func keepsShadows() -> some View { scrollClipDisabled().mask { Rectangle().padding(.vertical, -Scale.sp48) } }
}

/// A round glass button holding one of the web's icons, with a count or a dot over its corner. On,
/// it takes the accent's tint; `isProminent` fills it, as Merge.
struct GlassIconButton: View {
  let icon: WebIconName
  let label: String
  var isOn = false
  var isProminent = false
  var badge: Int?
  var dot = false
  var dotColor: Color?
  let action: () -> Void
  @Environment(\.isEnabled) private var isEnabled

  var body: some View {
    Button(action: action) {
      Image(web: icon, size: Scale.fs18)
        .foregroundStyle(isFilled ? Token.onAccent : isOn ? Token.accentTint : Palette.body)
        .frame(width: Phone.target, height: Phone.target)
        .contentShape(Circle())
    }
    .buttonStyle(.plain)
    .glassEffect(glass, in: .circle)
    .opacity(isEnabled ? 1 : 0.5)
    .overlay(alignment: .topTrailing) { corner }
    .accessibilityLabel(label)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }

  /// Off, it is a plain one faded, as `PillButton`.
  var isFilled: Bool { isProminent && isEnabled }

  var glass: Glass {
    if isFilled { return .regular.tint(Token.accent).interactive() }
    return isOn ? .regular.tint(Palette.accentSoft).interactive() : .regular.interactive()
  }

  @ViewBuilder var corner: some View {
    if let badge {
      Text("\(badge)")
        .font(.system(size: Scale.fsTiny, weight: .bold))
        .foregroundStyle(Token.onAccent)
        .padding(.horizontal, Scale.sp4)
        .frame(minWidth: Scale.iconLg, minHeight: Scale.iconLg)
        .background(Capsule().fill(Token.accent))
        .offset(x: Scale.sp2, y: -Scale.sp2)
        .accessibilityHidden(true)
    } else if dot || dotColor != nil {
      Circle().fill(dotColor ?? Token.orange).frame(width: Scale.sp8, height: Scale.sp8).offset(x: -Scale.sp3, y: Scale.sp3)
    }
  }
}

/// A capsule button: glass, or filled with the accent when it is the screen's one main action.
struct PillButton: ButtonStyle {
  enum Kind { case plain, filled, danger, done }
  var kind = Kind.plain
  var isWide = false
  @Environment(\.isEnabled) private var isEnabled

  /// A filled one that is off is a plain one faded: faded, its words on the fill can't be read.
  var drawn: Kind { !isEnabled && (kind == .filled || kind == .danger) ? .plain : kind }

  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .font(isWide ? Face.bodyMedium.weight(.semibold) : Face.smallMedium)
      .lineLimit(1)
      // Two side by side have no room to grow at the largest text sizes.
      .minimumScaleFactor(isWide ? 0.7 : 1)
      .foregroundStyle(ink)
      .padding(.horizontal, isWide ? Scale.sp20 : Scale.sp14)
      .frame(maxWidth: isWide ? .infinity : nil)
      .frame(minHeight: isWide ? 50 : 34)
      .background(Capsule().fill(ground))
      .overlay { if drawn == .plain { Capsule().strokeBorder(Token.ring, lineWidth: Scale.strokeHair) } }
      .reach(isWide ? 0 : 5)
      .opacity(isEnabled ? (configuration.isPressed ? 0.7 : 1) : 0.45)
      .animation(.snappy(duration: 0.15), value: configuration.isPressed)
  }

  var ink: Color {
    switch drawn {
    case .plain: Palette.body
    case .filled, .done: Token.onAccent
    case .danger: Token.onDanger
    }
  }

  var ground: Color {
    switch drawn {
    case .plain: Token.btn
    case .filled: Token.accent
    case .danger: Token.redFill
    case .done: Token.green
    }
  }
}

extension ButtonStyle where Self == PillButton {
  static var pill: PillButton { PillButton() }
  static var pillPrimary: PillButton { PillButton(kind: .filled) }
  static var pillDanger: PillButton { PillButton(kind: .danger) }
  static var widePrimary: PillButton { PillButton(kind: .filled, isWide: true) }
  static var wide: PillButton { PillButton(isWide: true) }
}

/// An empty, missing or failed screen: a title and a line, centred, then what to do about it.
struct EmptyNote<Actions: View>: View {
  let title: String
  var message = ""
  var icon: WebIconName?
  var isDanger = false
  @ViewBuilder var actions: Actions

  var body: some View {
    VStack(spacing: Scale.sp10) {
      if let icon {
        Image(web: icon, size: Scale.sp28)
          .foregroundStyle(isDanger ? Token.red : Palette.secondary)
          .frame(width: 64, height: 64)
          .glassEffect(.regular, in: .circle)
          .padding(.bottom, Scale.sp4)
      }
      Text(title).font(Face.heading).foregroundStyle(isDanger ? Token.red : Palette.title)
      if !message.isEmpty { Text(message).font(Face.body).foregroundStyle(Palette.secondary).textSelection(.enabled) }
      VStack(spacing: Scale.sp8) { actions }.padding(.top, Scale.sp8)
    }
    .multilineTextAlignment(.center)
    .padding(Scale.sp32)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
  }
}

extension EmptyNote where Actions == EmptyView {
  init(title: String, message: String = "", icon: WebIconName? = nil, isDanger: Bool = false) {
    self.init(title: title, message: message, icon: icon, isDanger: isDanger) { EmptyView() }
  }
}

/// Lays its children out in rows, wrapping when one is full.
struct Flow: Layout {
  var spacing: CGFloat = Scale.sp6

  func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
    let rows = rows(proposal.width ?? .infinity, subviews)
    let height = rows.map(\.height).reduce(0, +) + spacing * CGFloat(max(rows.count - 1, 0))
    return CGSize(width: proposal.width ?? rows.map(\.width).max() ?? 0, height: height)
  }

  func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
    var y = bounds.minY
    for row in rows(bounds.width, subviews) {
      var x = bounds.minX
      for (i, size) in row.items {
        subviews[i].place(at: CGPoint(x: x, y: y + (row.height - size.height) / 2), proposal: ProposedViewSize(size))
        x += size.width + spacing
      }
      y += row.height + spacing
    }
  }

  struct Row {
    var items: [(Int, CGSize)] = []
    var width: CGFloat = 0
    var height: CGFloat = 0
  }

  func rows(_ width: CGFloat, _ subviews: Subviews) -> [Row] {
    var rows = [Row()]
    for (i, view) in subviews.enumerated() {
      // A child wider than the row wraps its words within it.
      let natural = view.sizeThatFits(.unspecified)
      let size = natural.width > width ? view.sizeThatFits(ProposedViewSize(width: width, height: nil)) : natural
      if !rows[rows.count - 1].items.isEmpty, rows[rows.count - 1].width + spacing + size.width > width { rows.append(Row()) }
      let gap = rows[rows.count - 1].items.isEmpty ? 0 : spacing
      rows[rows.count - 1].items.append((i, size))
      rows[rows.count - 1].width += gap + size.width
      rows[rows.count - 1].height = max(rows[rows.count - 1].height, size.height)
    }
    return rows
  }
}

/// An outlined chip: a label, a ticket or a count.
struct Chip<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    HStack(spacing: Scale.sp5) { content }
      .font(Face.mini)
      .foregroundStyle(Palette.secondary)
      .lineLimit(1)
      .padding(.horizontal, Scale.sp8)
      .padding(.vertical, Scale.sp4)
      .overlay(Capsule().strokeBorder(Palette.chipBorder, lineWidth: 1))
  }
}

struct LabelChip: View {
  let label: SessionLabel
  var body: some View {
    Chip {
      Circle().fill(Color(webHex: label.color) ?? Palette.secondary).frame(width: Scale.sp6, height: Scale.sp6)
      Text(label.name).foregroundStyle(Palette.body)
    }
  }
}

extension Color {
  /// A label's own colour, as the machine that made it wrote it.
  init?(webHex: String) {
    let h = webHex.hasPrefix("#") ? String(webHex.dropFirst()) : webHex
    guard h.count == 6, let v = UInt32(h, radix: 16) else { return nil }
    self = Token.web(light: v, dark: v)
  }
}

extension View {
  /// A raised card on the web's `--card`.
  func card(_ radius: CGFloat = Phone.card) -> some View {
    background(RoundedRectangle(cornerRadius: radius, style: .continuous).fill(Palette.card))
      .overlay(RoundedRectangle(cornerRadius: radius, style: .continuous).strokeBorder(Palette.cardRing, lineWidth: Scale.strokeHair))
  }

  /// A sheet on the web's ground with a grabber.
  func phoneSheet<Item: Identifiable, C: View>(
    item: Binding<Item?>, detents: Set<PresentationDetent> = [.medium, .large], @ViewBuilder content: @escaping (Item) -> C
  ) -> some View {
    sheet(item: item) { content($0).presentationDetents(detents).presentationDragIndicator(.visible) }
  }

  func phoneSheet<C: View>(
    isPresented: Binding<Bool>, detents: Set<PresentationDetent> = [.medium, .large], onDismiss: (() -> Void)? = nil,
    @ViewBuilder content: @escaping () -> C
  ) -> some View {
    sheet(isPresented: isPresented, onDismiss: onDismiss) { content().presentationDetents(detents).presentationDragIndicator(.visible) }
  }

  /// A menu whose icons are the colour of its words, as the system's own are, and not the accent.
  func plainMenu() -> some View { tint(Palette.title) }

  /// A form on the web's ground. A picker's value reads as the row's value, not as a link.
  func tokenForm() -> some View { tokenGround().tint(Palette.secondary) }

  /// A form or list on the web's ground.
  func tokenGround() -> some View {
    scrollContentBackground(.hidden).background(Palette.content.ignoresSafeArea())
  }
}

extension Label where Title == Text, Icon == Image {
  /// A menu row led by one of the web's icons, at the size a system menu draws.
  @MainActor init(menu title: String, _ icon: WebIconName) {
    self.init { Text(title) } icon: { Image(web: icon, size: Scale.iconXl) }
  }
}
