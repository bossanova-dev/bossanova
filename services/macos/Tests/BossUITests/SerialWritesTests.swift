import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct SerialWritesTests {
  /// Two label writes replace the whole set: the second must land last even when the first is slow.
  @Test func aSlowWriteStillFinishesBeforeTheOneQueuedAfterIt() async {
    let writes = SerialWrites()
    var landed: [String] = []
    writes.enqueue {
      try? await Task.sleep(for: .milliseconds(60))
      landed.append("first")
    }
    writes.enqueue { landed.append("second") }
    await writes.drain()
    #expect(landed == ["first", "second"])
  }
}
