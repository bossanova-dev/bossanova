import BossCore
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct WindowLayoutTests {
  @Test func theWebsBreakpointsFoldTheSidebarThenShowOnePane() {
    #expect(WindowLayout(width: 1440) == .wide)
    #expect(WindowLayout(width: 861) == .wide)
    #expect(WindowLayout(width: 860) == .medium)
    #expect(WindowLayout(width: 641) == .medium)
    #expect(WindowLayout(width: 640) == .compact)
    #expect(WindowLayout(width: 360) == .compact)
  }

  @Test func onePaneShowsTheListInPlaceOfTheBoard() {
    let m = AppModel(preferences: UserDefaults(suiteName: "layout-\(UUID())")!)
    m.layout = .board
    m.setWindowLayout(.medium)
    #expect(m.shownLayout == .board)
    m.setWindowLayout(.compact)
    #expect(m.shownLayout == .list)
    #expect(m.layout == .board, "the chosen layout comes back when the window widens")
  }

  @Test func narrowingFoldsTheInspectorAndWideningBringsItBack() {
    let m = AppModel(preferences: UserDefaults(suiteName: "layout-\(UUID())")!)
    m.isInspectorShown = true
    m.setWindowLayout(.medium)
    #expect(!m.isInspectorShown)
    m.setWindowLayout(.compact)
    m.setWindowLayout(.wide)
    #expect(m.isInspectorShown)
  }

  @Test func anInspectorTheUserClosedStaysClosedWhenTheWindowWidens() {
    let m = AppModel(preferences: UserDefaults(suiteName: "layout-\(UUID())")!)
    m.isInspectorShown = false
    m.setWindowLayout(.medium)
    m.setWindowLayout(.wide)
    #expect(!m.isInspectorShown)
  }
}

@MainActor
@Suite struct OnePanePlaceTests {
  func model() -> AppModel {
    let m = AppModel(preferences: UserDefaults(suiteName: "one-pane-\(UUID())")!)
    m.selectedSessionID = "s"
    return m
  }

  @Test func theButtonsMoveBetweenScreensAndAViewOrChatLeavesDetails() {
    let m = model()
    m.go(.details)
    #expect(m.sessionPlace == .details)
    m.go(.chat("build"))
    #expect(m.sessionPlace == .chat("build") && m.detailTab == .chats)
    m.go(.chatList)
    #expect(m.sessionPlace == .chatList)
    m.detailTab = .terminal
    #expect(m.sessionPlace == .terminal(chatID: "build"))
    m.go(.proof)
    #expect(m.sessionPlace == .proof)
  }

  @Test func backFromTheTopGoesToTheSessionsAndAnotherSessionOpensAfresh() {
    let m = model()
    m.go(.details)
    m.sessionSelected(nil)
    #expect(m.sessionPlace == .chats)
    m.go(nil)
    #expect(m.selectedSessionID == nil)
  }
}
