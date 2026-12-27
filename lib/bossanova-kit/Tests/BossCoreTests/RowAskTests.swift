import Testing

@testable import BossCore

/// The Mac row's model: the kind, the line naming what is asked and the one action, per kind.
@Suite struct RowAskTests {
  static func session(_ attention: Attention, label: String = "", prState: String = "") -> Session {
    var s = Session(
      id: "s", title: "Session", prNumber: 7, prURL: "https://github.com/acme/web/pull/7", displayLabel: label,
      attention: attention)
    s.prState = prState
    return s
  }

  @Test(
    "A Needs you row names its kind and why, with one primary action @sessions.AC306106",
    arguments: [
      (AttentionKind.question, "Question", AskAction.answer),
      (.fix, "Fix", .openConflict),
      (.review, "Review", .openProof),
      (.merge, "Merge", .merge),
    ])
  func everyKindIsNamed(kind: AttentionKind, label: String, primary: AskAction) {
    let attention = Attention(
      kind: kind, sentence: "Why it asks", targetChatID: "c1", alertKey: kind == .fix ? "merge-conflict" : "",
      actions: [.answer, .merge])
    let ask = Self.session(attention, prState: kind == .fix ? "conflict" : "").ask
    #expect(ask?.kind.label == label)
    #expect(ask?.reason == "Why it asks")
    #expect(ask?.primary == primary)
  }

  @Test func aQuestionIsAnswered() {
    let ask = Self.session(
      Attention(kind: .question, sentence: "Keep the old flag?", targetChatID: "c1", actions: [.answer])
    ).ask
    #expect(ask?.kind.label == "Question")
    #expect(ask?.reason == "Keep the old flag?")
    #expect(ask?.primary == .answer)
  }

  @Test func aConflictOpensTheConflict() {
    let ask = Self.session(
      Attention(kind: .fix, sentence: "Conflicts with main", alertKey: "merge-conflict"), prState: "conflict"
    ).ask
    #expect(ask?.kind.label == "Fix")
    #expect(ask?.reason == "Conflicts with main")
    #expect(ask?.primary == .openConflict)
  }

  @Test func theGitHubActionsOpenThePullRequestsPages() {
    let s = Self.session(Attention(kind: .fix))
    #expect(s.page(for: .openConflict)?.absoluteString == "https://github.com/acme/web/pull/7/conflicts")
    #expect(s.page(for: .openChecks)?.absoluteString == "https://github.com/acme/web/pull/7/checks")
    #expect(s.page(for: .merge) == nil)
  }

  @Test func aReviewOpensTheProof() {
    let ask = Self.session(Attention(kind: .review, sentence: "UI change")).ask
    #expect(ask?.kind.label == "Review")
    #expect(ask?.primary == .openProof)
  }

  @Test func aMergeIsOfferedOnlyWhenTheSessionListsIt() {
    let listed = Self.session(Attention(kind: .merge, sentence: "3 checks passed, ready to merge", actions: [.merge]))
    #expect(listed.ask?.kind.label == "Merge")
    #expect(listed.ask?.primary == .merge)
    let unlisted = Self.session(Attention(kind: .merge, sentence: "3 checks passed, ready to merge"))
    #expect(unlisted.ask?.primary == .openProof)
    #expect(unlisted.ask?.secondary.contains(.merge) == false)
  }

  @Test func aMergedSessionOffersNoMergeAgain() {
    let ask = Self.session(Attention(kind: .merge, actions: [.merge]), label: "✓ merged").ask
    #expect(ask?.primary != .merge)
  }

  @Test func nothingIsAskedWhileWorkingOrMerging() {
    #expect(Self.session(Attention(kind: .inProgress)).ask == nil)
    #expect(Self.session(Attention(kind: .merge, actions: [.merge]), label: "merging").ask == nil)
  }

  @Test func anOldDaemonsUnverifiedMergeReadsItsDetail() {
    let ask = Self.session(
      Attention(
        kind: .merge, sentence: "Ready to merge", isUnverified: true, statusDetail: "verify has not passed this head")
    ).ask
    #expect(ask?.reason == "verify has not passed this head")
  }

  @Test func aSealedSessionReadsItsPhraseUnlessItRepeatsTheKind() {
    let named = Self.session(Attention(kind: .fix, statusPhrase: "⨯ conflict")).ask
    #expect(named?.reason == "conflict")
    let repeats = Self.session(Attention(kind: .question, statusPhrase: "? question")).ask
    #expect(repeats?.reason == "")
  }

  @Test func aReasonThatOnlyQuotesTheMessageAboveItIsLeftOut() {
    let said = "**Backup finished.** I rechecked [every job](https://example.com/jobs).\n\n1. **Renew** the account"
    func beside(_ reason: String) -> String { RowAsk(kind: .question, reason: reason, primary: .reply, secondary: []).reason(beside: said) }
    #expect(beside("“**Backup finished.** I rechecked every job. 1. **Renew …”") == "")
    #expect(beside("“Backup finished. I rechecked every job. 1. Ren…”") == "")
    #expect(beside("“Allow this command?”") == "“Allow this command?”")
  }
}

/// Idle asks for nothing, so it never takes an ask's colour (BOS-3061).
@Suite struct IdleStatusTests {
  @Test(arguments: [DisplayIntent.warning, .danger, .unspecified])
  func idleIsNeutral(intent: DisplayIntent) {
    let session = Session(
      id: "s", title: "Idle one", repoDisplayName: "web", displayLabel: "idle", displayIntent: intent)
    #expect(session.status.intent == .muted)
  }

  @Test func catchUpPutsWhatActsHereLast() {
    let merge = RowAsk(kind: .merge, reason: "", primary: .openProof, secondary: [.github])
    #expect(merge.thumbActions { _ in true } == [.openProof, .merge])
    // One this phone may not merge still has its proof and its page.
    #expect(merge.thumbActions { $0 != .merge } == [.github, .openProof])
    let checks = RowAsk(kind: .fix, reason: "", primary: .github, secondary: [])
    #expect(checks.thumbActions { _ in true } == [.github, .sendToRepair])
    let conflict = RowAsk(kind: .fix, reason: "", primary: .openConflict, secondary: [.github])
    #expect(conflict.thumbActions { _ in true } == [.sendToRepair, .openConflict])
    #expect(checks.thumbActions { _ in false } == [.open])
  }
}
