import BossCore
import BossProto
import Foundation
import SwiftProtobuf

extension FakeBackend {
  /// The web's design world (services/web/e2e/fixtures/designFixture.ts): the sessions, machines,
  /// repositories, organizations, chats and transcripts the web's screenshots show. The web's own
  /// fake API recorded it (scripts/dev/macos-design-world.mjs); this decodes each response with
  /// the cloud backend's mapping, so the Mac draws the same sessions, derived the same way.
  public static let design = DesignWorld.load()

  /// The design world's clock, which the web's tests freeze the page at.
  public static var designNow: Date { design.now }

  /// A fake backend serving the design world.
  public static func designed() -> FakeBackend { FakeBackend(design.world) }
}

public struct DesignWorld: Sendable {
  public var world: FakeBackend.World
  public var now: Date

  /// Where the recorded world ships, in this module's bundle.
  static var resourceURL: URL? { Bundle.module.url(forResource: "design-world", withExtension: "json") }

  static func load() -> DesignWorld {
    guard let url = resourceURL,
      let data = try? Data(contentsOf: url),
      let raw = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    else { return DesignWorld(world: FakeBackend.World(), now: FakeBackend.previewNow) }
    return decode(raw)
  }

  static func decode(_ raw: [String: Any]) -> DesignWorld {
    var w = FakeBackend.World()
    // Recorded with the archived sessions, which wait in the Trash rather than on the list.
    if let r = message(Bossanova_V1_ProxyListSessionsResponse.self, raw["sessions"]) {
      let all = r.sessions.map { Session($0) }
      w.sessions = all.filter { $0.archivedAt == nil }
      w.archivedSessions = all.filter { $0.archivedAt != nil }
    }
    if let r = message(Bossanova_V1_ListDaemonsResponse.self, raw["daemons"]) { w.machines = r.daemons.map(Machine.init) }
    if let r = message(Bossanova_V1_ProxyListReposAggregatedResponse.self, raw["repos"]) { w.repositories = r.repos.map(Repository.init) }
    if let r = message(Bossanova_V1_ListOrganizationsResponse.self, raw["organizations"]) {
      w.organizations = r.organizations.map(Organization.init)
    }
    if let r = message(Bossanova_V1_ListFavoritesResponse.self, raw["favorites"]) {
      w.favorites = r.favorites.sorted { $0.position < $1.position }.map(\.target)
    }
    if let r = message(Bossanova_V1_ListSavedViewsResponse.self, raw["savedViews"]) {
      w.savedViews = r.views.sorted { $0.position < $1.position }.map(CloudBackend.savedView)
    }
    for (sessionID, value) in raw["chats"] as? [String: Any] ?? [:] {
      if let e = message(Bossanova_V1_ProxyChatListEvent.self, value) {
        w.chats[sessionID] = CloudBackend.apply(e, to: ChatList()).chats
      }
    }
    // Keyed "<session>/<chat>"; the fake backend reads a transcript by its chat id.
    for (key, value) in raw["transcripts"] as? [String: Any] ?? [:] {
      guard let chatID = key.split(separator: "/").last.map(String.init),
        let r = message(Bossanova_V1_ProxyGetChatTranscriptResponse.self, value)
      else { continue }
      w.transcripts[chatID] = Transcript(
        messages: r.messages.enumerated().map { ChatMessage(index: $0.offset, $0.element) }, exists: r.exists,
        reason: r.reason)
    }
    // The web's fixture records no triggers or webhooks, so their screens borrow the preview's.
    let preview = FakeBackend.World.preview
    w.triggers = preview.triggers
    w.triggerRuns = preview.triggerRuns
    w.webhooks = preview.webhooks
    w.webhookDeliveries = preview.webhookDeliveries
    let now = (raw["now"] as? String).flatMap(Self.date) ?? FakeBackend.previewNow
    return DesignWorld(world: w, now: now)
  }

  /// The recorded clock, written by JavaScript's toISOString with milliseconds.
  static func date(_ text: String) -> Date? {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return f.date(from: text)
  }

  static func message<M: SwiftProtobuf.Message>(_ type: M.Type, _ value: Any?) -> M? {
    guard let value, let data = try? JSONSerialization.data(withJSONObject: value) else { return nil }
    var options = JSONDecodingOptions()
    options.ignoreUnknownFields = true
    return try? M(jsonUTF8Data: data, options: options)
  }
}
