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

  @Test func aPipeTableBecomesATableBlock() {
    let text = """
      The batch is still running.

      | Rotation | Staging | Production |
      |---|:---:|--:|
      | 01 Kestra `a\\|b` token | done | done |
      | 07, 08 | not started |
      | x | y | z | extra |
      Both APIs return 200.
      """
    #expect(MarkdownBlock.parse(text) == [
      .paragraph("The batch is still running."),
      .table(
        header: ["Rotation", "Staging", "Production"],
        alignments: [.leading, .center, .trailing],
        rows: [
          ["01 Kestra `a|b` token", "done", "done"],
          ["07, 08", "not started", ""],
          ["x", "y", "z"],
        ]),
      .paragraph("Both APIs return 200."),
    ])
  }

  @Test func aTableNeedsAMatchingDelimiterRow() {
    #expect(MarkdownBlock.parse("a | b\nnot a rule") == [.paragraph("a | b\nnot a rule")])
    #expect(MarkdownBlock.parse("| a | b |\n|---|") == [.paragraph("| a | b |\n|---|")])
    #expect(MarkdownBlock.parse("intro\na | b\n--- | ---\n1 | 2") == [
      .paragraph("intro"),
      .table(header: ["a", "b"], alignments: [.leading, .leading], rows: [["1", "2"]]),
    ])
  }

  @Test func plainTextIsOneParagraph() {
    #expect(MarkdownBlock.parse("one\ntwo") == [.paragraph("one\ntwo")])
    #expect(MarkdownBlock.parse("#hashtag not a heading") == [.paragraph("#hashtag not a heading")])
  }
}
