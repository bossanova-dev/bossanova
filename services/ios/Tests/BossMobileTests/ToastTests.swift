import Testing

@testable import BossMobile

@Suite struct ToastTests {
  @Test("a push or a flick up puts the toast away, and nothing else does @sessions.AC551102") func onlyUpPutsItAway() {
    #expect(Toast.isFlickedAway(-30, heading: -30))
    #expect(Toast.isFlickedAway(-9, heading: -200))
    #expect(!Toast.isFlickedAway(-12, heading: -20))
    #expect(!Toast.isFlickedAway(80, heading: 300))
    #expect(!Toast.isFlickedAway(4, heading: -90))
  }
}
