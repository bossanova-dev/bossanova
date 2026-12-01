import Testing

@testable import BossCore

/// After services/web/src/features/sessions/lib/agentModels.test.ts (modelGroups, effortGroups).
@Suite struct PickGroupsTests {
  let claude = [
    AgentModel(id: "", displayName: "Default", detail: "The opus[1m] model", supportedEfforts: [], defaultEffort: "", isDefault: true),
    AgentModel(id: "fable", displayName: "Fable", detail: "The newest Fable model", supportedEfforts: [], defaultEffort: "", isDefault: false),
    AgentModel(id: "opus", displayName: "Opus", detail: "", supportedEfforts: [], defaultEffort: "", isDefault: false),
    AgentModel(id: "sonnet", displayName: "Sonnet", detail: "", supportedEfforts: [], defaultEffort: "", isDefault: false),
  ]

  func values(_ models: [AgentModel], _ query: String) -> [String] {
    PickGroups.models(agent: "claude", models, query: query).flatMap { $0.rows.map(\.value) }
  }

  @Test func defaultThenTheAgentsModelsUnderItsHeading() {
    let groups = PickGroups.models(agent: "claude", claude, query: "")
    #expect(values(claude, "") == ["", "fable", "opus", "sonnet"])
    #expect(groups.map(\.label) == [nil, "Aliases"])
    #expect(groups[0].rows[0].detail == "The opus[1m] model")
  }

  @Test func theAgentsModelsReadInNameOrderUnderDefault() {
    let shuffled = [claude[3], claude[0], claude[2], claude[1]]
    #expect(values(shuffled, "") == ["", "fable", "opus", "sonnet"])
  }

  @Test func aTypedIDThatNamesNoRowIsOfferedAndFiltersTheRest() {
    #expect(values(claude, "claude-haiku") == ["claude-haiku"])
    #expect(values(claude, "son") == ["sonnet", "son"])
    #expect(values(claude, "opus") == ["opus"])
    #expect(values([], "") == [""])
    #expect(values([], "my-model") == ["my-model"])
  }

  @Test func effortsOfferDefaultThenEachEffortWithTheModelsOwnMarked() {
    let rows = PickGroups.efforts(["low", "high"], defaultEffort: "high", query: "").flatMap(\.rows)
    #expect(rows.map(\.value) == ["", "low", "high"], "efforts keep their own order, not the alphabet's")
    #expect(rows.map(\.detail) == ["high", "", "Model default"])
    #expect(PickGroups.efforts(["low"], defaultEffort: "", query: "lo").flatMap(\.rows).map(\.value) == ["low"])
  }
}
