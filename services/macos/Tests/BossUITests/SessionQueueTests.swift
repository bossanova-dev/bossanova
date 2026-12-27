import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

/// Going from one session that needs the person to the next, and the ways there: the header, the
/// Dock's menu and a swipe in the list.
@MainActor
@Suite struct SessionQueueTests {
  func waiting() -> [Session] {
    SessionGrouping.sorted(FakeBackend.World.preview.sessions.filter(\.needsPerson), by: .quickest)
  }

  @Test func theQueueGoesRoundAndKeepsThePlaceOfASessionThatLeavesIt() throws {
    let all = waiting()
    try #require(all.count >= 3)
    let last = SessionQueue(all, from: all[all.count - 1].id, lastPlace: 0)
    #expect(last.words == "\(all.count) of \(all.count)")
    #expect(last.next?.id == all[0].id)

    let left = Array(all.dropFirst(2))
    let merged = SessionQueue([all[0]] + left, from: all[1].id, lastPlace: 1)
    #expect(merged.position == nil && merged.next?.id == left[0].id && merged.previous?.id == all[0].id)
    #expect(SessionQueue([all[0]], from: all[0].id, lastPlace: 0).next == nil)
  }

  @Test func theDockNamesTheFirstThreeThatNeedYou() throws {
    let model = AppModel()
    let all = waiting()
    try #require(all.count > 3)
    let delegate = BossAppDelegate()
    var wasShown = false
    (delegate.model, delegate.showMain) = (model, { wasShown = true })
    let menu = delegate.dockMenu(FakeBackend.World.preview.sessions, model: model)
    let titles = menu.items.map(\.title)

    #expect(titles[0] == "\(all[0].need?.label ?? ""): \(all[0].displayTitle)")
    #expect(titles[3] == "\(all.count - 3) more…")
    delegate.openSession(menu.items[1])
    #expect(model.selectedSessionID == all[1].id && wasShown)
  }

  @Test func aSwipeFollowsTheFingersAndActsPastItsReach() {
    let swipe = RowSwipe()
    var done: [String] = []
    swipe.offers = { _ in [.archive] }
    swipe.act = { id, side in done.append("\(id) \(side)") }
    swipe.hoveredID = "a"

    // Up and down scrolls the list.
    _ = swipe.scroll(.began, dx: 0, dy: 0)
    #expect(!swipe.scroll(.changed, dx: 2, dy: 20))
    #expect(!swipe.scroll(.changed, dx: -200, dy: 0), "a scroll stays a scroll")
    _ = swipe.scroll(.ended, dx: 0, dy: 0)

    _ = swipe.scroll(.began, dx: 0, dy: 0)
    #expect(swipe.scroll(.changed, dx: 200, dy: 0) && swipe.offset == 0, "nothing on this side")
    #expect(swipe.scroll(.changed, dx: -40, dy: 0) && swipe.offset == -40 && swipe.armed == nil)
    _ = swipe.scroll(.ended, dx: 0, dy: 0)
    #expect(done.isEmpty && swipe.offset == 0, "let go early, it goes back")

    _ = swipe.scroll(.began, dx: 0, dy: 0)
    _ = swipe.scroll(.changed, dx: -100, dy: 0)
    _ = swipe.scroll(.ended, dx: 0, dy: 0)
    #expect(done == ["a archive"])
    #expect(swipe.scroll(.momentum, dx: -30, dy: 0), "what is left of the swipe does not scroll the list")
  }
}
