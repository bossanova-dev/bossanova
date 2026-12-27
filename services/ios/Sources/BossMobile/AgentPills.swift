import BossApp
import BossClient
import BossCore
import Observation
import SwiftUI

/// The agents a machine offers and the chosen one's models.
@MainActor
@Observable
final class AgentOptions {
  var agents: [String] = []
  var models: [AgentModel] = []
  /// Every account on the machine, whichever agent it is for.
  var accounts: [AgentAccountInfo] = []

  /// A chat starts on the session's agent unless another is chosen.
  func load(session: Session, choice: Binding<AgentChoice>, backend: any BossBackend) async {
    agents = (try? await backend.agents(machineID: Self.machineID(session))) ?? []
    if choice.wrappedValue.agent.isEmpty, agents.contains(session.agentName) { choice.wrappedValue.agent = session.agentName }
  }

  func loadModels(session: Session, choice: AgentChoice, backend: any BossBackend) async {
    let name = choice.agent.isEmpty ? (session.agentName.isEmpty ? "claude" : session.agentName) : choice.agent
    models = (try? await backend.agentModels(machineID: Self.machineID(session), agent: name)) ?? []
  }

  static func machineID(_ s: Session) -> String { s.daemonID.isEmpty ? "local" : s.daemonID }
}

/// The agent, its model and its effort as pills, for a `Flow` to lay out beside any others. The agent
/// shows only where there is a choice.
struct AgentPills<Account: View>: View {
  @Binding var choice: AgentChoice
  let options: AgentOptions
  var fallbackAgent = ""
  /// The account to run the agent on, beside the agent it belongs to, where there is a choice.
  @ViewBuilder let account: Account

  var agentName: String { choice.agent.isEmpty ? (fallbackAgent.isEmpty ? (options.agents.first ?? "") : fallbackAgent) : choice.agent }

  var body: some View {
    let models = options.models
    let efforts = AgentChoice.efforts(models, model: choice.model)
      if options.agents.count > 1 {
        PickPill(
          title: AgentChoice.agentLabel(agentName), icon: .sparkle, heading: "Agent", selected: agentName,
          groups: { q in PickGroups.menu(options.agents.map { PickRow(value: $0, label: AgentChoice.agentLabel($0)) }.sortedByName(\.label), query: q) },
          pick: { choice = AgentChoice(agent: $0) })
      }
      account
      if !models.isEmpty {
        PickPill(
          title: AgentChoice.modelLabel(models, choice.model), icon: .layers, heading: "Model", prompt: "Search or type a model id…",
          selected: choice.model, groups: { q in PickGroups.models(agent: agentName, models, query: q) },
          pick: { choice = choice.with(model: $0, from: models) })
        if !efforts.efforts.isEmpty {
          PickPill(
            title: AgentChoice.effortLabel(choice.effort), icon: .bolt, heading: "Reasoning effort", selected: choice.effort,
            groups: { q in PickGroups.efforts(efforts.efforts, defaultEffort: efforts.defaultEffort, query: q) },
            pick: { choice.effort = $0 })
        }
      }
  }
}

extension AgentPills where Account == EmptyView {
  init(choice: Binding<AgentChoice>, options: AgentOptions, fallbackAgent: String = "") {
    self.init(choice: choice, options: options, fallbackAgent: fallbackAgent) { EmptyView() }
  }
}

/// A composer's pill: its value, which opens a searchable list of the others.
struct PickPill: View {
  let title: String
  let icon: WebIconName
  let heading: String
  var prompt = "Search…"
  let selected: String?
  let groups: (String) -> [PickGroup]
  let pick: (String) -> Void
  /// Set where the search is looked up elsewhere as its words change.
  var query: Binding<String>?
  @State private var isShown = false

  var body: some View {
    Button { isShown = true } label: {
      PillLabel(title: title, icon: icon)
    }
    .buttonStyle(.pill)
    .accessibilityLabel("\(heading), \(title)")
    .phoneSheet(isPresented: $isShown) {
      PickSheet(heading: heading, prompt: prompt, selected: selected, groups: groups, pick: pick, outer: query)
    }
  }
}

struct PillLabel<Extra: View>: View {
  let title: String
  let icon: WebIconName
  /// What a pill says after its value.
  @ViewBuilder let extra: Extra

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Image(web: icon, size: Scale.iconLg).foregroundStyle(Palette.secondary)
      Text(title).lineLimit(1)
      extra
      Image(web: .caret, size: Scale.iconMd).foregroundStyle(Palette.tertiary)
    }
  }
}

extension PillLabel where Extra == EmptyView {
  init(title: String, icon: WebIconName) { self.init(title: title, icon: icon) { EmptyView() } }
}

struct PickSheet: View {
  let heading: String
  let prompt: String
  let selected: String?
  let groups: (String) -> [PickGroup]
  let pick: (String) -> Void
  let outer: Binding<String>?
  @State private var words = ""
  @Environment(\.dismiss) private var dismiss

  var query: Binding<String> { outer ?? $words }
  /// A handful of rows needs no search, unless the search is how a value is typed or looked up.
  var isSearchable: Bool { outer != nil || prompt != "Search…" || !words.isEmpty || groups("").reduce(0) { $0 + $1.rows.count } > 7 }

  var body: some View {
    let shown = groups(query.wrappedValue)
    SheetFrame(title: heading) {
      TokenForm {
        ForEach(Array(shown.enumerated()), id: \.offset) { _, g in
          Section(titled: g.label ?? "") {
            ForEach(g.rows) { r in
              Button {
                pick(r.value)
                dismiss()
              } label: {
                HStack(spacing: Scale.sp10) {
                  VStack(alignment: .leading, spacing: Scale.sp2) {
                    Text(r.label).font(Face.body).foregroundStyle(Palette.title).lineLimit(2)
                    if !r.detail.isEmpty { Text(r.detail).font(Face.mini).foregroundStyle(Palette.secondary).lineLimit(2) }
                  }
                  Spacer()
                  if r.value == selected { Image(web: .check, size: Scale.iconLg).foregroundStyle(Token.accentTint) }
                }
                .contentShape(Rectangle())
              }
              .disabled(!r.isEnabled)
              .accessibilityAddTraits(r.value == selected ? .isSelected : [])
            }
          }
        }
        if shown.allSatisfy(\.rows.isEmpty) {
          ListNote(text: query.wrappedValue.isEmpty ? "Nothing to choose here" : "No matches")
        }
      }
      .modifier(PickSearch(isOn: isSearchable, text: query, prompt: prompt))
    }
  }
}

/// The search over a sheet of choices, where there is one.
struct PickSearch: ViewModifier {
  let isOn: Bool
  @Binding var text: String
  let prompt: String

  func body(content: Content) -> some View {
    if isOn {
      content
        .searchable(text: $text, placement: .navigationBarDrawer(displayMode: .always), prompt: prompt)
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)
    } else {
      content
    }
  }
}
