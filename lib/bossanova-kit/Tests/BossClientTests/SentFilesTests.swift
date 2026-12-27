import BossCore
import Foundation
import Testing

@testable import BossClient

@MainActor
@Suite struct SentFilesTests {
  let root = URL.temporaryDirectory.appending(path: "sent-\(UUID().uuidString)")
  let turn = "/tmp/bossd-chat-uploads-1/upload-5.csv Use these rates"

  func file(_ name: String) throws -> URL {
    let folder = root.appending(path: "picked-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    try Data("a,b".utf8).write(to: folder.appending(path: name))
    return folder.appending(path: name)
  }

  func store() -> SentFiles {
    let files = SentFiles()
    files.directory = root.appending(path: "kept")
    return files
  }

  @Test func aSentFileShowsUnderItsTurnUnderItsOwnNameAlsoAfterARelaunch() throws {
    defer { try? FileManager.default.removeItem(at: root) }
    let files = store()
    let id = UUID()
    files.keep([try file("rates.csv")], of: id, words: "Use these rates", chatID: "c1")
    #expect(files.files(of: id).map(\.name) == ["rates.csv"])
    files.settle([("user-old", turn, Date(timeIntervalSinceNow: -86400)), ("user-new", turn, Date())], in: "c1")

    let recorded = RecordedFiles(turn).files
    let later = store()
    #expect(later.files(ofTurn: "user-old", recorded: recorded, in: "c1").map(\.name) == ["CSV file"])
    let shown = try #require(later.files(ofTurn: "user-new", recorded: recorded, in: "c1").first)
    #expect(shown.name == "rates.csv")
    #expect(try Data(contentsOf: #require(shown.url)) == Data("a,b".utf8))
  }

  @Test func theSameWordsSentTwiceEachKeepTheirOwnFile() throws {
    defer { try? FileManager.default.removeItem(at: root) }
    let files = store()
    files.keep([try file("one.csv")], of: UUID(), words: "Use these rates", chatID: "c1")
    files.keep([try file("two.csv")], of: UUID(), words: "Use these rates", chatID: "c1")
    let turns = [(key: "a", text: turn, at: Date?.none), (key: "b", text: turn, at: Date?.none)]
    files.settle([turns[0]], in: "c1")
    files.settle(turns, in: "c1")
    let recorded = RecordedFiles(turn).files
    #expect(["a", "b"].flatMap { files.files(ofTurn: $0, recorded: recorded, in: "c1") }.map(\.name) == ["one.csv", "two.csv"])
  }

  @Test func signingOutAndAFailedSendLeaveNothing() throws {
    defer { try? FileManager.default.removeItem(at: root) }
    let files = store()
    let id = UUID()
    files.keep([try file("rates.csv")], of: id, words: "", chatID: "c1")
    let kept = try #require(files.files(of: id).first?.url)
    files.forget(id)
    #expect(files.files(of: id).isEmpty)
    #expect(!FileManager.default.fileExists(atPath: kept.path))
    files.keep([try file("rates.csv")], of: id, words: "", chatID: "c1")
    files.clear()
    #expect(!FileManager.default.fileExists(atPath: root.appending(path: "kept").path))
  }

  @Test func aFileTypedAsItsPathShowsUnderTheWordsAlone() throws {
    defer { try? FileManager.default.removeItem(at: root) }
    let files = store()
    let url = try file("my rates.csv")
    let message = LocalAttachments.message(paths: [url.path], text: "Use these rates")
    files.keep([url], of: UUID(), words: message, chatID: "c1", typed: true)
    files.settle([("other", "Use these rates", Date()), ("mine", message, Date())], in: "c1")

    #expect(files.words(ofTurn: "mine", text: message, in: "c1") == "Use these rates")
    #expect(files.files(ofTurn: "mine", recorded: [], in: "c1").map(\.name) == ["my rates.csv"])
    #expect(files.words(ofTurn: "other", text: "/etc/hosts is wrong", in: "c1") == "/etc/hosts is wrong", "what the person typed stays")
  }
}
