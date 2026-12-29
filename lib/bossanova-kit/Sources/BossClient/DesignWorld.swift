import BossCore
import BossProto
import Foundation
import SwiftProtobuf

extension FakeBackend {
  /// The web's design world (services/web/e2e/fixtures/designFixture.ts): the sessions, machines,
  /// repositories, organizations, agent accounts, chats and transcripts the web's screenshots show. The web's own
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
      let views = CloudBackend.savedViews(r)
      w.savedViews = views.views
      w.viewTabs = views.tabs
    }
    // The organization pages draw the first organization's members, notes and note quota.
    if let id = w.organizations.first?.id {
      if let r = message(Bossanova_V1_ListOrganizationMembersResponse.self, raw["members"]) {
        w.members[id] = r.members.map(OrganizationMember.init)
      }
      if let r = message(Bossanova_V1_ListOrganizationNotesResponse.self, raw["notes"]) { w.notes[id] = r.notes.map(OrganizationNote.init) }
      if let r = message(Bossanova_V1_GetOrganizationNoteQuotaResponse.self, raw["noteQuota"]), r.hasQuota {
        w.noteQuotas[id] = NoteQuota(r.quota)
      }
    }
    if let r = message(Bossanova_V1_ListSyncedAgentAccountsResponse.self, raw["syncedAccounts"]) { w.syncedAccounts = SyncedAccounts(r) }
    for (machineID, value) in raw["agentAccounts"] as? [String: Any] ?? [:] {
      if let r = message(Bossanova_V1_ProxyManageListAgentAccountsResponse.self, value) {
        w.agentAccounts[machineID] = r.accounts.map(AgentAccountInfo.init)
      }
    }
    if let r = message(Bossanova_V1_ListViewerDevicesResponse.self, raw["viewerDevices"]) {
      w.viewerDevices = r.viewerDevices.map { ViewerDevice(id: $0.id, label: $0.label, createdAt: $0.hasCreatedAt ? $0.createdAt.dateValue : nil) }
    }
    if let r = message(Bossanova_V1_ProxyListCronJobsResponse.self, raw["cronJobs"]) {
      w.jobs = r.jobs.map { ScheduledJob($0.job, machineID: $0.daemonID, machineName: $0.daemonHostname) }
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
    // Nor has it this Mac's daemon: it can approve, by the preview's fingerprint, and lists only
    // the browsers the account registered, which have all yet to ask.
    w.viewerStatus = preview.viewerStatus
    w.localViewerDevices = (w.viewerDevices ?? []).map { LocalViewerDevice(id: $0.id, label: $0.label, fingerprint: "") }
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

extension FakeBackend.World {
  /// Records the review page's chat for a session with a review page, mid-conversation: a reply to
  /// a quote, the agent's answer, a comment, and the agent at work on it. The web's fixture records
  /// no such chat, so only the replies pane's own shot adds it.
  public mutating func addProofChat(sessionID: String, now: Date) {
    guard let session = sessions.first(where: { $0.id == sessionID }) else { return }
    let id = ProofReply.chatID(sessionID: sessionID, proofKey: session.prProofHeadSHA)
    let f = ISO8601DateFormatter()
    func at(_ minutes: Double) -> String { f.string(from: now.addingTimeInterval(-minutes * 60)) }
    let quote = ProofQuote(
      id: "q1", text: "Refunds settled after midnight UTC count against the next day's revenue.", anchor: "Riskiest path",
      reply: "Should this follow the merchant's time zone instead?")
    let asked = ProofReply.compose(
      quotes: [quote], comments: "", prNumber: session.prNumber ?? 0, headSHA: session.prProofHeadSHA, nonce: "5f1c9a2e")
    let lines: [ChatMessage] = [
      ChatMessage(id: 0, role: .user, text: asked, timestamp: at(9), kind: "text"),
      ChatMessage(id: 1, role: .tool, text: "Read revenue.sql", timestamp: at(8.9), stepVerb: "Read", stepObject: "revenue.sql", kind: "step"),
      ChatMessage(
        id: 2, role: .tool, text: "Read merchants.sql", timestamp: at(8.6), stepVerb: "Read", stepObject: "merchants.sql", kind: "step"),
      ChatMessage(
        id: 3, role: .assistant,
        text: "Yes. Daily revenue is reported in each merchant's own day, so a refund should land on the merchant's local date. I'll bucket by `merchants.time_zone` and add a test across midnight.",
        timestamp: at(8.45), kind: "text"),
      ChatMessage(id: 4, role: .user, text: "Go ahead, and keep UTC for merchants without a time zone.", timestamp: at(0.5), kind: "text"),
      ChatMessage(
        id: 5, role: .tool, text: "Edited daily_revenue.sql", timestamp: at(0.25), stepVerb: "Edited", stepObject: "daily_revenue.sql",
        kind: "step"),
    ]
    chats[sessionID, default: []].append(
      Chat(
        id: id, sessionID: sessionID, title: ProofReply.chatTitle(headSHA: session.prProofHeadSHA, prNumber: session.prNumber),
        agentName: session.agentName, preview: "Edited daily_revenue.sql", status: .working, createdAt: now.addingTimeInterval(-540),
        updatedAt: now))
    transcripts[id] = Transcript(messages: lines)
  }
}
