import BossApp
import BossCore
import SwiftUI

/// The agents on this Mac. One that is missing is installed and signed in to from its row.
struct FirstRunAgents: View {
  let shelf: AgentShelf
  let model: AppModel

  var body: some View {
    VStack(spacing: Scale.sp24) {
      FirstRunHeading(
        title: shelf.states == nil ? "Looking for your agents" : shelf.ready.isEmpty ? "Choose an agent to start with" : "Your agents are ready",
        detail: shelf.ready.isEmpty
          ? "It does the work, and you tell it what to do. One is enough to begin." : "Add another now, or later in Settings.")
      if case .stopped(let why) = model.daemon?.phase, let start = model.startDaemon {
        Problem(words: "Bossanova couldn’t start on this Mac. \(why)", action: "Try Again") { start() }
      } else if shelf.states == nil {
        ProgressView().controlSize(.small).frame(height: 120)
      } else {
        VStack(spacing: Scale.sp8) {
          ForEach(shelf.shown) { agent in AgentCard(agent: agent, shelf: shelf) }
          if !shelf.hasGit { GitCard(shelf: shelf) }
        }
        .frame(maxWidth: 520)
        .animation(.smooth(duration: 0.3), value: shelf.signingIn)
        .animation(.smooth(duration: 0.3), value: shelf.states)
      }
    }
  }
}

struct AgentCard: View {
  let agent: AgentShelf.Agent
  let shelf: AgentShelf
  @Environment(\.openURL) var openURL

  var state: AgentShelf.State { shelf.states?[agent.id] ?? .missing }
  var isSigningIn: Bool { shelf.signingIn == agent.id }

  var detail: String {
    switch state {
    case .missing: "From \(agent.maker). \(agent.needs)."
    case .installing: "Installing from \(agent.maker). This takes a minute or so."
    case .failed(let why): why
    case .signedOut: isSigningIn ? "Installed" : "Installed. Sign in with your \(agent.maker) account."
    case .ready: "Ready"
    }
  }

  var body: some View {
    FirstRunCard {
      HStack(spacing: Scale.sp14) {
        if agent == AgentShelf.github { Image(web: .github, size: 24).foregroundStyle(Palette.title) } else { AgentMark(agent: agent.id, size: 24) }
        VStack(alignment: .leading, spacing: Scale.sp2) {
          Text(agent.label).font(.system(size: Scale.fsRegular, weight: .semibold)).foregroundStyle(Palette.title)
          Text(detail).font(.system(size: Scale.fsSmall))
            .foregroundStyle(isFailed ? Color.bossDanger : Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
        }
        Spacer(minLength: Scale.sp8)
        trailing
      }
      if isSigningIn, let signer = shelf.signer {
        Divider().padding(.vertical, Scale.sp12)
        FirstRunSignIn(agent: agent, shelf: shelf, signer: signer)
      }
    }
    .accessibilityElement(children: .contain)
  }

  var isFailed: Bool { if case .failed = state { true } else { false } }

  @ViewBuilder var trailing: some View {
    switch state {
    case .missing: Button("Set Up") { shelf.setUp(agent) }.pillButton().accessibilityLabel("Set up \(agent.label)")
    case .installing: ProgressView().controlSize(.small)
    case .failed:
      if let site = URL(string: agent.site) { Button("Its Website") { openURL(site) }.ghostButton() }
      Button("Try Again") { shelf.setUp(agent) }.pillButton()
    case .signedOut:
      if isSigningIn {
        Button("Cancel") { shelf.stopSigningIn() }.ghostButton()
      } else {
        Button("Sign In") { shelf.signIn(agent) }.pillButton().accessibilityLabel("Sign in to \(agent.label)")
      }
    case .ready: ReadyTick()
    }
  }
}

/// A tick that lands with a small bounce.
struct ReadyTick: View {
  @State var isIn = false
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  var body: some View {
    StatusGlyph(kind: .merge)
      .frame(width: 20, height: 20)
      .scaleEffect(isIn || reduceMotion ? 1 : 0.3)
      .animation(.spring(duration: 0.4, bounce: 0.5), value: isIn)
      .onAppear { isIn = true }
      .accessibilityLabel("Ready")
  }
}

/// The two steps of signing in: the maker's page, which opens by itself, then its code.
struct FirstRunSignIn: View {
  let agent: AgentShelf.Agent
  let shelf: AgentShelf
  let signer: AgentSigner
  @State var code = ""
  @FocusState var isTyping: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if let error = signer.error {
        Problem(words: error, action: "Try Again") { shelf.signIn(agent) }
      } else if let signIn = signer.signIn, signIn.state == .waiting, let page = signer.page {
        HStack {
          Text(signIn.isCodeWanted ? "Sign in on the page that opened, then paste the code it shows." : "Enter this code on the page that opened.")
            .foregroundStyle(Palette.body)
            .fixedSize(horizontal: false, vertical: true)
          Spacer(minLength: Scale.sp8)
          Button("Open Again") { shelf.openPage(page, signIn.code) }.ghostButton()
        }
        if signIn.isCodeWanted {
          HStack(spacing: Scale.sp8) {
            TextField("Code", text: $code, prompt: Text("Paste the code here"))
              .labelsHidden()
              .settingsField(width: nil, isFocused: isTyping)
              .focused($isTyping)
              .onSubmit(submit)
            Button("Continue", action: submit).pillButton(.accent).disabled(code.isEmpty || signer.isBusy)
          }
          .onAppear { isTyping = true }
        } else if !signIn.code.isEmpty {
          HStack(spacing: Scale.sp10) {
            Text(signIn.code)
              .font(.system(size: Scale.fsTitle2, weight: .semibold, design: .monospaced))
              .foregroundStyle(Palette.title)
              .textSelection(.enabled)
            Text("Copied, so you can paste it").foregroundStyle(Palette.secondary)
            Spacer(minLength: 0)
            ProgressView().controlSize(.small)
          }
        }
      } else {
        HStack(spacing: Scale.sp8) {
          ProgressView().controlSize(.small)
          Text(signer.signIn?.state == .checking ? "Checking your account…" : "Opening \(agent.maker)’s sign-in page…").foregroundStyle(Palette.secondary)
        }
      }
    }
    .font(.system(size: Scale.fsSmall))
    // Its page opens by itself once, with the code it asks for ready to paste.
    .onChange(of: signer.page, initial: true) { _, page in
      if let page { shelf.openPage(page, signer.signIn?.code ?? "") }
    }
  }

  func submit() {
    let typed = code
    code = ""
    Task { await signer.submit(typed) }
  }
}

/// Git, which Apple gives away but leaves off a new Mac.
struct GitCard: View {
  let shelf: AgentShelf
  @State var isAsked = false

  var body: some View {
    FirstRunCard {
      HStack(spacing: Scale.sp14) {
        Image(web: .branch, size: 24).foregroundStyle(Palette.title)
        VStack(alignment: .leading, spacing: Scale.sp2) {
          Text("Apple’s developer tools").font(.system(size: Scale.fsRegular, weight: .semibold)).foregroundStyle(Palette.title)
          Text(isAsked ? "Choose Install in Apple’s window. It takes a few minutes, and this page notices when it’s done." : "Free from Apple. They keep the history of your project, so nothing gets lost.")
            .font(.system(size: Scale.fsSmall))
            .foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
        }
        Spacer(minLength: Scale.sp8)
        if isAsked { ProgressView().controlSize(.small) }
        Button(isAsked ? "Open Again" : "Install") {
          isAsked = true
          shelf.getGit()
        }
        .pillButton()
      }
    }
  }
}

/// What went wrong, and the button that tries again.
struct Problem: View {
  let words: String
  let action: String
  let run: () -> Void

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Text(words).foregroundStyle(Color.bossDanger).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
      Spacer(minLength: 0)
      Button(action, action: run).pillButton()
    }
    .font(.system(size: Scale.fsSmall))
    .frame(maxWidth: 520)
  }
}

struct FirstRunHeading: View {
  let title: String
  var detail = ""

  var body: some View {
    VStack(spacing: Scale.sp8) {
      Text(title).font(.system(size: Scale.fsTitle1, weight: .bold)).tracking(-0.4).foregroundStyle(Palette.title)
        .accessibilityAddTraits(.isHeader)
      if !detail.isEmpty { Text(detail).font(.system(size: Scale.fsRegular)).foregroundStyle(Palette.secondary) }
    }
    .multilineTextAlignment(.center)
    .fixedSize(horizontal: false, vertical: true)
    .frame(maxWidth: 520)
  }
}

struct FirstRunCard<Content: View>: View {
  var isLit = false
  @ViewBuilder let content: Content

  var body: some View {
    let shape = RoundedRectangle(cornerRadius: Scale.rXl)
    VStack(alignment: .leading, spacing: 0) { content }
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp12)
      .frame(maxWidth: .infinity, minHeight: 60, alignment: .leading)
      .background(shape.fill(isLit ? Token.cardHover : Token.card))
      .overlay(shape.strokeBorder(Token.cardRing, lineWidth: 1))
      .contentShape(shape)
  }
}
