import BossClient
import BossCore
import BossCrypto
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct RecoveryPhraseSetupTests {
  let seed = Data(repeating: 7, count: 32)

  func model(_ machine: FakeBackend) -> RecoveryPhraseSetupModel {
    let seed = seed
    return RecoveryPhraseSetupModel(machine: machine) { try RecoveryPhrase(seed: seed) }
  }

  /// AC301901: the Mac app shows the phrase once, takes its last group back and sends only the
  /// public key to bossd.
  @Test func confirmingTheLastGroupSetsTheRecoveryKey() async throws {
    let mac = FakeBackend()
    #expect(try await mac.recoveryPhraseNeeded())
    let setup = model(mac)
    #expect(setup.phase == .offer)
    setup.start()
    let phrase = try RecoveryPhrase(seed: seed)
    #expect(setup.shownPhrase == phrase.text)

    setup.typed = "WRONG"
    await setup.confirm()
    #expect(setup.mismatch)
    #expect(mac.calls.isEmpty)

    setup.typed = phrase.lastGroup.lowercased()
    await setup.confirm()
    #expect(setup.phase == .done)
    #expect(setup.shownPhrase == nil)
    #expect(mac.calls == ["setRecoveryKey"])
    #expect(try await mac.recoveryPhraseNeeded() == false)
  }

  @Test func laterForgetsThePhrase() async {
    let mac = FakeBackend()
    let setup = model(mac)
    setup.start()
    setup.typed = "anything"
    setup.forget()
    #expect(setup.shownPhrase == nil)
    #expect(setup.typed.isEmpty)
    await setup.confirm()
    #expect(mac.calls.isEmpty)
  }

  /// AC301901: the first run asks for a recovery phrase right after the account step, only while
  /// the roster has none.
  @Test func theRecoveryStepFollowsTheAccountOnlyWhileNeeded() {
    #expect(
      FirstRunView.steps(asksAccount: true, skills: nil, asksRecovery: true)
        == [.account, .recovery, .agents, .repositories, .firstSession])
    #expect(
      FirstRunView.steps(asksAccount: true, skills: nil, asksRecovery: false)
        == [.account, .agents, .repositories, .firstSession])
  }

  /// AC301901: after the first run, each launch offers the sheet once until a phrase is set.
  @Test func eachLaunchOffersTheSheetOnceAfterTheFirstRun() async {
    let defaults = UserDefaults(suiteName: "recovery-\(UUID())")!
    let app = AppModel(preferences: defaults)
    app.thisMachine = FakeBackend()
    app.offerRecoveryPhrase()
    #expect(!app.isRecoveryPhraseShown, "never over the first run")

    app.hasCompletedFirstRun = true
    app.startRecoveryPhraseCheck(attempts: 1, interval: .zero)
    await app.recoveryPhraseCheck?.value
    #expect(app.isRecoveryPhraseShown)

    app.isRecoveryPhraseShown = false
    app.startRecoveryPhraseCheck(attempts: 1, interval: .zero)
    await app.recoveryPhraseCheck?.value
    #expect(!app.isRecoveryPhraseShown, "Later lasts for the rest of the launch")

    let nextLaunch = AppModel(preferences: defaults)
    nextLaunch.thisMachine = app.thisMachine
    nextLaunch.startRecoveryPhraseCheck(attempts: 1, interval: .zero)
    await nextLaunch.recoveryPhraseCheck?.value
    #expect(nextLaunch.isRecoveryPhraseShown, "the next launch asks again")
  }

  @Test func aSetRecoveryKeyKeepsTheSheetAway() async throws {
    let defaults = UserDefaults(suiteName: "recovery-\(UUID())")!
    let app = AppModel(preferences: defaults)
    let mac = FakeBackend()
    try await mac.setRecoveryKey(publicKey: Data(repeating: 1, count: 32))
    app.thisMachine = mac
    app.hasCompletedFirstRun = true
    app.startRecoveryPhraseCheck(attempts: 1, interval: .zero)
    await app.recoveryPhraseCheck?.value
    #expect(!app.isRecoveryPhraseShown)
  }
}
