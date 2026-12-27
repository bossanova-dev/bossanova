import Foundation
import Testing

@testable import BossCore

@Suite struct FacetsTests {
  let a = Session(
    id: "a", title: "a", repoOriginURL: "git@github.com:acme/web.git", prNumber: 1, prAddedLines: 10,
    agentName: "claude", hasActiveChat: true, labels: [SessionLabel(id: "1", name: "ui", color: "#fff")])
  let b = Session(
    id: "b", title: "b", repoOriginURL: "https://github.com/acme/api", prNumber: 2, prAddedLines: 2000,
    agentName: "codex", attention: Attention(kind: .question))
  let c = Session(id: "c", title: "c", repoOriginURL: "https://github.com/acme/web", agentName: "claude")

  @Test func withinAFacetAnyValueAcrossFacetsEvery() {
    var f = FacetFilter()
    f.toggle(.repository, "github.com/acme/web")
    #expect([a, b, c].filter(f.matches).map(\.id) == ["a", "c"])
    f.toggle(.status, "working")
    #expect([a, b, c].filter(f.matches).map(\.id) == ["a"])
    f.toggle(.status, "idle")
    #expect([a, b, c].filter(f.matches).map(\.id) == ["a", "c"])
  }

  @Test func negationExcludesAndUntogglingClearsIt() {
    var f = FacetFilter()
    f.toggle(.agent, "claude")
    f.setNegated(.agent, true)
    #expect([a, b, c].filter(f.matches).map(\.id) == ["b"])
    f.toggle(.agent, "claude")
    #expect(f.isEmpty && f.negated.isEmpty)
    f.toggle(.size, "l")
    f.setNegated(.size, true)
    #expect(f.negated.isEmpty)
  }

  @Test func optionsAreAlphabeticalExceptScales() {
    #expect(SessionFacet.agent.options(in: [b, a]) == ["claude", "codex"])
    #expect(SessionFacet.status.options(in: [c, a, b]) == ["needs", "working", "idle"])
    #expect(SessionFacet.size.options(in: [b, a]) == ["s", "l"])
    let names = ["github.com/acme/web": "Web", "github.com/acme/api": "api"]
    #expect(SessionFacet.repository.options(in: [a, b], names: names) == ["github.com/acme/api", "github.com/acme/web"])
    #expect(SessionFacet.menuOrder.first == .agent)
  }

  @Test func repositoryKeysNormaliseOrigins() {
    #expect(Repository.key(originURL: "git@github.com:Acme/Web.git") == "github.com/acme/web")
    #expect(Repository.key(originURL: "https://github.com/acme/web") == "github.com/acme/web")
  }
}

@Suite struct OriginKeyTests {
  /// The cases of the web's repoOrigin.test.ts, which mirrors bosso's normalizer.
  @Test func matchesTheWebNormalizer() {
    let cases: [(String, String)] = [
      ("https://github.com/Acme/Web.git", "github.com/acme/web"),
      ("git@github.com:acme/web.git", "github.com/acme/web"),
      ("ssh://git@github.com/acme/web", "github.com/acme/web"),
      ("git://github.com/acme/web/", "github.com/acme/web"),
      ("github.com/acme/web.git/", "github.com/acme/web"),
      ("https://host/acme/a@b", "host/acme/a@b"),
      ("", ""),
    ]
    for (input, want) in cases { #expect(Repository.key(originURL: input) == want, "\(input)") }
  }
}

@Suite struct QuickFilterTests {
  @Test func targetsRoundTripInTheWebsKeyOrder() throws {
    let q = QuickSelection(organization: "org 1", repository: "github.com/acme/web")
    #expect(q.target == "quick:org=org+1&repo=github.com%2Facme%2Fweb")
    #expect(QuickSelection(target: try #require(q.target)) == q)
    #expect(QuickSelection().target == nil)
    #expect(QuickSelection(target: "builtin:needs") == nil)
    #expect(BuiltinView(target: "builtin:needs") == .needs)
  }

  @Test func picksCombine() {
    let a = Session(id: "a", title: "", repoOriginURL: "https://github.com/acme/web", organizationID: "o", daemonID: "d1")
    let b = Session(id: "b", title: "", repoOriginURL: "https://github.com/acme/web", organizationID: "o", daemonID: "d2")
    let q = QuickSelection(machine: "d1", repository: "github.com/acme/web")
    #expect([a, b].filter(q.matches).map(\.id) == ["a"])
  }
}

@Suite struct ReviewPageFacetTests {
  @Test func keysOnThePRsOwnReviewPage() {
    var withPage = Session(id: "a", title: "", prNumber: 1)
    withPage.prProofURL = "https://proof.example/1"
    let without = Session(id: "b", title: "", prNumber: 2, attention: Attention(kind: .review))
    let noPR = Session(id: "c", title: "")
    #expect(SessionFacet.reviewPage.values(of: withPage) == ["yes"])
    #expect(SessionFacet.reviewPage.values(of: without) == ["no"])
    #expect(SessionFacet.reviewPage.values(of: noPR).isEmpty)
    #expect(without.lacksProofPage)
    #expect(!withPage.lacksProofPage)
  }
}

@Suite struct NoteTests {
  @Test func composesAndSplitsLikeTheWeb() {
    #expect(OrganizationNote.compose(title: " Title ", detail: "") == "Title")
    let body = OrganizationNote.compose(title: "Title", detail: "line one\nline two")
    #expect(body == "Title\n\nline one\nline two")
    let parts = OrganizationNote(id: "1", body: "\n\nTitle\n\nline one\nline two").parts
    #expect(parts.title == "Title" && parts.detail == "line one line two")
  }
}

@Suite struct FilterOperatorTests {
  let a = Session(id: "a", title: "a", agentName: "claude")
  let b = Session(id: "b", title: "b", agentName: "codex")

  @Test func flippingTheOperatorExcludesThePickedValues() {
    var f = FacetFilter()
    f.toggle(.agent, "claude")
    #expect(f.matches(a) && !f.matches(b))
    f.flip(.agent)
    #expect(!f.matches(a) && f.matches(b))
    f.flip(.agent)
    #expect(f.matches(a) && !f.matches(b))
  }

  @Test func onlyPickedNegatableFacetsFlip() {
    var f = FacetFilter()
    f.flip(.agent)
    #expect(f.negated.isEmpty)
    f.toggle(.size, "s")
    f.flip(.size)
    #expect(f.negated.isEmpty)
  }

  @Test func theOperatorReadsAsTheWebWordsIt() {
    #expect(SessionFacet.operatorText(valueCount: 1, negated: false) == "is")
    #expect(SessionFacet.operatorText(valueCount: 1, negated: true) == "is not")
    #expect(SessionFacet.operatorText(valueCount: 2, negated: false) == "is any of")
    #expect(SessionFacet.operatorText(valueCount: 2, negated: true) == "is not any of")
  }
}

@Suite struct FilterMenuValueTests {
  @Test func agentAlwaysOffersClaudeAndCodexAndAnyOtherInUse() {
    let s = Session(id: "a", title: "", agentName: "gemini")
    #expect(SessionFacet.agent.options(in: [s]) == ["claude", "codex", "gemini"])
  }

  @Test func eachValueCountsTheSessionsCarryingIt() {
    let a = Session(id: "a", title: "", agentName: "claude")
    let b = Session(id: "b", title: "", agentName: "claude")
    let c = Session(id: "c", title: "", agentName: "codex")
    #expect(SessionFacet.agent.count("claude", in: [a, b, c]) == 2)
    #expect(SessionFacet.agent.count("gemini", in: [a, b, c]) == 0)
  }

  @Test func valuesAreNamedAsTheWebNamesThem() {
    #expect(SessionFacet.machine.label == "Computer")
    #expect(SessionFacet.size.valueLabel("m") == "300 to 1,000 lines")
  }
}

@Suite struct MenuBarSignalTests {
  @Test func aProblemOutranksAQuestionAndNeitherIsQuiet() {
    let question = Session(id: "q", title: "", attention: Attention(kind: .question))
    let problem = Session(id: "p", title: "", attention: Attention(kind: .fix))
    let review = Session(id: "r", title: "", attention: Attention(kind: .review))
    #expect(MenuBarSignal([review, question, problem]) == .problem)
    #expect(MenuBarSignal([review, question]) == .question)
    #expect(MenuBarSignal([review]) == .quiet)
    #expect(MenuBarSignal([]) == .quiet)
  }
}

@Suite struct LabelPickerTests {
  let bug = SessionLabel(id: "1", name: "bug", color: "#eb5757")
  let api = SessionLabel(id: "2", name: "api", color: "#4ea7fc")
  let urgent = SessionLabel(id: "3", name: "urgent", color: "#f2994a")

  @Test func theLabelsAttachedWhenItOpenedLeadThenTheRestAlphabetically() {
    let rows = LabelPicker.rows(all: [bug, api, urgent], attached: ["3"], first: ["3"], query: "")
    #expect(rows == [.label(urgent, checked: true), .label(api, checked: false), .label(bug, checked: false)])
  }

  @Test func aNameNoLabelHasOffersToCreateIt() {
    #expect(LabelPicker.rows(all: [bug, api], attached: [], first: [], query: "ur") == [.create("ur")])
    #expect(LabelPicker.rows(all: [bug, api], attached: [], first: [], query: " BUG ") == [.label(bug, checked: false)])
  }

  @Test func tickingTogglesOneLabel() {
    #expect(LabelPicker.toggled(["1"], "2") == ["1", "2"])
    #expect(LabelPicker.toggled(["1", "2"], "1") == ["2"])
  }
}

@Suite struct LinkActionTests {
  @Test func theLinkActionsNameAndDrawWhereTheyLead() {
    let s = Session(
      id: "1", title: "", prNumber: 7, prURL: "https://github.com/acme/web/pull/7", trackerID: "FRE-1",
      trackerURL: "https://linear.app/acme/issue/FRE-1")
    #expect(SessionAction.github.label(for: s) == "Open on GitHub")
    #expect(SessionAction.github.icon(for: s) == "github")
    #expect(SessionAction.linear.label(for: s) == "Open in Linear")
    #expect(SessionAction.linear.icon(for: s) == "linear")
  }

  @Test func anUnknownOrLookAlikeHostGetsTheGenericWords() {
    let s = Session(
      id: "1", title: "", prNumber: 7, prURL: "https://gitlab.example.com/acme/web/-/merge_requests/7",
      trackerID: "X-1", trackerURL: "https://linear.app.evil.com/x")
    #expect(SessionAction.github.label(for: s) == "Open pull request")
    #expect(SessionAction.github.icon(for: s) == "pr")
    #expect(SessionAction.linear.label(for: s) == "Open ticket")
    #expect(SessionAction.linear.icon(for: s) == "ticket")
  }
}

@Suite struct PullRequestRefTests {
  @Test func readsTheReviewRouteAndTheForgeLink() {
    let review = PullRequestRef(URL(string: "https://app.bossanova.dev/review/acme/web/12"))
    #expect(review?.repo == "acme/web" && review?.number == 12)
    let forge = PullRequestRef(URL(string: "https://github.com/acme/web/pull/12"))
    #expect(forge?.repo == "acme/web" && forge?.number == 12)
    #expect(forge?.forgeURL == URL(string: "https://github.com/acme/web/pull/12"))
    #expect(PullRequestRef(URL(string: "https://example.com/acme/web/pull/12")) == nil)
    #expect(PullRequestRef(URL(string: "https://github.com/acme/web/issues/12")) == nil)
  }

  @Test func findsTheSessionWorkingOnThePR() {
    let s = Session(id: "s12", title: "", repoOriginURL: "https://github.com/acme/web.git", prNumber: 12)
    let other = Session(id: "s13", title: "", repoOriginURL: "https://github.com/acme/api", prNumber: 12)
    let ref = PullRequestRef(URL(string: "https://github.com/acme/web/pull/12"))
    #expect(ref?.session(in: [other, s])?.id == "s12")
    #expect(PullRequestRef(URL(string: "https://github.com/acme/web/pull/99"))?.session(in: [s]) == nil)
  }
}
