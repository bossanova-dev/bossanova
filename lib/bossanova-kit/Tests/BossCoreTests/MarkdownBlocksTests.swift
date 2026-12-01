import Foundation
import Testing

@testable import BossCore

@Suite struct MarkdownBlocksTests {
  @Test func fencesHeadingsListsAndQuotesSplitOut() {
    let text = """
      ## Plan
      Read the **worker** first.

      ```go
      func retry() {}

      // done
      ```
      1. Add backoff
      - cap at an hour
      > from the ticket
      tail line
      """
    #expect(MarkdownBlock.parse(text) == [
      .heading(level: 2, text: "Plan"),
      .paragraph("Read the **worker** first."),
      .code(language: "go", text: "func retry() {}\n\n// done"),
      .listItem(marker: "1.", text: "Add backoff"),
      .listItem(marker: "•", text: "cap at an hour"),
      .quote("from the ticket"),
      .paragraph("tail line"),
    ])
  }

  @Test func anUnclosedFenceStillShowsItsCode() {
    #expect(MarkdownBlock.parse("```\nlet x = 1") == [.code(language: "", text: "let x = 1")])
  }

  @Test func plainTextIsOneParagraph() {
    #expect(MarkdownBlock.parse("one\ntwo") == [.paragraph("one\ntwo")])
    #expect(MarkdownBlock.parse("#hashtag not a heading") == [.paragraph("#hashtag not a heading")])
  }
}
