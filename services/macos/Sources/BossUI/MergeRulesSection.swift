import BossApp
import BossCore
import SwiftUI

/// A repository's rules for merging without asking (RepoMergeRulesSection.tsx). Each change starts
/// at once, apart from the page's Save.
struct MergeRulesSection: View {
  @Binding var settings: RepoSettings
  let now: Date
  var openSession: (String) -> Void = { _ in }
  var change: (MergeRuleChange) -> Void = { _ in }
  @State var isEditing = false
  @State var text = ""

  var body: some View {
    SettingsSection("Merges without you", note: settings.mergeRules == nil ? nil : MergeRules.sectionNote) {
      if let rules = settings.mergeRules { rows(rules) }
      SettingsRow("Merge Dependabot updates", description: "Merges Dependabot pull requests once checks pass") {
        SettingsToggle(label: "Merge Dependabot updates", isOn: $settings.canAutoMergeDependabot)
      }
    }
  }

  @ViewBuilder func rows(_ rules: MergeRules) -> some View {
    let isLocked = !rules.changeSessionID.isEmpty
    if isLocked {
      SettingsRow("A change waits for its pull request", description: "What is below counts until you merge it.") {
        Button("Open session") { openSession(rules.changeSessionID) }.pillButton(small: true)
      }
    }
    ForEach(rules.rules) { rule in
      SettingsRow(rule.title, description: rule.history(now: now)) {
        if rule.pausedAt != nil {
          HStack(spacing: Scale.sp8) {
            StatusMark(intent: .warning, label: "Paused")
            Button("Resume") { change(.resume(rule.id)) }.pillButton(small: true).accessibilityLabel("Resume \(rule.title)")
          }
        } else {
          SettingsToggle(label: rule.title, isOn: Binding(get: { true }, set: { _ in change(.remove(rule.id)) }))
        }
      }
      .disabled(isLocked)
    }
    if rules.rules.isEmpty {
      SettingsRow("No rules yet", description: "Merge 20 pull requests of one kind as they are, and Bossanova suggests one.") {}
    }
    SettingsRow("Always ask me", description: rules.alwaysAskWords) {
      Button("Edit") { (text, isEditing) = (rules.alwaysAskText, true) }
        .pillButton(small: true)
        .accessibilityLabel("Edit what to always ask about")
    }
    .disabled(isLocked)
    .tokenSheet(isPresented: $isEditing) { form(rules) }
  }

  func form(_ rules: MergeRules) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      Text("Always ask me").font(.title3.bold())
      Text("One file or folder on each line. A folder ends in “/”.").foregroundStyle(Palette.body)
      TextEditor(text: $text)
        .font(.system(size: Scale.fsSmall, design: .monospaced))
        .frame(height: 140)
        .overlay(RoundedRectangle(cornerRadius: Scale.rMd).strokeBorder(Token.border2))
        .accessibilityLabel("Files and folders to always ask about, one on each line")
      HStack {
        Spacer()
        Button("Cancel") { isEditing = false }.keyboardShortcut(.cancelAction)
        Button("Open the pull request") {
          isEditing = false
          change(.alwaysAsk(MergeRules.paths(in: text)))
        }
        .keyboardShortcut(.defaultAction)
        .disabled(MergeRules.paths(in: text) == rules.alwaysAskPaths)
      }
    }
    .padding(Scale.sp20)
    .frame(width: 440)
  }
}

/// How a repository's pull requests from other tools are looked after (RepoLookAfterSection.tsx).
struct LookAfterSection: View {
  @Binding var value: LookAfter

  var body: some View {
    SettingsSection("Opened outside Bossanova", note: LookAfter.sectionNote) {
      row("Look after my pull requests", value.which, $value.isOn)
      Group {
        row("Fix checks and conflicts", "Pushes to the pull request’s branch.", $value.shouldFix)
        row("Write a review page", "An agent that didn’t write the change checks it.", $value.shouldReview)
        SettingsRow("Drafts", description: "Reviewed only once they are ready for review.") {
          SettingsSelect(label: "Drafts", selection: $value.includesDrafts, options: LookAfter.draftOptions)
        }
      }
      .disabled(!value.isOn)
      row("Teammates’ pull requests", "Review page only. Never pushes to their branch.", $value.reviewsTeammates).disabled(!value.canReviewTeammates)
    }
  }

  func row(_ title: String, _ detail: String, _ on: Binding<Bool>) -> some View {
    SettingsRow(title, description: detail) { SettingsToggle(label: title, isOn: on) }
  }
}

/// When a computer offers to build tickets with what is left (DaemonPlanLeftSection.tsx).
struct PlanLeftSection: View {
  @Binding var value: PlanLeftSettings

  var body: some View {
    SettingsSection("Use what’s left", note: PlanLeftSettings.sectionNote) {
      SettingsRow("Ask me before a weekly reset", description: "Offers to build planned tickets with what would expire") {
        SettingsToggle(label: "Ask me before a weekly reset", isOn: $value.isOn)
      }
      if value.isOn {
        SettingsRow("Always keep", description: "Stops here, whatever is running") {
          SettingsSelect(label: "Always keep", selection: $value.keepPercent, options: value.keepOptions)
        }
        SettingsRow("Ask", description: "Before the limit starts again") {
          SettingsSelect(label: "Ask", selection: $value.startSeconds, options: value.startOptions)
        }
        SettingsRow("Pull requests waiting for you", description: "Starts nothing while there are more than this") {
          SettingsSelect(label: "Pull requests waiting for you", selection: $value.maxWaitingPRs, options: value.waitingOptions)
        }
      }
    }
  }
}
