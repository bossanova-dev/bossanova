import BossCore
import BossProto
import Testing

@testable import BossClient

struct TimelineWordsTests {
  @Test("a session's history never tells a person to run a command @sessions.AC549801")
  func aBlockedStepNamesNoCommand() {
    var step = Bossanova_V1_TimelineStep()
    step.title = "Blocked"
    step.detail =
      "draft PR creation failed: bossd's gh CLI could not authenticate to GitHub — run 'boss repair doctor': exit 1"
    #expect(
      TimelineStep(index: 0, step).detail == "That computer is signed out of GitHub. Sign in to GitHub on it, then try again.")
  }
}
