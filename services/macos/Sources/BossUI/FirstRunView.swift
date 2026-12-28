import BossApp
import BossCore
import SwiftUI

/// The first launch, over the whole window: hello, an agent when this Mac has none ready, a
/// project, and its first task, which opens as the app's first session. Any of it can be skipped.
public struct FirstRunView: View {
  let model: AppModel
  @State var run: FirstRun
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  public init(model: AppModel) { self.init(run: FirstRun(model: model)) }

  init(run: FirstRun) {
    model = run.model
    _run = State(initialValue: run)
  }

  public var body: some View {
    VStack(spacing: 0) {
      top
      GeometryReader { space in
        ScrollView {
          Group {
            switch run.step {
            case .welcome: FirstRunWelcome(model: model) { Task { await run.begin() } }
            case .recovery: recovery
            case .agents: agents
            case .project: FirstRunProject(run: run)
            case .task: FirstRunTask(run: run)
            }
          }
          .frame(maxWidth: 600)
          .padding(.horizontal, Scale.sp24)
          .padding(.vertical, Scale.sp16)
          .frame(maxWidth: .infinity, minHeight: space.size.height)
          .id(run.step)
          .transition(reduceMotion ? .opacity : .asymmetric(insertion: .offset(y: 16).combined(with: .opacity), removal: .opacity))
        }
        .scrollBounceBehavior(.basedOnSize)
      }
      StepDots(steps: run.steps, current: run.step)
        .opacity(run.step == .welcome ? 0 : 1)
        .padding(.vertical, Scale.sp20)
    }
    .animation(.smooth(duration: 0.4), value: run.step)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Palette.content)
    .ignoresSafeArea(.container, edges: .top)
    .task { await run.look() }
    // A slow first look can end after the person has moved on; with nothing left to do, so do they.
    .onChange(of: run.shelf.states == nil) {
      if run.step == .agents, run.shelf.isReady { run.next() }
    }
    // Signing in finishes in the browser; when it lands, the welcome has its answer.
    .onChange(of: model.account?.isSignedIn == true) { _, isSignedIn in
      if isSignedIn { Task { await run.begin() } }
    }
  }

  /// Back, beside the window's own buttons, and the way out.
  var top: some View {
    HStack {
      if run.step != .welcome {
        Button { run.back() } label: { Label("Back", web: .left) }
          .quietLink()
          .keyboardShortcut("[")
          .disabled(run.isStarting || run.readying != nil)
      }
      Spacer()
      if !model.isCloudOnly {
        Button("Skip setup") { run.finish() }.quietLink().disabled(run.isStarting)
      }
    }
    .padding(.leading, 88)
    .padding(.trailing, Scale.sp20)
    .frame(height: 44)
  }

  var agents: some View {
    VStack(spacing: Scale.sp24) {
      FirstRunAgents(shelf: run.shelf, model: model)
      if run.shelf.states != nil {
        Button("Continue") { run.next() }.firstRunButton().keyboardShortcut(run.shelf.signingIn == nil ? .defaultAction : nil)
          .disabled(!run.shelf.isReady)
      }
    }
  }

  var recovery: some View {
    VStack(spacing: Scale.sp24) {
      RecoveryPhraseSetupView(setup: run.recovery).frame(maxWidth: 520)
      switch run.recovery.phase {
      case .saving: EmptyView()
      case .done: Button("Continue") { run.next() }.firstRunButton().keyboardShortcut(.defaultAction)
      default:
        Button("Not now") {
          run.recovery.forget()
          run.next()
        }
        .quietLink()
      }
    }
  }
}

struct StepDots: View {
  let steps: [FirstRun.Step]
  let current: FirstRun.Step

  var body: some View {
    let steps = steps.filter { $0 != .welcome }
    HStack(spacing: Scale.sp6) {
      ForEach(steps, id: \.self) { s in
        Capsule()
          .fill(s == current ? Color.bossAccent : Palette.secondary.opacity(0.3))
          .frame(width: s == current ? 18 : 6, height: 6)
      }
    }
    .accessibilityElement()
    .accessibilityLabel("Step \((steps.firstIndex(of: current) ?? 0) + 1) of \(steps.count)")
  }
}
