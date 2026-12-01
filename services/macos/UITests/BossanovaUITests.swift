import XCTest

/// Drives the real app against the fixed preview world through the accessibility tree, and
/// attaches a screenshot of each state. Needs macOS UI automation enabled for the test runner.
final class BossanovaUITests: XCTestCase {
  var app: XCUIApplication!

  override func setUp() {
    continueAfterFailure = false
    app = XCUIApplication()
    app.launchEnvironment["BOSS_FAKE_BACKEND"] = "1"
    app.launchArguments += ["-hasCompletedFirstRun", "YES"]
    app.launch()
  }

  func snapshot(_ name: String) {
    let a = XCTAttachment(screenshot: app.windows.firstMatch.screenshot())
    a.name = name
    a.lifetime = .keepAlways
    add(a)
  }

  func testListGroupsSessionsLikeTheWeb() {
    XCTAssertTrue(app.staticTexts["Needs you"].waitForExistence(timeout: 5))
    XCTAssertTrue(app.staticTexts["Working"].exists)
    XCTAssertTrue(app.staticTexts["Idle"].exists)
    snapshot("list")
  }

  func testOpeningAQuestionShowsItsChat() {
    let row = app.descendants(matching: .any)["session-row-s-question"]
    XCTAssertTrue(row.waitForExistence(timeout: 5))
    row.click()
    XCTAssertTrue(app.staticTexts["Retry policy"].waitForExistence(timeout: 5))
    snapshot("question")
  }

  func testNeedsYouFilter() {
    app.typeKey("2", modifierFlags: .command)
    XCTAssertTrue(app.descendants(matching: .any)["session-row-s-merge"].waitForExistence(timeout: 5))
    XCTAssertFalse(app.descendants(matching: .any)["session-row-s-idle"].exists)
    snapshot("needs-you")
  }
}
