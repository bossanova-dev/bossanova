import Testing

@testable import BossCore

@MainActor @Suite struct KeptEarlierTests {
  static func read(_ numbers: Range<Int>) -> [ChatMessage] {
    numbers.enumerated().map { ChatMessage(id: $0, role: .assistant, text: "Turn \($1)", timestamp: "\($1)", kind: "text") }
  }

  @Test func aReaderAwayFromTheEndKeepsWhatAReadNoLongerHas() {
    let kept = KeptEarlier()
    #expect(kept.messages(Self.read(0..<10), in: "a", isAway: false) == Self.read(0..<10))
    #expect(kept.messages(Self.read(4..<14), in: "a", isAway: true) == Self.read(0..<14))
    #expect(kept.messages(Self.read(9..<19), in: "a", isAway: true) == Self.read(0..<19))
    #expect(kept.messages(Self.read(9..<19), in: "a", isAway: false) == Self.read(9..<19), "back at the end")
    #expect(kept.messages(Self.read(12..<22), in: "b", isAway: true) == Self.read(12..<22), "another chat")
  }
}
