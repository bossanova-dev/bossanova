import Synchronization
import Testing

@testable import BossDaemon

@MainActor
@Suite struct SleepReporterTests {
  @Test("The Mac sleeps once bossd has answered, and also when it never does @sessions.AC561801", arguments: [true, false])
  func theSleepWaitsForAnAnswerButNotForEver(isAnswering: Bool) async {
    let said = Mutex<[Bool]>([])
    let reporter = SleepReporter(limit: isAnswering ? .seconds(60) : .milliseconds(20)) { isGoingToSleep in
      said.withLock { $0.append(isGoingToSleep) }
      if !isAnswering { try? await Task.sleep(for: .seconds(60)) }
    }
    await reporter.saySleep()
    #expect(said.withLock { $0 } == [true])
  }
}
