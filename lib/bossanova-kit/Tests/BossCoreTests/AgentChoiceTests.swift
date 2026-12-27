import Foundation
import Testing

@testable import BossCore

@Suite struct AgentChoiceTests {
  let models = [
    AgentModel(id: "opus", displayName: "Opus", supportedEfforts: ["low", "high", "max"], defaultEffort: "high", isDefault: true),
    AgentModel(id: "sonnet", displayName: "Sonnet", supportedEfforts: ["low", "high"], defaultEffort: "low"),
  ]

  @Test func anEffortTheNewModelDoesNotTakeFallsBackToDefault() {
    let c = AgentChoice(agent: "claude", model: "opus", effort: "max")
    #expect(c.with(model: "sonnet", from: models).effort == "")
    #expect(AgentChoice(agent: "claude", model: "opus", effort: "high").with(model: "sonnet", from: models).effort == "high")
  }

  @Test func theDefaultModelOffersTheDefaultEntrysEfforts() {
    let e = AgentChoice.efforts(models, model: "")
    #expect(e.efforts == ["low", "high", "max"] && e.defaultEffort == "high")
    #expect(AgentChoice.efforts([], model: "x").efforts.isEmpty)
  }

  @Test func labelsReadLikeTheWeb() {
    #expect(AgentChoice.modelLabel(models, "") == "Default model")
    #expect(AgentChoice.modelLabel(models, "sonnet") == "Sonnet")
    #expect(AgentChoice.modelLabel(models, "typed-id") == "typed-id")
    #expect(AgentChoice.agentLabel("") == "Claude" && AgentChoice.agentLabel("codex") == "Codex")
    #expect(AgentChoice.agentLabel("opencode") == "opencode" && AgentChoice.agentLabel("my_agent-x") == "My Agent X")
    #expect(AgentChoice.agentLabel("github-copilot-cli") == "GitHub Copilot CLI")
  }

  @Test func anAddedAgentCanBeTheMachinesDefault() {
    let builtIn = ["antigravity", "claude", "codex", "grok", "opencode"]
    #expect(AgentChoice.defaults(reported: ["claude", "goose"], current: "goose") == builtIn + ["goose"])
    #expect(AgentChoice.defaults(reported: [], current: "") == builtIn + [""])
  }

  @Test func theMachinesDefaultAgentComesFirst() {
    #expect(AgentChoice.defaultFirst(["claude", "codex"], defaultAgent: "codex") == ["codex", "claude"])
    #expect(AgentChoice.defaultFirst(["claude", "codex"], defaultAgent: "opencode") == ["claude", "codex"])
    #expect(AgentChoice.defaultFirst(["claude", "codex"], defaultAgent: "") == ["claude", "codex"])
  }

  @Test func aChoiceWithNoAgentRunsTheMachinesFirst() {
    let unpicked = AgentChoice(model: "gpt-5.5-codex", effort: "high")
    #expect(unpicked.resolved(in: ["codex", "claude"]) == AgentChoice(agent: "codex", model: "gpt-5.5-codex", effort: "high"))
    #expect(AgentChoice(agent: "claude").resolved(in: ["codex", "claude"]).agent == "claude")
    #expect(unpicked.resolved(in: []) == unpicked)
  }
}

@Suite struct LocalAttachmentsTests {
  @Test func pathsGoAheadOfTheMessageAsBossdTypesThem() {
    #expect(LocalAttachments.message(paths: [], text: "hi") == "hi")
    #expect(LocalAttachments.message(paths: ["/tmp/a.png"], text: "") == "/tmp/a.png")
    #expect(
      LocalAttachments.message(paths: ["/Users/d/My Shot.png", "/tmp/b.log"], text: "Why does this fail?")
        == "/Users/d/My\\ Shot.png /tmp/b.log Why does this fail?")
  }
}
