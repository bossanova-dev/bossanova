import BossApp
import Foundation
import Testing

/// Quotes go to an agent, so a page may only offer one the reader made: a page never touched, or
/// one behind an open reply, is refused.
@Test @MainActor func onlyATouchedPageCanQuote() {
  let now = Date()
  #expect(ProofPageCoordinator.isTouched(lastTouch: now.addingTimeInterval(-2), isReplying: false, now: now))
  #expect(!ProofPageCoordinator.isTouched(lastTouch: .distantPast, isReplying: false, now: now))
  #expect(!ProofPageCoordinator.isTouched(lastTouch: now, isReplying: true, now: now))
}
