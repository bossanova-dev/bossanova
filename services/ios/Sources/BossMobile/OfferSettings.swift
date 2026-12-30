import BossApp
import BossCore
import SwiftUI

/// A repository's rules for merging without asking, as on the web (RepoMergeRulesSection.tsx). Each
/// change starts at once, apart from the page's Save.
struct MergeRulesSection: View {
  @Binding var settings: RepoSettings
  let now: Date
  let openSession: (String) -> Void
  let change: (MergeRuleChange) -> Void
  @State private var isEditing = false
  @State private var text = ""

  var body: some View {
    Section {
      if let rules = settings.mergeRules { rows(rules) }
      SetToggle("Merge Dependabot updates", "Merges Dependabot pull requests once checks pass", isOn: $settings.canAutoMergeDependabot)
    } header: {
      CardTitle("Merges without you")
    } footer: { if settings.mergeRules != nil { FootNote(MergeRules.sectionNote) } }
  }

  @ViewBuilder func rows(_ rules: MergeRules) -> some View {
    let isLocked = !rules.changeSessionID.isEmpty
    if isLocked {
      SetRow("A change waits for its pull request", "What is below counts until you merge it.") {
        Button("Open session") { openSession(rules.changeSessionID) }.buttonStyle(.pill)
      }
    }
    ForEach(rules.rules) { rule in
      Group {
        if rule.pausedAt != nil {
          SetRow(rule.title, rule.history(now: now)) {
            Button("Resume") { change(.resume(rule.id)) }.buttonStyle(.pill).accessibilityLabel("Resume \(rule.title)")
          }
        } else {
          SetToggle(rule.title, rule.history(now: now), isOn: Binding(get: { true }, set: { _ in change(.remove(rule.id)) }))
        }
      }
      .disabled(isLocked)
    }
    if rules.rules.isEmpty {
      RowWords(title: "No rules yet", detail: "Merge 20 pull requests of one kind as they are, and Bossanova suggests one.")
    }
    SetRow("Always ask me", rules.alwaysAskWords) {
      Button("Edit") { (text, isEditing) = (rules.alwaysAskText, true) }
        .buttonStyle(.pill)
        .accessibilityLabel("Edit what to always ask about")
    }
    .disabled(isLocked)
    .phoneSheet(isPresented: $isEditing, detents: [.medium, .large]) { form(rules) }
  }

  func form(_ rules: MergeRules) -> some View {
    SheetFrame(title: "Always ask me") {
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp14) {
          Text("One file or folder on each line. A folder ends in “/”.").foregroundStyle(Palette.secondary)
          TextField("Files and folders", text: $text, prompt: Text(verbatim: "billing/"), axis: .vertical)
            .lineLimit(4...12)
            .font(.system(.body, design: .monospaced))
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .padding(Scale.sp16)
            .card()
            .accessibilityLabel("Files and folders to always ask about, one on each line")
          Button("Open the pull request") {
            isEditing = false
            change(.alwaysAsk(MergeRules.paths(in: text)))
          }
          .buttonStyle(.widePrimary)
          .disabled(MergeRules.paths(in: text) == rules.alwaysAskPaths)
        }
        .font(Face.body)
        .padding(Phone.gutter)
      }
    }
  }
}

/// How a repository's pull requests from other tools are looked after (RepoLookAfterSection.tsx).
struct LookAfterSection: View {
  @Binding var value: LookAfter

  var body: some View {
    Section {
      SetToggle("Look after my pull requests", value.which, isOn: $value.isOn)
      Group {
        SetToggle("Fix checks and conflicts", "Pushes to the pull request’s branch.", isOn: $value.shouldFix)
        SetToggle("Write a review page", "An agent that didn’t write the change checks it.", isOn: $value.shouldReview)
        SetPicker("Drafts", "Reviewed only once they are ready for review.", selection: $value.includesDrafts, options: LookAfter.draftOptions)
      }
      .disabled(!value.isOn)
      SetToggle("Teammates’ pull requests", "Review page only. Never pushes to their branch.", isOn: $value.reviewsTeammates)
        .disabled(!value.canReviewTeammates)
    } header: {
      CardTitle("Opened outside Bossanova")
    } footer: { FootNote(LookAfter.sectionNote) }
  }
}

/// When a computer offers to build tickets with what is left (DaemonPlanLeftSection.tsx).
struct PlanLeftSection: View {
  @Binding var value: PlanLeftSettings

  var body: some View {
    Section {
      SetToggle("Ask me before a weekly reset", "Offers to build planned tickets with what would expire", isOn: $value.isOn)
      if value.isOn {
        SetPicker("Always keep", "Stops here, whatever is running", selection: $value.keepPercent, options: value.keepOptions)
        SetPicker("Ask", "Before the limit starts again", selection: $value.startSeconds, options: value.startOptions)
        SetPicker(
          "Pull requests waiting for you", "Starts nothing while there are more than this", selection: $value.maxWaitingPRs, options: value.waitingOptions)
      }
    } header: {
      CardTitle("Use what’s left")
    } footer: { FootNote(PlanLeftSettings.sectionNote) }
  }
}
