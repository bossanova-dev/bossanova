import BossApp
import BossCore
import SwiftUI

/// The first thing a person sees: the logo builds itself from its squares, then three agents at
/// work show what the app is for.
struct FirstRunWelcome: View {
  let model: AppModel
  let start: () -> Void
  @Environment(\.accessibilityReduceMotion) var reduceMotion
  @State var isIn = false
  @FocusState var isAtStart: Bool

  var body: some View {
    VStack(spacing: 0) {
      BuildingMark(side: 104)
      VStack(spacing: Scale.sp10) {
        Text(model.isCloudOnly ? "Your agents, wherever they run" : "All your agents, side by side")
          .font(.system(size: Scale.fsDisplay, weight: .bold))
          .tracking(-0.6)
          .foregroundStyle(Palette.title)
        Text("Give each one a task. Bossanova shows you which one needs you.")
          .font(.system(size: Scale.fsLarge))
          .foregroundStyle(Palette.secondary)
      }
      .multilineTextAlignment(.center)
      .fixedSize(horizontal: false, vertical: true)
      .padding(.top, Scale.sp20)
      .modifier(Rise(isIn: isIn, delay: 0.55))
      AgentsAtWork()
        .padding(.top, Scale.sp32)
        .modifier(Rise(isIn: isIn, delay: 0.75))
      VStack(spacing: Scale.sp14) {
        if model.isCloudOnly {
          CloudSignIn(model: model, title: "Sign In", isMain: true)
        } else {
          Button("Get Started", action: start).firstRunButton().keyboardShortcut(.defaultAction).focused($isAtStart)
          CloudSignIn(model: model, title: "Sign in", isMain: false, lead: "No account needed. Already have one?")
        }
      }
      .padding(.top, Scale.sp32)
      .modifier(Rise(isIn: isIn, delay: 0.95))
    }
    .onAppear {
      isIn = true
      // For someone who gets about by keyboard, who would otherwise start on Skip setup.
      isAtStart = true
    }
  }
}

/// Signing in to Bossanova Cloud, and the code to compare while the browser waits.
struct CloudSignIn: View {
  let model: AppModel
  let title: String
  let isMain: Bool
  var lead = ""

  var body: some View {
    if let error = model.account?.error, !error.isEmpty {
      Text(error).font(.system(size: Scale.fsSmall)).foregroundStyle(Color.bossDanger).fixedSize(horizontal: false, vertical: true)
    }
    if let account = model.account {
      if case .waiting(let code, _) = account.state {
        HStack(spacing: Scale.sp8) {
          ProgressView().controlSize(.small)
          Text("Finish in your browser. The code there should be")
          Text(code).font(Typography.mono).foregroundStyle(Palette.title).textSelection(.enabled)
        }
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.secondary)
      } else if isMain {
        Button(title) { account.signIn() }.firstRunButton().keyboardShortcut(.defaultAction)
      } else {
        HStack(spacing: Scale.sp4) {
          Text(lead).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
          Button(title) { account.signIn() }.linkButton()
        }
      }
    }
  }
}

/// Bossanova's "b" drops into its blue tile a square at a time.
struct BuildingMark: View {
  let side: CGFloat
  @Environment(\.accessibilityReduceMotion) var reduceMotion
  @State var isBuilt = false

  /// The letter's squares on its three by four grid, left to right and top down.
  static let squares: [(x: Int, y: Int)] = [(0, 0), (0, 1), (1, 1), (2, 1), (0, 2), (2, 2), (0, 3), (1, 3), (2, 3)]
  /// Where each comes from, in tiles.
  static let origins: [CGSize] = [
    CGSize(width: -1.9, height: -1.2), CGSize(width: -2.4, height: 0.2), CGSize(width: 0.3, height: -2.0),
    CGSize(width: 2.2, height: -1.3), CGSize(width: -2.1, height: 1.1), CGSize(width: 2.5, height: 0.1),
    CGSize(width: -1.3, height: 1.9), CGSize(width: 0.2, height: 2.2), CGSize(width: 2.0, height: 1.5),
  ]

  var body: some View {
    let isMoving = !reduceMotion && !isBuilt
    let unit = side / 800
    let tile = RoundedRectangle(cornerRadius: side * 0.225, style: .continuous)
    ZStack(alignment: .topLeading) {
      tile.fill(Palette.iconBlue)
        .shadow(color: Palette.iconShadow, radius: 14, y: 8)
        .scaleEffect(isMoving ? 0.55 : 1)
        .opacity(isBuilt ? 1 : 0)
        .animation(.spring(duration: 0.6, bounce: 0.3), value: isBuilt)
      ForEach(Self.squares.indices, id: \.self) { i in
        let at = Self.squares[i], from = Self.origins[i]
        Rectangle()
          // A hair over its cell, so no seam shows between neighbours.
          .frame(width: 127 * unit + 0.6, height: 123 * unit + 0.6)
          .foregroundStyle(isMoving ? Palette.iconBlue : Palette.iconWhite)
          .rotationEffect(.degrees(isMoving ? Double(i % 2 == 0 ? -80 : 80) : 0))
          .offset(
            x: (209 + CGFloat(at.x) * 127) * unit + (isMoving ? from.width * side : 0),
            y: (154 + CGFloat(at.y) * 123) * unit + (isMoving ? from.height * side : 0))
          .opacity(isBuilt ? 1 : 0)
          .animation(.spring(duration: 0.75, bounce: 0.22).delay(0.12 + Double(i) * 0.045), value: isBuilt)
      }
    }
    .frame(width: side, height: side)
    .onAppear { isBuilt = true }
    .accessibilityElement()
    .accessibilityLabel("Bossanova")
  }
}

/// Fades up into place once the screen opens, or only fades under Reduce Motion.
struct Rise: ViewModifier {
  let isIn: Bool
  var delay = 0.0
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  func body(content: Content) -> some View {
    content
      .opacity(isIn ? 1 : 0)
      .offset(y: isIn || reduceMotion ? 0 : 14)
      .animation(.smooth(duration: 0.55).delay(delay), value: isIn)
  }
}

/// Three agents at work, as the session list shows them: one asks, gets its answer and carries on,
/// and another's work is merged. It moves a step at a time and rests between, so it costs nothing.
struct AgentsAtWork: View {
  @Environment(\.accessibilityReduceMotion) var reduceMotion
  @State var step: Int
  let isPlaying: Bool

  init(step: Int = 0, isPlaying: Bool = true) {
    _step = State(initialValue: step)
    self.isPlaying = isPlaying
  }

  struct Row: Identifiable, Equatable {
    let id: String
    let title: String
    var glyph: StatusGlyph.Kind
    var words: String
    var isLit = false
  }

  static let steps: [[Row]] = {
    func claude(_ glyph: StatusGlyph.Kind, _ words: String, lit: Bool = false) -> Row {
      Row(id: "claude", title: "Fix the checkout bug", glyph: glyph, words: words, isLit: lit)
    }
    func codex(_ glyph: StatusGlyph.Kind, _ words: String, lit: Bool = false) -> Row {
      Row(id: "codex", title: "Add a dark mode", glyph: glyph, words: words, isLit: lit)
    }
    func gemini(_ glyph: StatusGlyph.Kind, _ words: String) -> Row {
      Row(id: "antigravity", title: "Write the help pages", glyph: glyph, words: words)
    }
    return [
      [claude(.working, "Reading the code"), codex(.working, "Planning"), gemini(.working, "Writing")],
      [claude(.working, "Running the tests"), codex(.working, "Choosing colours"), gemini(.working, "Writing")],
      [codex(.answer, "Which blue do you like?", lit: true), claude(.working, "Running the tests"), gemini(.working, "Writing")],
      [codex(.working, "You: the lighter one"), claude(.working, "Running the tests"), gemini(.working, "Adding pictures")],
      [claude(.merge, "Ready to merge", lit: true), codex(.working, "Using the lighter blue"), gemini(.working, "Adding pictures")],
      [claude(.merge, "Merged"), codex(.working, "Using the lighter blue"), gemini(.working, "Checking the links")],
    ]
  }()

  var body: some View {
    let rows = Self.steps[step]
    VStack(spacing: 0) {
      ForEach(rows) { row in
        HStack(spacing: Scale.sp10) {
          AgentMark(agent: row.id, size: 18)
          Text(row.title).foregroundStyle(Palette.title)
          Spacer(minLength: Scale.sp16)
          Text(row.words)
            .foregroundStyle(row.isLit ? Palette.title : Palette.secondary)
            .contentTransition(.opacity)
          StatusGlyph(kind: row.glyph).frame(width: 14, height: 14)
        }
        .font(.system(size: Scale.fs14))
        .lineLimit(1)
        .padding(.horizontal, Scale.sp14)
        .frame(height: 46)
        .background(RoundedRectangle(cornerRadius: Scale.rLg).fill(row.isLit ? Palette.accentSoft : .clear))
      }
    }
    .padding(Scale.sp6)
    .background(RoundedRectangle(cornerRadius: Scale.r2xl).fill(Token.card))
    .overlay(RoundedRectangle(cornerRadius: Scale.r2xl).strokeBorder(Token.cardRing, lineWidth: 1))
    .frame(maxWidth: 500)
    .animation(reduceMotion ? nil : .smooth(duration: 0.5), value: step)
    .accessibilityElement()
    .accessibilityLabel("An example: three agents at work, one asking a question and one ready to merge")
    .task {
      guard isPlaying, !reduceMotion else { return }
      try? await Task.sleep(for: .seconds(2.2))
      while !Task.isCancelled {
        step = (step + 1) % Self.steps.count
        try? await Task.sleep(for: .seconds(Self.steps[step].contains(where: \.isLit) ? 2.6 : 1.8))
      }
    }
  }
}

extension View {
  /// The first run's one main button on a screen, larger than the app's own.
  func firstRunButton() -> some View { buttonStyle(FirstRunButtonStyle()) }
  /// A second way on, in words alone.
  func quietLink() -> some View { buttonStyle(QuietLinkStyle()) }
}

struct FirstRunButtonStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View { Drawn(configuration: configuration) }

  struct Drawn: View {
    let configuration: ButtonStyleConfiguration
    @Environment(\.isEnabled) var isEnabled
    @State var isHovered = false

    var body: some View {
      let shape = RoundedRectangle(cornerRadius: 20)
      HStack(spacing: Scale.sp10) {
        configuration.label
        Text(verbatim: "↩").font(.system(size: Scale.fsMini, weight: .semibold)).opacity(0.6).accessibilityHidden(true)
      }
      .font(.system(size: Scale.fsRegular, weight: .semibold))
      .foregroundStyle(isEnabled ? Palette.onAccent : Palette.secondary)
      .padding(.horizontal, Scale.sp24)
      .frame(minWidth: 168, minHeight: 42)
      .background(shape.fill(!isEnabled ? Token.btnHover : isHovered ? Token.accentHover : Token.accent))
      .contentShape(shape)
      .scaleEffect(configuration.isPressed ? 0.97 : 1)
      .animation(.snappy(duration: 0.15), value: configuration.isPressed)
      .onHover { isHovered = $0 }
      .fixedSize()
    }
  }
}

struct QuietLinkStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View { Drawn(configuration: configuration) }

  struct Drawn: View {
    let configuration: ButtonStyleConfiguration
    @State var isHovered = false

    var body: some View {
      configuration.label
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(isHovered ? Palette.title : Palette.secondary)
        .padding(.vertical, Scale.sp4)
        .contentShape(Rectangle())
        .onHover { isHovered = $0 }
        .linkCursor()
    }
  }
}
