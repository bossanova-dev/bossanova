import BossCore

/// Adding agents to a machine of the preview world.
extension FakeBackend {
  public func addableAgents(machineID: String) async throws -> [AddableAgent] {
    try mutate { w in
      let shown = w.addableAgents
      for i in shown.indices {
        guard case .installing(let percent) = shown[i].state else { continue }
        if percent < 62 {
          w.addableAgents[i].state = .installing(percent: 62)
        } else {
          w.addableAgents[i].state = .added
          w.add(AddedAgent(name: shown[i].name, title: shown[i].title), to: machineID)
        }
      }
      return w.addableAgents
    }
  }

  public func saveAgent(machineID: String, _ change: AgentChange) async throws -> String {
    switch change {
    case .install(let name):
      record("installAgent \(machineID) \(name)")
      return try mutate { w in
        guard let i = w.addableAgents.firstIndex(where: { $0.name == name }) else { throw BackendError(.notFound, "No such agent.") }
        w.addableAgents[i].state = .installing(percent: 0)
        return name
      }
    case .command(let title, let command):
      record("addAgent \(machineID) \(title) \(command)")
      let name = title.lowercased().replacing(" ", with: "-")
      return try mutate { w in
        w.add(AddedAgent(name: name, title: title == name ? "" : title), to: machineID)
        return name
      }
    case .key(let name, let variable, _):
      record("saveAgentKey \(machineID) \(name) \(variable)")
      return try read { _ in name }
    }
  }

  public func removeAgent(machineID: String, name: String) async throws {
    record("removeAgent \(machineID) \(name)")
    try mutate { w in
      w.machineSettings[machineID]?.addedAgents.removeAll { $0.name == name }
      if w.machineSettings[machineID]?.defaultAgent == name { w.machineSettings[machineID]?.defaultAgent = "claude" }
      if let i = w.addableAgents.firstIndex(where: { $0.name == name }) { w.addableAgents[i].state = .available }
    }
  }
}

extension FakeBackend.World {
  public mutating func add(_ agent: AddedAgent, to machineID: String) {
    var settings = machineSettings[machineID] ?? FakeBackend.defaultMachineSettings(for: machineID, in: self)
    settings.addedAgents.removeAll { $0.name == agent.name }
    settings.addedAgents.append(agent)
    machineSettings[machineID] = settings
  }
}

extension AddableAgent {
  /// The registry of the preview world.
  public static let preview = [
    AddableAgent(name: "cline", title: "Cline", summary: "Autonomous coding agent CLI", version: "3.8.1"),
    AddableAgent(name: "cursor", title: "Cursor", summary: "Cursor's coding agent", version: "2026.12.04", state: .commandOnly),
    AddableAgent(name: "gemini", title: "Gemini CLI", summary: "Google's official CLI for Gemini", version: "0.32.0"),
    AddableAgent(name: "github-copilot-cli", title: "GitHub Copilot", summary: "GitHub's AI pair programmer", version: "1.4.0"),
    AddableAgent(name: "goose", title: "Goose", summary: "A local, extensible, open source AI agent", version: "1.51.0"),
    AddableAgent(name: "mistral-vibe", title: "Mistral Vibe", summary: "Mistral's open-source coding assistant", version: "2.6.0"),
  ]
}
