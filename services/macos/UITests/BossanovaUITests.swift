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

  /// The open session's title field, once rename takes the keyboard.
  func renameField() -> XCUIElement {
    app.textFields.matching(NSPredicate(format: "placeholderValue == %@", "Session name")).firstMatch
  }

  func openQuestion() {
    // A row in the list layout, a card on the board, whichever the saved layout shows.
    let row = app.descendants(matching: .any)
      .matching(NSPredicate(format: "identifier IN %@", ["session-row-s-question", "session-card-s-question"])).firstMatch
    XCTAssertTrue(row.waitForExistence(timeout: 5))
    row.click()
    XCTAssertTrue(app.buttons["More actions"].waitForExistence(timeout: 5))
  }

  func assertRenaming(_ name: String) {
    let field = renameField()
    XCTAssertTrue(field.waitForExistence(timeout: 3), "\(name): no rename field")
    let focused = field.value(forKey: "hasKeyboardFocus") as? Bool ?? false
    snapshot("rename-\(name)")
    XCTAssertTrue(focused, "\(name): the rename field does not hold the keyboard")
    app.typeKey(.escape, modifierFlags: [])
    XCTAssertFalse(field.waitForExistence(timeout: 1) && field.exists, "\(name): Esc left the field")
  }

  func testRenameFromTheMoreMenu() {
    openQuestion()
    app.buttons["More actions"].click()
    let item = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Rename session")).firstMatch
    XCTAssertTrue(item.waitForExistence(timeout: 3))
    item.click()
    assertRenaming("menu")
  }

  func testRenameFromTheKeyboard() {
    openQuestion()
    app.typeKey("e", modifierFlags: [.command, .shift])
    assertRenaming("command-shift-e")
  }

  func testRenameFromTheBareKey() {
    openQuestion()
    // Opening the session puts the keyboard in the reply box; Esc leaves it for the session's keys.
    app.typeKey(.escape, modifierFlags: [])
    app.typeKey("e", modifierFlags: [])
    assertRenaming("e")
  }
}
