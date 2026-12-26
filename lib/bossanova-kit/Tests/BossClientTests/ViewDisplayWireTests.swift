import BossCore
import BossProto
import Foundation
import Testing

@testable import BossClient

/// The saved display the web and the Mac share: what a newer app stored survives this one's writes.
@Suite struct ViewDisplayWireTests {
  @Test("A view's display is read and saved, keeping a value this app does not know @sessions.AC306332")
  func aViewWithAGroupingThisAppDoesNotKnowReadsAsUnsetAndKeepsIt() {
    var view = Bossanova_V1_SavedView()
    view.id = "v1"
    view.display.grouping = .UNRECOGNIZED(42)
    view.display.subSessions = .flat
    view.display.ordering = .smallest
    let read = CloudBackend.savedView(view)
    #expect(read.display?.grouping == nil)
    #expect(read.display?.subSessions == .flat)

    let fallback = ViewDisplayOptions(grouping: .status, subSessions: .nested)
    let sent = view.display.applying(ViewDisplayOptions(subSessions: .hidden), fallback: fallback)
    #expect(sent.grouping == .UNRECOGNIZED(42))
    #expect(sent.subSessions == .hidden)
    #expect(sent.ordering == .smallest)
    #expect(view.display.applying(ViewDisplayOptions(grouping: .machine), fallback: fallback).grouping == .machine)
  }

  @Test func aViewSavesBothTheChoiceAndThePersonsOwnForTheOther() {
    let sent = Bossanova_V1_ViewDisplay().applying(
      ViewDisplayOptions(grouping: .ungrouped), fallback: ViewDisplayOptions(grouping: .status, subSessions: .flat))
    #expect(sent.grouping == Bossanova_V1_ViewGrouping.none)
    #expect(sent.subSessions == .flat)
  }

  @Test func changingOnePreferenceKeepsTheRestOfTheStoredDisplay() {
    var stored = Bossanova_V1_SessionsDisplay()
    stored.grouping = .UNRECOGNIZED(42)
    stored.ordering = .confident
    stored.properties = ["size"]
    stored.subSessions = .nested
    let sent = stored.applying(grouping: nil, subSessions: .flat, hadStored: true)
    #expect(sent.grouping == .UNRECOGNIZED(42))
    #expect(sent.ordering == .confident)
    #expect(sent.properties == ["size"])
    #expect(sent.subSessions == .flat)
  }

  @Test func aDisplayNeverStoredTakesTheWebsDefaultsWhereTheServerNeedsAValue() {
    let sent = Bossanova_V1_SessionsDisplay().applying(grouping: .parent, subSessions: nil, hadStored: false)
    #expect(sent.grouping == .parent)
    #expect(sent.ordering == .quickestCall)
    #expect(sent.properties == RowProperty.defaults.map(\.rawValue))
  }

  @Test func aLocalViewKeepsAValueFromANewerBuildThroughASave() throws {
    let defaults = try #require(UserDefaults(suiteName: "views-\(UUID().uuidString)"))
    var view = SavedView(id: "v", name: "n", filter: FacetFilter())
    view.display = try JSONDecoder().decode(ViewDisplayOptions.self, from: Data(#"{"groupingName":"label"}"#.utf8))
    defaults.set(try JSONEncoder().encode([view]), forKey: "savedViews")
    let local = LocalSavedViews(defaults: defaults)
    #expect(local.list().first?.display?.grouping == nil)
    let saved = local.update(
      id: "v", change: ViewDisplayOptions(subSessions: .hidden), fallback: ViewDisplayOptions(grouping: .status))
    #expect(saved?.display?.groupingName == "label")
    #expect(local.list().first?.display?.subSessions == .hidden)
  }

  @Test func aSessionNamesItsParentFromTheWire() {
    var wire = Bossanova_V1_Session()
    wire.id = "a"
    wire.parentSessionID = "p"
    wire.parentTrackerID = "ABC-1"
    wire.parentArchivedMergedCount = 3
    wire.state = .merged
    let session = Session(wire)
    #expect(session.parentSessionID == "p")
    #expect(session.parentTrackerID == "ABC-1")
    #expect(session.parentArchivedMergedCount == 3)
    #expect(session.isMerged)
  }
}
