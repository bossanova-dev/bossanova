import BossApp
import BossClient
import BossCore
import SwiftUI

// Adding an agent to a machine from the phone. A key lives only in the key form's own state: it is
// cleared as it is sent, and is never shown, logged or recorded anywhere else.

/// One step of adding an agent: the registry's list, a download, a command, or a key.
struct AddAgentSheet: View {
  let adder: AgentAdder
  let machine: String
  let startSession: (AddedAgent) -> Void
  /// The step last shown, which stays up while the sheet closes.
  @State private var last: AgentAdder.Step?

  var body: some View {
    step.onChange(of: adder.step, initial: true) { _, step in if let step { last = step } }
  }

  @ViewBuilder var step: some View {
    switch adder.step ?? last {
    case .list, nil: AddAgentList(adder: adder, machine: machine)
    case .installing(let name): AddAgentProgress(adder: adder, name: name)
    case .command(let name): AddAgentCommand(adder: adder, machine: machine, name: name)
    case .ready(let agent): AddAgentKey(adder: adder, machine: machine, agent: agent, isNew: true, startSession: startSession)
    case .key(let agent): AddAgentKey(adder: adder, machine: machine, agent: agent, isNew: false, startSession: startSession)
    }
  }
}

private struct AddAgentList: View {
  let adder: AgentAdder
  let machine: String
  @State private var query = ""

  var body: some View {
    SheetFrame(title: "Add agent") {
      TokenForm {
        if let error = adder.error { ErrorNote(error) }
        if let agents = adder.agents {
          let shown = agents.filter { $0.matches(query) }
          if shown.isEmpty { ListNote(text: "No agents match.") }
          if !shown.isEmpty { Section(titled: "For \(machine)") { ForEach(shown) { row($0) } } }
        } else if adder.error == nil {
          LoadingNote()
        }
        Section { RowButton("Add one by its command…") { adder.show(.command("")) } }
      }
      .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Search agents…")
      .autocorrectionDisabled()
    }
    .task { await adder.load() }
  }

  func row(_ agent: AddableAgent) -> some View {
    SetRow(agent.title, agent.summary) {
      switch agent.state {
      case .added: SetValue(text: "Added")
      case .installing(let percent): button("\(percent)%", agent)
      default: button("Add", agent)
      }
    }
  }

  func button(_ words: String, _ agent: AddableAgent) -> some View {
    Button(words) { Task { await adder.pick(agent) } }.buttonStyle(.pill).accessibilityLabel("Add \(agent.title)")
  }
}

private struct AddAgentProgress: View {
  let adder: AgentAdder
  let name: String

  var body: some View {
    let agent = adder.agent(name)
    let title = agent?.title ?? AgentChoice.agentLabel(name)
    SheetFrame(title: "Add \(title)") {
      TokenForm {
        if case .failed(let why) = agent?.state {
          ErrorNote(why)
          Section {
            RowButton("Try again") { Task { await adder.install(name) } }
            RowButton("Choose another agent") { adder.show(.list) }
          }
        } else {
          Section {
            VStack(alignment: .leading, spacing: Scale.sp12) {
              Text("Downloading \([title, agent?.version ?? ""].filter { !$0.isEmpty }.joined(separator: " "))…").foregroundStyle(Palette.title)
              ProgressView(value: Double(percent(agent)), total: 100).tint(Token.accent).accessibilityLabel("Downloading \(title)")
            }
            .padding(.vertical, Scale.sp6)
          } footer: { FootNote("You can close this. \(title) shows up in the agent menu when it is ready.") }
        }
      }
    }
  }

  func percent(_ agent: AddableAgent?) -> Int {
    if case .installing(let percent) = agent?.state { percent } else { 0 }
  }
}

private struct AddAgentCommand: View {
  let adder: AgentAdder
  let machine: String
  @State private var name: String
  @State private var command = ""

  init(adder: AgentAdder, machine: String, name: String) {
    self.adder = adder
    self.machine = machine
    _name = State(initialValue: name)
  }

  var body: some View {
    SheetFrame(title: "Add by command", isUnsaved: !command.isEmpty) {
      TokenForm {
        if let error = adder.error { ErrorNote(error) }
        Section {
          FieldRow(title: "Name", text: $name, prompt: "my-agent")
          FieldRow(title: "Command", text: $command, isMono: true, prompt: "my-agent acp")
        } footer: { FootNote("For an agent already installed on \(machine) that speaks the Agent Client Protocol.") }
      }
      .toolbar { SaveButton(title: "Add", isBusy: adder.isBusy) { Task { await adder.add(name: name, command: command) } } }
    }
  }
}

/// A new agent's key, if it needs one, or another key for one added before.
private struct AddAgentKey: View {
  let adder: AgentAdder
  let machine: String
  let agent: AddedAgent
  let isNew: Bool
  let startSession: (AddedAgent) -> Void
  @State private var variable = ""
  @State private var secret = ""

  var body: some View {
    SheetFrame(title: isNew ? "\(agent.title) is ready" : "API key", isUnsaved: !secret.isEmpty) {
      TokenForm {
        if let error = adder.error { ErrorNote(error) }
        Section {
          FieldRow(title: "Name", text: $variable, isMono: true, prompt: "OPENAI_API_KEY")
          FieldRow(title: "Key", text: $secret, isSecret: true)
        } header: {
          CardTitle(isNew ? "API key, if it needs one" : "For \(agent.title)")
        } footer: { FootNote("Encrypted on this iPhone for \(machine), and kept only there.") }
        if isNew {
          Section {
            Button("New session with \(agent.title)") { save { startSession(agent) } }.buttonStyle(.widePrimary).disabled(adder.isBusy)
              .listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
          }
        }
      }
      .toolbar { SaveButton(title: isNew ? "Done" : "Save", isBusy: adder.isBusy) { save { adder.step = nil } } }
    }
  }

  func save(then done: @escaping () -> Void) {
    guard adder.accepts(variable: variable, value: secret, for: agent) else { return }
    let value = secret
    secret = ""
    Task { if await adder.saveKey(for: agent, variable: variable, value: value) { done() } }
  }
}
