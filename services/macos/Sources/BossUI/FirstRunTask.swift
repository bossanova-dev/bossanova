import BossApp
import BossCore
import SwiftUI

/// The first task: a suggestion or the person's own words, and the agent that gets it.
struct FirstRunTask: View {
  @Bindable var run: FirstRun
  @FocusState var isTyping: Bool
  @State var selection: TextSelection?

  var body: some View {
    let agent = run.agent
    VStack(spacing: Scale.sp24) {
      FirstRunHeading(
        title: run.isNew ? "What shall we make?" : "What should \(agent?.label ?? "your agent") do first?",
        detail: run.isNew ? "Say it in your own words, or start from one of these." : "In \(run.project?.displayName ?? "your project"). Say it in your own words, or start from one of these.")
      VStack(alignment: .leading, spacing: Scale.sp14) {
        HStack(spacing: Scale.sp8) {
          ForEach(run.suggestions) { s in
            Button(s.title) {
              run.task = s.task
              isTyping = true
              toEnd()
            }
            .pillButton(run.task == s.task ? .accent : .plain)
          }
        }
        VStack(alignment: .leading, spacing: Scale.sp8) {
          TextField("Task", text: $run.task, selection: $selection, prompt: Text(run.isNew ? "A page that…" : "Fix the…").foregroundStyle(Palette.secondary), axis: .vertical)
            .textFieldStyle(.plain)
            .font(.system(size: Scale.fsLarge))
            .foregroundStyle(Palette.title)
            .lineLimit(3...8)
            .frame(minHeight: 84, alignment: .topLeading)
            .focused($isTyping)
            .startsLineOnShiftReturn()
            .onSubmit {
              toEnd()
              Task { await run.start() }
            }
          HStack(spacing: Scale.sp6) {
            ForEach(run.shelf.ready) { a in
              AgentChip(agent: a, isPicked: a == agent, isAlone: run.shelf.ready.count == 1) { run.agentID = a.id }
            }
            Spacer(minLength: 0)
          }
        }
        .padding(Scale.sp16)
        .replyCard()
        .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(isTyping ? Token.accent : Token.cardRing, lineWidth: 1))
        HStack(spacing: Scale.sp10) {
          SettingsToggle(label: "Tell me when it needs me", isOn: $run.tellsMe)
          Text("Tell me when it needs me").font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.body)
            .onTapGesture { run.tellsMe.toggle() }
            .accessibilityHidden(true)
        }
        if run.asksTrust {
          Text(trustWords)
            .font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
        }
        if let error = run.startError {
          Text(error).font(.system(size: Scale.fsSmall)).foregroundStyle(Color.bossDanger).textSelection(.enabled)
            .fixedSize(horizontal: false, vertical: true)
        }
      }
      .frame(maxWidth: 560)
      Button(run.isStarting ? "Starting…" : run.asksTrust ? "Trust and Start" : "Start") { Task { await run.start() } }
        .firstRunButton()
        .disabled(run.isStarting || run.task.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }
    .onAppear { isTyping = true }
    .onChange(of: isTyping) { if isTyping { toEnd() } }
  }

  /// A field takes the keyboard with all its words selected, which the next key would wipe.
  func toEnd() {
    Task { selection = TextSelection(insertionPoint: run.task.endIndex) }
  }
}

/// An agent to give the task to.
struct AgentChip: View {
  let agent: AgentShelf.Agent
  let isPicked: Bool
  let isAlone: Bool
  let pick: () -> Void

  var body: some View {
    Button(action: pick) {
      HStack(spacing: Scale.sp6) {
        AgentMark(agent: agent.id, size: 14)
        Text(agent.label).font(.system(size: Scale.fsSmall, weight: .medium)).foregroundStyle(isPicked ? Palette.title : Palette.secondary)
      }
      .padding(.horizontal, isAlone ? 0 : Scale.sp10)
      .frame(height: 28)
      .background(Capsule().fill(isPicked && !isAlone ? Token.chipFill : .clear))
      .contentShape(Capsule())
    }
    .buttonStyle(.plain)
    .disabled(isAlone)
    .accessibilityAddTraits(isPicked ? .isSelected : [])
  }
}

/// What pressing "Trust and Start" agrees to.
let trustWords = "This project can bring settings of its own, and those can run programs on your Mac. Start here if you trust where it came from."
