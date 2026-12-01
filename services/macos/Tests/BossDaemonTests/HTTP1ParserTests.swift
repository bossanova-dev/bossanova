import Foundation
import Testing

@testable import BossDaemon

@Suite struct HTTP1ParserTests {
  func feedAll(_ chunks: [String]) throws -> [HTTP1Parser.Event] {
    var p = HTTP1Parser()
    return try chunks.flatMap { try p.feed(Data($0.utf8)) }
  }

  @Test func contentLengthAcrossSplitReads() throws {
    let e = try feedAll(["HTTP/1.1 200 OK\r\nContent-Type: application/proto\r\nContent-Le", "ngth: 5\r\n\r\nhel", "lo"])
    #expect(e == [
      .head(status: 200, headers: ["content-type": ["application/proto"], "content-length": ["5"]]),
      .body(Data("hel".utf8)), .body(Data("lo".utf8)), .end,
    ])
  }

  @Test func chunkedBodyWithExtensionsAndSplitCRLF() throws {
    let e = try feedAll(["HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3;x=y\r\nabc\r", "\n2\r\nde\r\n0\r\n\r\n"])
    #expect(e.dropFirst() == [.body(Data("abc".utf8)), .body(Data("de".utf8)), .end])
  }

  @Test func closeDelimitedBodyEndsOnFinish() throws {
    var p = HTTP1Parser()
    let e = try p.feed(Data("HTTP/1.1 200 OK\r\n\r\nraw".utf8))
    #expect(e.last == .body(Data("raw".utf8)))
    let finished = p.finish()
    #expect(finished)
  }

  @Test func truncatedFixedBodyIsNotFinished() throws {
    var p = HTTP1Parser()
    _ = try p.feed(Data("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc".utf8))
    let finished = p.finish()
    #expect(!finished)
  }

  @Test func rejectsGarbage() {
    #expect(throws: HTTP1Parser.ParseError.malformedStatusLine) { try feedAll(["SSH-2.0\r\n\r\n"]) }
  }
}
