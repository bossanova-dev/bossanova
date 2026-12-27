import BossApp
import BossClient
import BossCore
import SwiftUI

// Adding an agent to a machine, as the web's Add agent dialogs (services/web/src/features/daemons/
// components/AddAgentDialog.tsx). A key lives only in the key form's own state: it is cleared as it
// is sent, and is never shown, logged or recorded anywhere else.

/// The machine page's rows for its agents: the added ones, and the way to add more.
struct AddedAgentRows: View {
  let adder: AgentAdder
  let agents: [AddedAgent]
  let remove: (AddedAgent) -> Void

  var body: some View {
    ForEach(agents) { a in
      SettingsRow(a.title, description: "Added") {
        HStack(spacing: Scale.sp4) {
          Button("API key…") { adder.show(.key(a)) }.ghostButton().accessibilityLabel("\(a.title) API key")
          Button("Remove") { remove(a) }.pillButton().accessibilityLabel("Remove \(a.title)")
        }
      }
    }
    SettingsRow("More agents", description: "Goose, Gemini CLI, GitHub Copilot and more") {
      Button("Add agent…") { adder.show(.list) }.pillButton()
    }
  }
}

/// One step of adding an agent.
struct AddAgentSheet: View {
  let adder: AgentAdder
  let machine: String
  /// The app talks to this Mac's own daemon, so nothing travels.
  var isLocal = false
  let startSession: (AddedAgent) -> Void
  /// The step last shown, which stays up while the sheet closes.
  @State var last: AgentAdder.Step?

  var body: some View {
    Group {
      switch adder.step ?? last {
      case .list: AddAgentList(adder: adder, machine: machine)
      case .installing(let name): AddAgentProgress(adder: adder, name: name)
      case .command(let name): AddAgentCommand(adder: adder, machine: machine, name: name)
      case .ready(let agent): AddAgentKey(adder: adder, machine: machine, agent: agent, isNew: true, isLocal: isLocal, startSession: startSession)
      case .key(let agent): AddAgentKey(adder: adder, machine: machine, agent: agent, isNew: false, isLocal: isLocal, startSession: startSession)
      case nil: EmptyView()
      }
    }
    .frame(width: 520)
    .onChange(of: adder.step, initial: true) { _, step in if let step { last = step } }
  }
}

/// A step's frame: its title, what it holds, what went wrong and its buttons.
struct AddAgentFrame<Content: View, Buttons: View>: View {
  let title: String
  var error: String?
  @ViewBuilder let content: Content
  @ViewBuilder let buttons: Buttons

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp16) {
      Text(title).font(.headline).foregroundStyle(Palette.title).accessibilityAddTraits(.isHeader)
      content
      if let error, !error.isEmpty {
        Text(error).font(.system(size: Scale.fsMini)).foregroundStyle(Color.bossDanger).fixedSize(horizontal: false, vertical: true)
      }
      HStack(spacing: Scale.sp8) { buttons }.frame(maxWidth: .infinity, alignment: .trailing)
    }
    .padding(20)
  }
}

/// A step's quiet words.
struct AddAgentNote: View {
  let text: String

  var body: some View {
    Text(text).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
  }
}

struct AddAgentList: View {
  let adder: AgentAdder
  let machine: String
  @State var query = ""
  @FocusState var isSearching: Bool

  var body: some View {
    AddAgentFrame(title: "Add an agent to \(machine)", error: adder.error) {
      TextField("Search agents…", text: $query).labelsHidden().accessibilityLabel("Search agents").focused($isSearching)
        .settingsField(width: nil, isFocused: isSearching)
      if let agents = adder.agents {
        let shown = agents.filter { $0.matches(query) }
        if shown.isEmpty { AddAgentNote(text: "No agent matches “\(query)”.") }
        ScrollView {
          VStack(spacing: 0) {
            ForEach(shown) { a in
              AddAgentRow(agent: a) { Task { await adder.pick(a) } }
                .overlay(alignment: .top) { if a.id != shown.first?.id { Rectangle().fill(Palette.hairline).frame(height: 1) } }
            }
          }
        }
        .frame(maxHeight: 380)
        .fixedSize(horizontal: false, vertical: shown.count < 7)
      } else if adder.error == nil {
        AddAgentNote(text: "Loading agents…")
      }
    } buttons: {
      Button("Add one by its command…") { adder.show(.command("")) }.ghostButton()
      Spacer()
      Button("Close") { adder.step = nil }.pillButton().keyboardShortcut(.cancelAction)
    }
    .task { await adder.load() }
    .onAppear { isSearching = true }
  }
}

struct AddAgentRow: View {
  let agent: AddableAgent
  let add: () -> Void

  var body: some View {
    HStack(spacing: Scale.sp12) {
      SettingsRowText(title: { Text(agent.title) }, description: agent.summary)
      switch agent.state {
      case .added: SettingsValue(text: "Added")
      case .installing(let percent): button("\(percent)%")
      default: button("Add")
      }
    }
    .padding(.vertical, Scale.sp10)
  }

  func button(_ words: String) -> some View {
    Button(words, action: add).pillButton(small: true).accessibilityLabel("Add \(agent.title)")
  }
}

struct AddAgentProgress: View {
  let adder: AgentAdder
  let name: String

  var body: some View {
    let agent = adder.agent(name)
    let title = agent?.title ?? AgentChoice.agentLabel(name)
    if case .failed(let why) = agent?.state {
      AddAgentFrame(title: "Add \(title)", error: why) {
        EmptyView()
      } buttons: {
        Button("Back") { adder.show(.list) }.pillButton().keyboardShortcut(.cancelAction)
        Button("Try again") { Task { await adder.install(name) } }.pillButton(.accent).keyboardShortcut(.defaultAction)
      }
    } else {
      AddAgentFrame(title: "Add \(title)") {
        AddAgentNote(text: "Downloading \([title, agent?.version ?? ""].filter { !$0.isEmpty }.joined(separator: " "))…")
        ProgressView(value: Double(percent(agent)), total: 100).tint(Token.accent).accessibilityLabel("Downloading \(title)")
        AddAgentNote(text: "You can close this. \(title) shows up in the agent menu when it is ready.")
      } buttons: {
        Button("Close") { adder.step = nil }.pillButton().keyboardShortcut(.cancelAction)
      }
    }
  }

  func percent(_ agent: AddableAgent?) -> Int {
    if case .installing(let percent) = agent?.state { percent } else { 0 }
  }
}

struct AddAgentCommand: View {
  let adder: AgentAdder
  let machine: String
  @State var name: String
  @State var command = ""

  init(adder: AgentAdder, machine: String, name: String) {
    self.adder = adder
    self.machine = machine
    _name = State(initialValue: name)
  }

  var body: some View {
    AddAgentFrame(title: "Add an agent by its command", error: adder.error) {
      AddAgentField(title: "Name") {
        TextField("Name", text: $name, prompt: Text("my-agent").foregroundStyle(Palette.tertiary)).labelsHidden().accessibilityLabel("Name").settingsField(width: nil)
      }
      AddAgentField(title: "Command") {
        TextField("Command", text: $command, prompt: Text("my-agent acp").foregroundStyle(Palette.tertiary)).labelsHidden().accessibilityLabel("Command")
          .font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField(width: nil)
      }
      AddAgentNote(text: "For an agent already installed on \(machine) that speaks the Agent Client Protocol.")
    } buttons: {
      Button("Cancel") { adder.step = nil }.pillButton().keyboardShortcut(.cancelAction)
      Button("Add agent") { Task { await adder.add(name: name, command: command) } }
        .pillButton(.accent).keyboardShortcut(.defaultAction).disabled(adder.isBusy)
    }
  }
}

struct AddAgentField<Field: View>: View {
  let title: String
  @ViewBuilder let field: Field

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      Text(title).font(.system(size: Scale.fsSmall, weight: .medium)).foregroundStyle(Palette.title)
      field
    }
  }
}

/// A new agent's key, if it needs one, or another key for one added before.
struct AddAgentKey: View {
  let adder: AgentAdder
  let machine: String
  let agent: AddedAgent
  let isNew: Bool
  let isLocal: Bool
  let startSession: (AddedAgent) -> Void
  @State var variable = ""
  @State var secret = ""

  var body: some View {
    AddAgentFrame(title: isNew ? "\(agent.title) is ready" : "API key for \(agent.title)", error: adder.error) {
      AddAgentNote(
        text: isNew
          ? "Start a session with it now, or give it a key first if it needs one."
          : "\(agent.title) uses it from its next chat. A key saved under the same name is replaced.")
      AddAgentField(title: isNew ? "API key (optional)" : "API key") {
        HStack(spacing: Scale.sp8) {
          TextField("Key name", text: $variable, prompt: Text(verbatim: "OPENAI_API_KEY").foregroundStyle(Palette.tertiary)).labelsHidden().accessibilityLabel("Key name")
            .font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField(width: nil)
          SecureField(text: $secret, prompt: Text("")) { Text("Key") }.labelsHidden().accessibilityLabel("Key").settingsField(width: nil)
        }
      }
      AddAgentNote(text: isLocal ? "Kept only on this Mac." : "Encrypted on this device for \(machine), and kept only there.")
    } buttons: {
      if isNew {
        Button("Done") { save { adder.step = nil } }.pillButton().keyboardShortcut(.cancelAction).disabled(adder.isBusy)
        Button("New session with \(agent.title)") { save { startSession(agent) } }
          .pillButton(.accent).keyboardShortcut(.defaultAction).disabled(adder.isBusy)
      } else {
        Button("Cancel") { adder.step = nil }.pillButton().keyboardShortcut(.cancelAction)
        Button("Save key") { save { adder.step = nil } }.pillButton(.accent).keyboardShortcut(.defaultAction).disabled(adder.isBusy)
      }
    }
  }

  func save(then done: @escaping () -> Void) {
    guard adder.accepts(variable: variable, value: secret, for: agent) else { return }
    let value = secret
    secret = ""
    Task { if await adder.saveKey(for: agent, variable: variable, value: value) { done() } }
  }
}
