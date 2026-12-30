import BossClient
import BossCore
import Foundation
import Sharing

/// The offers over the sessions, and the merge rule a pass ends with.
extension AppModel {
  /// The next repository whose pull requests nothing looks after yet.
  public func lookAfterOffer(_ repositories: [Repository], on machines: [Machine]) -> LookAfterOffer? {
    guard capabilities.contains([.sessionActions, .machineContent]) else { return nil }
    return LookAfterOffer.all(repositories, on: machines).first { !answeredOffers.contains($0.id) }
  }

  public func answer(_ offer: LookAfterOffer, _ choice: LookAfter.Choice, numbers: [Int] = []) async -> Bool {
    let backend = router.current
    var failure: Error?
    var isSaved = false
    for id in offer.answering(choice) {
      var value = offer.repository.lookAfter[id] ?? LookAfter()
      (value.choice, value.chosenNumbers) = (choice, numbers)
      do {
        try await backend.setLookAfter(offer.repository, machineID: id, value)
        isSaved = true
      } catch { failure = error }
    }
    guard isSaved else { return notSaved(failure) }
    answeredOffers.insert(offer.id)
    banner = Banner(text: LookAfterOffer.said(choice), isError: false)
    return true
  }

  /// What nobody answered yet.
  public func planLeftOffers(_ sources: [PlanLeftOffer.Source], now: Date) -> [PlanLeftOffer] {
    guard capabilities.contains([.sessionActions, .machineContent]) else { return [] }
    return PlanLeftOffer.all(sources, now: now).filter { !$0.left.isAccepted && !answeredOffers.contains($0.id) }
  }

  public func answer(_ offer: PlanLeftOffer, shouldBuild: Bool) async -> Bool {
    let backend = router.current
    do {
      try await backend.answerPlanLeft(
        machineID: offer.source.machineID, accountID: offer.source.account.id, tickets: shouldBuild ? offer.left.fitting : [])
    } catch { return notSaved(error) }
    answeredOffers.insert(offer.id)
    // One answer is enough: the other computers stop asking.
    for other in offer.others where other.account.planLeft?.isAccepted != true {
      try? await backend.answerPlanLeft(machineID: other.machineID, accountID: other.account.id, tickets: [])
    }
    if shouldBuild { banner = Banner(text: "Building them. They appear in Sessions one by one.", isError: false) }
    return true
  }

  /// Changes a repository's merge rules, which starts a session for the pull request.
  public func changeMergeRules(_ repo: Repository, machineID: String, _ change: MergeRuleChange) async -> Bool {
    do {
      try await router.current.changeMergeRules(repo, machineID: machineID, change)
    } catch { return notSaved(error) }
    banner = Banner(text: MergeRules.changeSaid, isError: false)
    return true
  }

  func notSaved(_ error: Error?) -> Bool {
    banner = Banner(text: "Not saved: \(PlainErrors.words(error?.localizedDescription ?? ""))", isError: true)
    return false
  }

  /// Puts a suggested merge rule at the end of the pass that just began. A pass goes on without one
  /// that could not be read.
  func readRuleSuggestion() {
    ruleOffer = nil
    guard capabilities.contains([.sessionActions, .machineContent]), let ids = catchUp?.ids else { return }
    let backend = router.current
    Task {
      guard let repositories = try? await backend.repositories(), let machines = try? await backend.machines(),
        let place = RuleOffer.place(repositories, on: machines),
        let suggestion = try? await backend.repoSettings(place.repository, machineID: place.machineID).mergeRules?.suggestion,
        catchUp?.ids == ids
      else { return }
      let offer = RuleOffer(repository: place.repository, machineID: place.machineID, others: place.others, suggestion: suggestion)
      ruleOffer = offer
      catchUp?.append(offer.id)
    }
  }

  public func answer(_ offer: RuleOffer, isYes: Bool) async {
    let id = offer.suggestion.id
    let backend = router.current
    do {
      try await backend.changeMergeRules(offer.repository, machineID: offer.machineID, isYes ? .accept(id) : .dismiss(id))
    } catch {
      _ = notSaved(error)
      return
    }
    for other in offer.others { try? await backend.changeMergeRules(offer.repository, machineID: other, .dismiss(id)) }
    if isYes { banner = Banner(text: MergeRules.changeSaid, isError: false) }
    catchUp?.finish(offer.id, isYes ? .answered : .dismissed)
  }
}
