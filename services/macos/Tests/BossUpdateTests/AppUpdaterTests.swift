import Foundation
import Testing

@testable import BossUpdate

@MainActor
@Suite struct AppUpdaterTests {
  let folder = FileManager.default.temporaryDirectory.appendingPathComponent("updater-\(UUID().uuidString)")
  let defaults = UserDefaults(suiteName: "updater-\(UUID().uuidString)")!

  nonisolated static func offer(_ version: String, system: String = "26.0") -> UpdateOffer {
    UpdateOffer(
      version: version, url: URL(string: UpdateOffer.releases + "v\(version)/Bossanova.zip")!, size: 100,
      sha256: String(repeating: "a", count: 64), minimumSystem: system, notes: ["Quieter lists"])
  }

  /// An app folder that holds only its version, as `UpdateInstaller` reads it.
  @discardableResult
  func app(_ version: String, in name: String) throws -> URL {
    let app = folder.appendingPathComponent("\(name)/Bossanova.app")
    try FileManager.default.createDirectory(at: app.appendingPathComponent("Contents"), withIntermediateDirectories: true)
    try (["CFBundleShortVersionString": version] as NSDictionary).write(to: app.appendingPathComponent("Contents/Info.plist"))
    return app
  }

  func updater(
    _ version: String = "1.236.0", at app: URL? = nil, home: AppHome = .updatable, latest: @escaping @Sendable () throws -> UpdateOffer,
    staged: URL? = nil, failure: UpdateProblem? = nil
  ) -> AppUpdater {
    let u = AppUpdater(
      version: version, app: app ?? folder, isRelease: true, home: home,
      source: UpdateSource(
        latest: { try latest() },
        download: { _, progress in
          progress(40)
          return URL(fileURLWithPath: "/dev/null")
        },
        unpack: { _, _ in
          if let failure { throw failure }
          return staged ?? URL(fileURLWithPath: "/nowhere/Bossanova.app")
        }),
      defaults: defaults)
    u.quit = {}
    return u
  }

  @Test("A newer release is made ready and an older one is not @upgrade.AC541701")
  func aNewerReleaseIsMadeReadyAndAnOlderOneIsNot() async {
    let new = updater { Self.offer("1.237.0") }
    new.check()
    #expect(new.phase == .checking)
    await new.finishWork()
    #expect(new.ready?.version == "1.237.0")

    for version in ["1.236.0", "1.99.0"] {
      let same = updater { Self.offer(version) }
      same.check()
      await same.finishWork()
      #expect(same.phase == .idle)
      #expect(same.checkedAt != nil)
    }
  }

  @Test func onlyACheckThePersonAskedForSaysTheyAreOffline() async {
    let u = updater { throw URLError(.notConnectedToInternet) }
    u.tick()
    await u.finishWork()
    #expect(u.phase == .idle)

    u.check()
    await u.finishWork()
    #expect(u.phase == .failed(.offline))
  }

  @Test func whatCannotBeInstalledSaysWhy() async {
    let damaged = updater(latest: { Self.offer("1.237.0") }, failure: .damaged("1.237.0"))
    damaged.check()
    await damaged.finishWork()
    #expect(damaged.phase == .failed(.damaged("1.237.0")))

    let old = updater { Self.offer("1.237.0", system: "99.0") }
    old.check()
    await old.finishWork()
    #expect(old.phase == .failed(.needsSystem(version: "1.237.0", system: "99.0")))

    let locked = updater(home: .locked) { Self.offer("1.237.0") }
    locked.check()
    await locked.finishWork()
    #expect(locked.phase == .failed(.locked("1.237.0")))
  }

  @Test("It relaunches by itself only while the person is away and nothing is open @upgrade.AC541704")
  func itRelaunchesByItselfOnlyWhileThePersonIsAwayAndNothingIsOpen() async {
    let u = updater { Self.offer("1.237.0") }
    var quits = 0
    var (isAway, isBusy) = (false, false)
    u.quit = { quits += 1 }
    u.isAway = { isAway }
    u.isBusy = { isBusy }
    u.check()
    await u.finishWork()

    u.tick()
    #expect(quits == 0)
    (isAway, isBusy) = (true, true)
    u.tick()
    #expect(quits == 0)
    isBusy = false
    u.timing = .onRelaunch
    u.tick()
    #expect(quits == 0)
    u.timing = .whileAway
    u.tick()
    #expect(quits == 1)
    #expect(updater { Self.offer("1.237.0") }.timing == .whileAway)
  }

  @Test("Quitting puts the update in place and the next launch says so @upgrade.AC541703 @upgrade.AC541705")
  func quittingPutsTheUpdateInPlaceAndTheNextLaunchSaysSo() async throws {
    defer { try? FileManager.default.removeItem(at: folder) }
    let installed = try app("1.236.0", in: "Applications")
    let staged = try app("1.237.0", in: "staged")
    let u = updater(at: installed, latest: { Self.offer("1.237.0") }, staged: staged)
    u.check()
    await u.finishWork()
    u.applicationWillTerminate()

    #expect(UpdateInstaller.version(of: installed) == AppVersion("1.237.0"))
    #expect(!FileManager.default.fileExists(atPath: staged.path))

    let next = updater("1.237.0", at: installed) { Self.offer("1.237.0") }
    #expect(next.justUpdatedTo == "1.237.0")
    #expect(next.notes == ["Quieter lists"])
    // Said once, though what is new stays there to read.
    let later = updater("1.237.0", at: installed) { Self.offer("1.237.0") }
    #expect(later.justUpdatedTo == nil)
    #expect(later.notes == ["Quieter lists"])
  }

  @Test func anUpdateThatDidNotGoInIsNotTriedAgainUntilAsked() async throws {
    defer { try? FileManager.default.removeItem(at: folder) }
    let installed = try app("1.236.0", in: "Applications")
    let u = updater(at: installed) { Self.offer("1.237.0") }
    u.check()
    await u.finishWork()
    u.applicationWillTerminate()
    #expect(UpdateInstaller.version(of: installed) == AppVersion("1.236.0"))

    let next = updater(at: installed) { Self.offer("1.237.0") }
    #expect(next.phase == .failed(.notInstalled("1.237.0")))
    next.tick(now: Date().addingTimeInterval(AppUpdater.checkEvery * 2))
    await next.finishWork()
    #expect(next.phase == .failed(.notInstalled("1.237.0")))
    next.check()
    await next.finishWork()
    #expect(next.ready?.version == "1.237.0")
  }
}
