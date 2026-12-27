import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The first run: local or signed in, a recovery phrase when signing in left the account without
/// one, the Bossanova skills when this Mac's need installing, the agent CLIs, a repository, and a
/// first session. Every step can be skipped, and skipping lands on
/// the main window.
public struct FirstRunView: View {
  @Bindable var model: AppModel
  @Dependency(\.backend) var router
  @Environment(\.dismiss) var dismiss
  @State var step: Step
  /// The skills finding that needs attention, once the setup check finds one. The skills step
  /// stays in this run after installing fixes it, so the dots and Back do not shift.
  @State var skills: SetupFinding?
  @State var setupCheck: Task<Void, Never>?
  /// Whether this run asks for a recovery phrase: this Mac's bossd is on a verified roster that has
  /// no recovery key, which is what signing in for the first time leaves.
  @State var asksRecovery = false
  @State var recovery: RecoveryPhraseSetupModel
  @State var repoSetup = RepoSetup()
  @SharedReader(.repositories) var repositories
  /// Whether this run asks where to work; one that opens signed in already has its answer.
  let asksAccount: Bool

  public init(model: AppModel, step: Step = .account, skills: SetupFinding? = nil) {
    self.model = model
    _step = State(initialValue: step)
    _skills = State(initialValue: skills)
    _recovery = State(initialValue: RecoveryPhraseSetupModel(machine: model.thisMachine))
    asksAccount = step != .account || model.account?.isSignedIn != true
  }

  public enum Step: Int, CaseIterable, Sendable {
    case account, recovery, skills, agents, repositories, firstSession
  }

  /// The steps a run shows: the account step unless it opened signed in, the recovery step only
  /// while the roster has no recovery key, and the skills step only while this Mac's skills need
  /// installing or updating. A cloud-only app sets nothing up on this Mac.
  static func steps(asksAccount: Bool, skills: SetupFinding?, asksRecovery: Bool = false, isCloudOnly: Bool = false) -> [Step] {
    if isCloudOnly { return asksAccount ? [.account, .firstSession] : [.firstSession] }
    return Step.allCases.filter { s in
      switch s {
      case .account: asksAccount
      case .recovery: asksRecovery
      case .skills: skills?.needsAttention == true
      default: true
      }
    }
  }

  var steps: [Step] { Self.steps(asksAccount: asksAccount, skills: skills, asksRecovery: asksRecovery, isCloudOnly: model.isCloudOnly) }

  public var body: some View {
    VStack(spacing: 0) {
      Group {
        switch step {
        // A run that skips the account step shows nothing until the setup check picks the first step.
        case .account where !asksAccount: ProgressView().controlSize(.small)
        case .account: AccountStep(model: model) { next() }
        case .recovery: RecoveryPhraseSetupView(setup: recovery)
        case .skills: SkillsStep(finding: skills, runBoss: model.runBoss) { next() }
        case .agents: AgentsStep(backend: thisMac)
        case .repositories: RepositoriesStep(setup: repoSetup, mac: thisMac)
        case .firstSession: FirstSessionStep()
        }
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
      .padding(32)
      Divider()
      HStack {
        StepDots(steps: steps, current: step)
        Spacer()
        if let i = steps.firstIndex(of: step), i > 0 {
          Button("Back") { step = steps[i - 1] }
        }
        if step == .firstSession {
          Button("Not now") { finish() }
          Button("New Session…") {
            finish()
            model.isNewSessionShown = true
          }
          .keyboardShortcut(.defaultAction)
          .disabled(!model.capabilities.contains(.machineContent))
        } else {
          Button("Skip setup") { finish() }
          switch step {
          // The account step moves on through its own choices until the user has signed in.
          case .account where model.account?.isSignedIn != true: EmptyView()
          // The recovery step's own buttons are the default action; Not now moves on, and a later
          // launch asks again.
          case .recovery where recovery.phase == .saving: EmptyView()
          case .recovery where recovery.phase == .done: Button("Continue") { next() }.keyboardShortcut(.defaultAction)
          case .recovery:
            Button("Not now") {
              recovery.forget()
              next()
            }
          // The skills step's own button is the default action; Continue moves on without it.
          case .skills where model.runBoss != nil: Button("Continue") { next() }
          case .repositories:
            let count = repoSetup.pending(repositories).count
            Button(count == 0 ? "Continue" : "Set Up \(count) \(count == 1 ? "Repository" : "Repositories")") {
              setUpRepositories()
            }
            .keyboardShortcut(.defaultAction)
            .disabled(repoSetup.isRunning)
          default: Button("Continue") { next() }.keyboardShortcut(.defaultAction)
          }
        }
      }
      .padding(16)
    }
    .frame(width: 620, height: 500)
    .task {
      let check = checkSetup()
      if !asksAccount, step == .account {
        await check.value
        await checkRecovery()
        step = steps.first ?? .firstSession
      }
    }
    // Signing in finishes in the browser; when it lands, the account step has its answer.
    .onChange(of: model.account?.isSignedIn == true) { wasSignedIn, isSignedIn in
      if step == .account, !wasSignedIn, isSignedIn { next() }
    }
  }

  /// Where this Mac's setup checks come from.
  var thisMac: any BossBackend { model.thisMacBackend }

  /// Reads this Mac's setup checks once, for the skills step.
  func checkSetup() -> Task<Void, Never> {
    if let setupCheck { return setupCheck }
    let backend = thisMac
    let check = Task {
      let findings = (try? await backend.setupFindings()) ?? []
      if let f = findings.first(where: { $0.id == SkillsStep.findingID }), f.needsAttention { skills = f }
    }
    setupCheck = check
    return check
  }

  /// Asks this Mac's bossd whether the roster still needs a recovery phrase. A daemon that cannot
  /// answer yet leaves the step out; the app asks again once the first run ends.
  func checkRecovery() async {
    guard !asksRecovery else { return }
    if (try? await model.thisMachine.recoveryPhraseNeeded()) == true {
      asksRecovery = true
      model.hasOfferedRecoveryPhrase = true
    }
  }

  func next() {
    Task {
      // Leaving the account step waits for the setup and recovery checks, which decide whether the
      // recovery and skills steps come next.
      if step == .account {
        await checkSetup().value
        await checkRecovery()
      }
      if let i = steps.firstIndex(of: step), i + 1 < steps.count { step = steps[i + 1] } else { finish() }
    }
  }

  /// Clones the chosen repositories, and moves on once every one has landed; a failure stays on
  /// the step with its reason beside the repository.
  func setUpRepositories() {
    Task {
      if await repoSetup.run(repositories, on: thisMac) { next() }
    }
  }

  func finish() {
    model.hasCompletedFirstRun = true
    dismiss()
  }
}

struct StepDots: View {
  let steps: [FirstRunView.Step]
  let current: FirstRunView.Step

  var body: some View {
    HStack(spacing: 6) {
      ForEach(steps, id: \.self) { s in
        Circle()
          .fill(s == current ? Color.bossAccent : Palette.secondary.opacity(0.3))
          .frame(width: 7, height: 7)
      }
    }
    .accessibilityElement()
    .accessibilityLabel("Step \((steps.firstIndex(of: current) ?? 0) + 1) of \(steps.count)")
  }
}

struct AccountStep: View {
  let model: AppModel
  let onLocal: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 16) {
      if model.isCloudOnly {
        Text("Sign in to Bossanova Cloud").font(.title.bold())
      } else {
        Text("Welcome to Bossanova").font(.title.bold())
        Text("Run coding agents such as Claude Code and Codex side by side, and see at a glance which one needs you.")
          .foregroundStyle(Palette.secondary)
          .fixedSize(horizontal: false, vertical: true)
      }
      HStack(alignment: .top, spacing: 16) {
        if !model.isCloudOnly {
          Choice(
            icon: .computer, title: "On this Mac",
            detail: "Start right away. No account needed: Bossanova keeps your sessions on this Mac.", action: "Use This Mac",
            prominent: model.account?.isSignedIn != true, action: onLocal)
        }
        Choice(
          icon: .globe, title: "Every computer",
          detail: (model.isCloudOnly ? "" : "Optional. ") + "Sign in to Bossanova Cloud to see every computer, share with your organization and use hosted review pages.",
          action: "Sign In…", prominent: model.isCloudOnly && model.account?.isSignedIn != true
        ) { model.account?.signIn() }
      }
      .frame(maxHeight: model.isCloudOnly ? 180 : nil)
      if let account = model.account {
        switch account.state {
        case .waiting(let code, _):
          Label("Approve code \(code) in your browser to finish signing in.", web: .ext)
            .foregroundStyle(Palette.secondary)
        case .signedIn(let email):
          Label("Signed in as \(email.isEmpty ? "your account" : email).", web: .check)
            .foregroundStyle(Color.bossSuccess)
        case .signedOut:
          Text("You can sign in later from Settings at any time.").foregroundStyle(Palette.secondary)
        }
      }
    }
  }

  struct Choice: View {
    let icon: WebIconName
    let title: String
    let detail: String
    let actionTitle: String
    let prominent: Bool
    let run: () -> Void

    init(
      icon: WebIconName, title: String, detail: String, action actionTitle: String, prominent: Bool = false,
      action: @escaping () -> Void
    ) {
      self.icon = icon
      self.title = title
      self.detail = detail
      self.actionTitle = actionTitle
      self.prominent = prominent
      run = action
    }

    var body: some View {
      VStack(alignment: .leading, spacing: 10) {
        Image(web: icon, size: 24).foregroundStyle(Color.bossAccent)
        Text(title).font(.headline)
        Text(detail).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
        Spacer(minLength: 0)
        if prominent {
          Button(actionTitle, action: run).pillButton(.accent, small: true).keyboardShortcut(.defaultAction)
        } else {
          Button(actionTitle, action: run)
        }
      }
      .padding(16)
      .frame(maxWidth: .infinity, minHeight: 180, alignment: .topLeading)
      .background(RoundedRectangle(cornerRadius: 10).fill(Palette.secondary.opacity(0.08)))
    }
  }
}

/// Installs or updates the Bossanova skills the agent CLIs run, by running the daemon's own fix
/// for its skills check.
struct SkillsStep: View {
  static let findingID = "skills-current"

  let finding: SetupFinding?
  let runBoss: AppModel.BossRunner?
  let onDone: () -> Void
  @State var running = false
  @State var error: String?

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Bossanova skills").font(.title.bold())
      Text(
        "Agents run Bossanova's workflows, such as planning, building and review, through its skills. They install for every agent on this Mac."
      )
      .foregroundStyle(Palette.secondary)
      .fixedSize(horizontal: false, vertical: true)
      if runBoss != nil, let args = Self.arguments(finding?.fixCommand) {
        HStack(spacing: 10) {
          Button(running ? "Working…" : Self.actionTitle(args)) { run(args) }
            .pillButton(.accent, small: true)
            .keyboardShortcut(.defaultAction)
            .disabled(running)
          if running { ProgressView().controlSize(.small) }
        }
        if let error {
          Text(error).foregroundStyle(Color.bossDanger).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
        }
      }
    }
  }

  func run(_ args: [String]) {
    guard let runBoss else { return }
    running = true
    error = nil
    Task {
      do {
        try await runBoss(args)
        onDone()
      } catch {
        self.error = error.localizedDescription
      }
      running = false
    }
  }

  /// The `boss` arguments a fix command runs, or nil when it is not a `boss` command.
  static func arguments(_ command: String?) -> [String]? {
    let words = (command ?? "").split(separator: " ").map(String.init)
    guard words.first == "boss", words.count > 1 else { return nil }
    return Array(words.dropFirst())
  }

  static func actionTitle(_ args: [String]) -> String {
    switch args {
    case ["skills", "install"]: "Install Skills"
    case ["skills", "sync"]: "Update Skills"
    case ["daemon", "restart"]: "Restart Bossanova on this Mac"
    default: "Fix it"
    }
  }
}

struct AgentsStep: View {
  let backend: any BossBackend
  @State var findings: [SetupFinding]?
  @State var error: String?
  @State var signer: AgentSigner?
  @Environment(\.openURL) var openURL

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Your agents").font(.title.bold())
      Text("Bossanova runs the agents already on this Mac. Here is what it found.").foregroundStyle(Palette.secondary)
      if let findings {
        if findings.isEmpty {
          Text("Nothing to check from here. Each computer checks its own agents.").foregroundStyle(Palette.secondary)
        }
        ScrollView {
          VStack(alignment: .leading, spacing: 10) {
            ForEach(findings) { row($0, SetupWords($0)) }
            if findings.contains(where: \.needsAttention) {
              Button("Check again") { Task { await check() } }.pillButton(small: true)
            }
          }
          .frame(maxWidth: .infinity, alignment: .leading)
        }
      } else if let error {
        Label(error, web: .info).foregroundStyle(Color.bossWarning)
      } else {
        ProgressView().controlSize(.small)
      }
    }
    .task { await check() }
    .onDisappear { signer?.stop() }
  }

  func row(_ f: SetupFinding, _ words: SetupWords) -> some View {
    HStack(alignment: .top, spacing: 10) {
      Image(web: f.needsAttention ? .info : .check)
        .foregroundStyle(f.needsAttention ? Color.bossWarning : Color.bossSuccess)
      VStack(alignment: .leading, spacing: 3) {
        Text(words.title)
        if f.needsAttention {
          if !words.help.isEmpty {
            Text(words.help).font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
              .fixedSize(horizontal: false, vertical: true)
          }
          if let link = words.link {
            Button(link.title) { openURL(link.url) }.linkButton()
          }
          if words.isGitHubSignIn { gitHubSignIn }
        }
      }
    }
  }

  @ViewBuilder var gitHubSignIn: some View {
    if let signer, signer.signIn != nil || signer.isBusy {
      AgentSignInSection(signer: signer, provider: SetupWords.gitHub) { EmptyView() }
    } else {
      Button("Sign in to GitHub") {
        let made =
          signer
          ?? AgentSigner(backend: { backend }) { _ in
            signer = nil
            Task { await check() }
          }
        signer = made
        // This Mac's own service: it needs no machine id.
        Task { await made.start(machineID: "", provider: SetupWords.gitHub) }
      }
      .pillButton(.accent, small: true)
      if let why = signer?.error { Text(why).foregroundStyle(Color.bossDanger) }
    }
  }

  func check() async {
    do {
      // The skills step owns the skills check; repeating it here only adds noise.
      findings = try await backend.setupFindings().filter { $0.id != SkillsStep.findingID }
      error = nil
    } catch { self.error = error.localizedDescription }
  }
}

/// The repositories this Mac does not have yet, all ticked to start; the ticked ones clone into
/// `~/Code` when the run moves on. Ones already here are listed without a checkbox.
struct RepositoriesStep: View {
  let setup: RepoSetup
  let mac: any BossBackend
  @SharedReader(.repositories) var repositories
  @State var adding = false
  @State var error: String?

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Repositories").font(.title.bold())
      Text("Each session works in its own copy of a repository. Choose the ones to set up on this Mac; each downloads into ~/Code.")
        .foregroundStyle(Palette.secondary)
        .fixedSize(horizontal: false, vertical: true)
      // A row this run set up keeps its place, so it does not jump sections when it lands.
      let toSetUp = repositories.filter { !setup.onThisMac.contains($0.id) || setup.progress[$0.id] != nil }
      let here = repositories.filter { setup.onThisMac.contains($0.id) && setup.progress[$0.id] == nil }
      List {
        if !toSetUp.isEmpty {
          Section("Set up on this Mac") { ForEach(toSetUp) { r in row(r) } }
        }
        if !here.isEmpty {
          Section("Already on this Mac") {
            ForEach(here) { r in
              VStack(alignment: .leading, spacing: 2) {
                Text(r.displayName)
                Text(r.id).font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
              }
            }
          }
        }
      }
      .listStyle(.inset)
      .tokenList()
      .frame(minHeight: 140)
      .overlay {
        if repositories.isEmpty { Text($repositories.emptyNote("No repositories yet").text).foregroundStyle(Palette.secondary) }
      }
      HStack {
        Button(adding ? "Adding…" : "Add a Repository…", action: pick).disabled(adding || setup.isRunning)
        if let error { Text(error).foregroundStyle(Color.bossDanger).lineLimit(2) }
      }
    }
    .task { await setup.loadThisMac(mac) }
  }

  func row(_ r: Repository) -> some View {
    let detail: (String, Color) =
      switch setup.progress[r.id] {
      case .working: ("Cloning…", Palette.secondary)
      case .failed(let why): (why, .bossDanger)
      case .done: ("Set up on this Mac", .bossSuccess)
      case nil: (r.id, Palette.secondary)
      }
    return Toggle(isOn: Binding(get: { setup.isChosen(r) }, set: { _ in setup.toggle(r) })) {
      VStack(alignment: .leading, spacing: 2) {
        Text(r.displayName)
        Text(detail.0).font(Typography.rowSecondary).foregroundStyle(detail.1).lineLimit(2)
      }
    }
    .toggleStyle(.checkbox)
    .disabled(setup.isRunning)
  }

  func pick() {
    guard let url = RepoSetup.pickFolder() else { return }
    adding = true
    error = nil
    Task {
      do {
        let added = try await mac.registerRepository(path: url.path, name: url.lastPathComponent)
        setup.onThisMac.insert(added.id)
        try? await $repositories.load()
      } catch {
        self.error = error.localizedDescription
      }
      adding = false
    }
  }
}

struct FirstSessionStep: View {
  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Start your first session").font(.title.bold())
      Text(
        "A session is an agent working on one change in its own copy of the project, from a new pull request, an existing one, or a quick chat."
      )
      .foregroundStyle(Palette.secondary)
      .fixedSize(horizontal: false, vertical: true)
      Label("Sessions that need you appear at the top of the list.", web: SessionGroup.needs.icon)
      Label("⌘K finds any session or command. ? lists every shortcut.", web: .help)
    }
  }
}
