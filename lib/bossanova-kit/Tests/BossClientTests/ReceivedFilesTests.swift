import BossCore
import BossProto
import Foundation
import Testing

@testable import BossClient

/// Files another device sent, brought from the chat's computer.
@MainActor
@Suite struct ReceivedFilesTests {
  let root = URL.temporaryDirectory.appending(path: "received-\(UUID().uuidString)")
  /// The smallest whole PNG there is, one point square.
  let picture = Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")!

  func store() -> SentFiles {
    let files = SentFiles()
    files.directory = root
    return files
  }

  func shown(_ files: SentFiles, _ name: String) throws -> ShownFile {
    try #require(files.files(ofTurn: "t1", recorded: RecordedFiles("/tmp/bossd-chat-uploads-1/\(name) Look").files, in: "c1").first)
  }

  func fake(_ files: [String: Data], part: Int = 1 << 20) -> FakeBackend {
    var world = FakeBackend.World()
    (world.chatFiles, world.chatFilePart) = (files, part)
    return FakeBackend(world)
  }

  @Test("a picture another device sent comes by itself, and stays @chat.AC545203")
  func aPictureComesByItselfAndStays() async throws {
    defer { try? FileManager.default.removeItem(at: root) }
    let (files, fake) = (store(), fake(["upload-7.png": picture], part: 30))
    #expect(try shown(files, "upload-7.png").arrival == .offered(bytes: nil))
    files.bring(try shown(files, "upload-7.png"), in: "c1", sessionID: "s1", from: fake, isAsked: false)
    #expect(try shown(files, "upload-7.png").arrival == .coming)
    await files.received.settled()
    for files in [files, store()] {
      let here = try shown(files, "upload-7.png")
      #expect(here.arrival == nil && here.size == CGSize(width: 1, height: 1))
      #expect(try Data(contentsOf: #require(here.url)) == picture)
    }
    // Another chat's turn cannot show it: its own computer has to say it may.
    #expect(files.files(ofTurn: "t1", recorded: RecordedFiles("/tmp/bossd-chat-uploads-1/upload-7.png").files, in: "c2").first?.url == nil)
    files.clear()
    #expect(try shown(files, "upload-7.png").url == nil)
  }

  @Test("any other file, and a large picture, wait for a tap @chat.AC545203")
  func otherFilesAndLargePicturesWaitForATap() async throws {
    defer { try? FileManager.default.removeItem(at: root) }
    let large = Data(count: ReceivedFiles.maxUnasked + 1)
    let (files, fake) = (store(), fake(["upload-8.pdf": Data("%PDF".utf8), "upload-9.png": large]))
    for name in ["upload-8.pdf", "upload-9.png"] {
      files.bring(try shown(files, name), in: "c1", sessionID: "s1", from: fake, isAsked: false)
    }
    await files.received.settled()
    #expect(fake.calls == ["read c1 upload-9.png 0"])
    #expect(try shown(files, "upload-9.png").arrival == .offered(bytes: large.count))
    for name in ["upload-8.pdf", "upload-9.png"] {
      files.bring(try shown(files, name), in: "c1", sessionID: "s1", from: fake, isAsked: true)
    }
    await files.received.settled()
    #expect(try Data(contentsOf: #require(shown(files, "upload-8.pdf").url)) == Data("%PDF".utf8))
    #expect(try shown(files, "upload-9.png").bytes == large.count)
  }

  @Test("a file the computer no longer has says so, and a lost read can be tried again @chat.AC545204")
  func aGoneFileSaysSoAndALostReadCanBeTriedAgain() async throws {
    defer { try? FileManager.default.removeItem(at: root) }
    let (files, fake) = (store(), fake([:]))
    files.bring(try shown(files, "upload-1.png"), in: "c1", sessionID: "s1", from: fake, isAsked: false)
    await files.received.settled()
    #expect(try shown(files, "upload-1.png").arrival == .gone)

    fake.update { $0.lostCall = .request }
    files.bring(try shown(files, "upload-2.png"), in: "c1", sessionID: "s1", from: fake, isAsked: false)
    await files.received.settled()
    #expect(try shown(files, "upload-2.png").arrival == .failed)
    fake.update { ($0.lostCall, $0.chatFiles) = (nil, ["upload-2.png": picture]) }
    files.bring(try shown(files, "upload-2.png"), in: "c1", sessionID: "s1", from: fake, isAsked: false)
    #expect(try shown(files, "upload-2.png").arrival == .failed)
    files.bring(try shown(files, "upload-2.png"), in: "c1", sessionID: "s1", from: fake, isAsked: true)
    await files.received.settled()
    #expect(try shown(files, "upload-2.png").url != nil)
  }

  /// bossd checks the signature against the arm bosso relays, and seals what it read.
  @Test("a read through the relay is signed, and its part opened @chat.AC545205")
  func aReadIsSignedAndItsPartOpened() async throws {
    let part = Bossanova_V1_ChatFilePart.with {
      ($0.fileName, $0.offset, $0.totalBytes, $0.data) = ("upload-7.png", 5, 9, Data("rest".utf8))
    }
    var response = Bossanova_V1_ProxyReadChatFileResponse()
    response.part = try part.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef)
    #expect(response.part.data.isEmpty)
    let mac = try SignedMac(
      session: SignedMac.session(id: "s1", daemonID: "d1", organizationID: "org-1"),
      daemons: [SignedMac.daemon("d1", organizationID: "org-1")],
      responses: ["ProxyReadChatFile": try response.serializedData()], contentKeys: FakeContentKeys())

    let read = try await mac.backend.readChatFile(sessionID: "s1", chatID: "c1", name: "upload-7.png", offset: 5)

    #expect(read == ChatFilePart(data: Data("rest".utf8), total: 9))
    var expected = Bossanova_V1_OrchestratorCommand()
    expected.readChatFile = .with { ($0.sessionID, $0.agentSessionID, $0.fileName, $0.offset) = ("s1", "c1", "upload-7.png", 5) }
    #expect(try mac.statement(of: try mac.request("ProxyReadChatFile")).command == expected)
  }
}
