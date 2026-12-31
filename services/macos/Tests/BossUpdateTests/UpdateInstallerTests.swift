import CryptoKit
import Foundation
import Testing

@testable import BossUpdate

@Suite struct UpdateInstallerTests {
  func folder() throws -> URL {
    let f = FileManager.default.temporaryDirectory.appendingPathComponent("installer-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: f, withIntermediateDirectories: true)
    return f
  }

  func app(_ id: String, _ version: String, in folder: URL) throws -> URL {
    let app = folder.appendingPathComponent("Bossanova.app")
    try FileManager.default.createDirectory(at: app.appendingPathComponent("Contents"), withIntermediateDirectories: true)
    try (["CFBundleIdentifier": id, "CFBundleShortVersionString": version] as NSDictionary).write(to: app.appendingPathComponent("Contents/Info.plist"))
    return app
  }

  @Test func versionsCompareByNumber() throws {
    #expect(try #require(AppVersion("1.9.0")) < #require(AppVersion("v1.10.0")))
    #expect(AppVersion("0.1") == nil)
    #expect(AppVersion("1.2.0-beta") == nil)
    #expect(AppVersion(programOutput: "{\"message\":\"bossd: raised\"}\nbossd v1.236.0 (0c49446) built today\n") == AppVersion("1.236.0"))
    #expect(AppVersion(programOutput: "bossd dev (0c49446)") == nil)
  }

  @Test func anOfferNamesOnlyOurOwnReleases() {
    func offer(_ url: String, size: Int64 = 100) -> UpdateOffer {
      UpdateOffer(version: "1.237.0", url: URL(string: url)!, size: size, sha256: String(repeating: "a", count: 64))
    }
    #expect(offer(UpdateOffer.releases + "v1.237.0/Bossanova.zip").isSound)
    #expect(!offer("https://example.com/Bossanova.zip").isSound)
    #expect(!offer(UpdateOffer.releases + "../../../../someone/else/Bossanova.zip").isSound)
    #expect(!offer(UpdateOffer.releases + "v1.237.0/Bossanova.zip", size: 0).isSound)
  }

  @Test func aDownloadMustBeTheBytesOffered() throws {
    let f = try folder()
    defer { try? FileManager.default.removeItem(at: f) }
    let zip = f.appendingPathComponent("a.zip")
    try Data("whole".utf8).write(to: zip)
    let sum = SHA256.hash(data: Data("whole".utf8)).map { String(format: "%02x", $0) }.joined()
    let offer = UpdateOffer(version: "1.237.0", url: UpdateOffer.download, size: 5, sha256: sum)
    #expect(UpdateSource.matches(offer, zip))
    try Data("whols".utf8).write(to: zip)
    #expect(!UpdateSource.matches(offer, zip))
  }

  @Test("An app without our signature is thrown away @upgrade.AC541702")
  func anAppWithoutOurSignatureIsThrownAway() async throws {
    let f = try folder()
    defer { try? FileManager.default.removeItem(at: f) }
    let fake = try app(UpdateInstaller.bundleID, "1.237.0", in: f)
    let zip = f.appendingPathComponent("fake.zip")
    try await UpdateInstaller.run("/usr/bin/ditto", ["-c", "-k", "--keepParent", fake.path, zip.path])
    let offer = UpdateOffer(version: "1.237.0", url: UpdateOffer.download, size: 1, sha256: "")
    await #expect(throws: UpdateProblem.damaged("1.237.0")) { try await UpdateInstaller.unpack(offer, zip: zip, replacing: fake) }
    #expect(!FileManager.default.fileExists(atPath: zip.path))
  }

  @Test func whereTheAppSitsDecidesWhetherItCanUpdate() throws {
    let f = try folder().resolvingSymlinksInPath()
    defer { try? FileManager.default.removeItem(at: f) }
    let downloads = f.appendingPathComponent("Downloads/Bossanova.app")
    let applications = f.appendingPathComponent("Applications/Bossanova.app")
    for app in [downloads, applications] { try FileManager.default.createDirectory(at: app, withIntermediateDirectories: true) }
    #expect(AppHome.of(downloads, home: f) == .movable(folder: "Downloads"))
    #expect(AppHome.of(applications, home: f) == .updatable)
    try FileManager.default.setAttributes([.posixPermissions: 0o555], ofItemAtPath: applications.deletingLastPathComponent().path)
    #expect(AppHome.of(applications, home: f) == .locked)
    try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: applications.deletingLastPathComponent().path)
  }

  @MainActor @Test("Moving replaces an older Bossanova and no other app @upgrade.AC541707")
  func movingReplacesAnOlderBossanovaAndNoOtherApp() throws {
    let f = try folder()
    defer { try? FileManager.default.removeItem(at: f) }
    let new = try app("dev.bossanova.mac", "1.237.0", in: f.appendingPathComponent("new"))
    let applications = f.appendingPathComponent("Applications")
    let old = try app("dev.bossanova.mac", "1.236.0", in: applications)
    #expect(UpdateInstaller.version(of: try AppMover.copy(new, into: applications)) == AppVersion("1.237.0"))
    #expect(FileManager.default.fileExists(atPath: new.path))

    try FileManager.default.removeItem(at: old)
    _ = try app("com.example.other", "1.0.0", in: applications)
    #expect(throws: (any Error).self) { try AppMover.copy(new, into: applications) }
  }

  @Test("Moving quits the copy it replaces and leaves a Bossanova open elsewhere alone @upgrade.AC541707")
  func movingQuitsOnlyTheCopyItReplaces() {
    let target = URL(fileURLWithPath: "/Applications/Bossanova.app")
    #expect(AppMover.isSame(URL(fileURLWithPath: "/Applications/Bossanova.app/", isDirectory: true), target))
    #expect(!AppMover.isSame(URL(fileURLWithPath: "/Users/ana/Downloads/Bossanova.app"), target))
    #expect(!AppMover.isSame(nil, target))
  }
}
