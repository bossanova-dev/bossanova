import BossClient
import Dependencies
import SwiftUI

// Public hosts for screens that normally open as sheets, so screenshot runs can draw them.

public struct NewSessionPreviewHost: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { NewSessionView(model: model) }
}

public struct NewChatPreviewHost: View {
  public init() {}
  public var body: some View {
    NewChatView(session: FakeBackend.design.world.sessions.first { $0.id == "fc-plans" }!) { _, _ in }
  }
}

public struct SessionMorePreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    SessionMoreMenu(session: FakeBackend.design.world.sessions[2], model: model) {}
      .background(Palette.menu)
  }
}

public struct ShortcutsPreview: View {
  public init() {}
  public var body: some View { ShortcutsView() }
}

public struct FirstRunPreview: View {
  let model: AppModel
  let step: FirstRunView.Step
  public init(model: AppModel, step: FirstRunView.Step) {
    self.model = model
    self.step = step
  }
  public var body: some View {
    let skills = FakeBackend.World.preview.findings.first { $0.id == SkillsStep.findingID }
    // A screenshot never runs boss; the stub only lets the skills step draw its button.
    let _ = model.runBoss = model.runBoss ?? { _ in }
    FirstRunView(model: model, step: step, skills: skills)
  }
}

public struct SettingsPagePreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SchedulerPage(model: model).frame(width: 600, height: 420) }
}

public struct RepoSettingsPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let w = FakeBackend.design.world
    NavigationStack {
      RepoSettingsPage(model: model, repo: w.repositories[1], machines: [w.machines[0]])
    }
    .frame(width: 600, height: 760)
  }
}

public struct MachineSettingsPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    NavigationStack { MachineSettingsPage(model: model, machine: FakeBackend.design.world.machines[0]) }
      .frame(width: 600, height: 700)
  }
}

public struct AgentAccountsPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { AgentAccountsPage(model: model).frame(width: 620, height: 520) }
}

public struct TriggersPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    NavigationStack { TriggersPage(model: model, organizationID: "org-acme") }.frame(width: 600, height: 420)
  }
}

public struct TriggerPreview: View {
  let model: AppModel
  let trigger: OrgTrigger
  public init(model: AppModel, trigger: OrgTrigger) {
    self.model = model
    self.trigger = trigger
  }
  public var body: some View {
    NavigationStack {
      TriggerDetailPage(model: model, organizationID: "org-acme", trigger: trigger, eventNames: ["issues.labeled": "Issue labeled"]) {}
    }
    .frame(width: 600, height: 640)
  }
}

public struct WebhooksPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    NavigationStack { WebhooksPage(model: model, organizationID: "org-acme") }.frame(width: 600, height: 420)
  }
}

public struct WebhookPreview: View {
  let model: AppModel
  let webhook: OrgWebhook
  public init(model: AppModel, webhook: OrgWebhook) {
    self.model = model
    self.webhook = webhook
  }
  public var body: some View {
    NavigationStack { WebhookDetailPage(model: model, organizationID: "org-acme", webhook: webhook) {} }
      .frame(width: 600, height: 700)
  }
}

public struct JobEditorPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let w = FakeBackend.design.world
    let repo = w.repositories[0]
    let machine = w.machines[0]
    JobEditor(
      model: model,
      job: ScheduledJob(
        id: "", machineID: machine.id, machineName: machine.hostname, repoID: repo.machineRepoIDs[machine.id] ?? "",
        name: "nightly-plan", prompt: "/boss-plan the next ticket", schedule: "0 2 * * *")
    ) {}
  }
}

public struct SecurityPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SecurityPage(model: model).frame(width: 640, height: 820) }
}

public struct NewTokenPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { NewTokenView(model: model, name: "Release bot") { _, _ in } }
}

/// One of the preview organization's settings pages.
public struct OrgPagePreview: View {
  public enum Page { case general, members, notes, reviewPages, billing }
  let model: AppModel
  let page: Page
  public init(model: AppModel, page: Page) {
    self.model = model
    self.page = page
  }
  public var body: some View {
    let id = FakeBackend.design.world.organizations[0].id
    Group {
      switch page {
      case .general: OrgGeneralPage(model: model, organizationID: id) {}
      case .members: MembersPage(model: model, organizationID: id)
      case .notes: NotesPage(model: model, organizationID: id)
      case .reviewPages: NavigationStack { ReviewPagesPage(model: model, organizationID: id) }
      case .billing: BillingPage(model: model, organizationID: id)
      }
    }
    .frame(width: 600, height: 560)
  }
}

/// The replies pane with a draft: one quote replied to, one open, and a comment.
public struct RepliesPreview: View {
  let model: AppModel
  let session: Session
  @State var replies = ProofReplies()
  public init(model: AppModel, session: Session) {
    self.model = model
    self.session = session
  }
  public var body: some View {
    RepliesPane(session: session, model: model, proofKey: "abc1234", replies: replies)
      .frame(width: 300, height: 640)
      .onAppear {
        replies.helper = .ready
        replies.draft.highlight(ProofQuote(id: "q1", text: "Retries back off from 1s to 5 minutes, five attempts in all.", anchor: "Behaviour"))
        replies.draft.setReply("q1", "Cap the total at an hour, like the ticket says.")
        replies.draft.highlight(ProofQuote(id: "q2", text: "TestRetryGivesUp is skipped on CI.", anchor: "Tests", flagged: false))
        replies.comments = "Otherwise looks good."
      }
  }
}

public struct ProfilePreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { ProfilePage(model: model).frame(width: 600, height: 520) }
}

public struct SessionActionsPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View { SessionActionsPage(model: model).frame(width: 600, height: 700) }
}

#Preview("Window") {
  let _ = prepareDependencies { $0.backend = BackendRouter(FakeBackend.preview()) }
  RootView(model: AppModel()).frame(width: 1280, height: 800)
}

public struct FilterMenuPreview: View {
  let model: AppModel
  public init(model: AppModel) { self.model = model }
  public var body: some View {
    let sessions = FakeBackend.design.world.sessions
    FilterPanel(model: model, sessions: sessions, names: [:], initiallyOpen: .needs)
      .padding(20)
      .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
      .background(Palette.content)
  }
}
