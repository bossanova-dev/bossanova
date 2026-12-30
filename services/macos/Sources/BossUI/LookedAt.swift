import AppKit
import BossClient
import BossCore
import SwiftUI

/// When the person last looked at each session and chat on this Mac, so the app can say what is new
/// since. Nothing on the server keeps it.
@MainActor
@Observable
public final class LookedAt {
  /// Kept in memory until the app names its own.
  public static var shared = LookedAt()

  private struct Looks: Codable {
    /// When this Mac began to keep it: nothing older is called new.
    var since: Date
    var at: [String: Date] = [:]
  }

  private static let key = "lookedAt"
  /// The oldest go once there are this many.
  private static let limit = 1000
  /// Long enough for the change a person makes to come back with the list.
  private static let ownChange: TimeInterval = 10

  private var looks: Looks
  private let defaults: UserDefaults?

  public init(_ defaults: UserDefaults? = nil) {
    self.defaults = defaults
    if let data = defaults?.data(forKey: Self.key), let kept = try? JSONDecoder().decode(Looks.self, from: data) {
      looks = kept
    } else {
      looks = Looks(since: Date())
      save()
    }
  }

  func at(_ id: String) -> Date? { looks.at[id] }

  /// Records a look at `id`, now or at what was shown then; an earlier one than the last is dropped.
  func look(_ id: String, _ when: Date = Date()) {
    guard when > looks.at[id] ?? .distantPast else { return }
    looks.at[id] = when
    if looks.at.count > Self.limit, let oldest = looks.at.min(by: { $0.value < $1.value })?.key { looks.at[oldest] = nil }
    save()
  }

  /// What the person does to a session is not news to them.
  func did(_ id: String) { look(id, Date(timeIntervalSinceNow: Self.ownChange)) }

  /// Whether the session changed since the person last looked at it. One still working says so
  /// itself, and is news once it stops or asks for them.
  func hasNews(_ s: Session) -> Bool {
    guard !s.hasActiveChat || s.needsPerson, let changed = [s.updatedAt, s.agentActiveAt].compactMap(\.self).max() else { return false }
    return changed > looks.at[s.id] ?? looks.since
  }

  private func save() { defaults?.set(try? JSONEncoder().encode(looks), forKey: Self.key) }
}

/// The dot on a session that changed since the person last opened it, with its word on a card.
struct NewMark: View {
  let session: Session
  var word = false

  var body: some View {
    if LookedAt.shared.hasNews(session) {
      HStack(spacing: Scale.sp5) {
        if word { Text("New").font(.system(size: Scale.fsMicro, weight: .semibold)).foregroundStyle(Token.link) }
        Circle().fill(Token.dot).frame(width: Scale.icon2xs, height: Scale.icon2xs)
      }
      .fixedSize()
      .help("Changed since you last opened it")
      .accessibilityElement(children: .ignore)
      .accessibilityLabel("New")
    }
  }
}

/// `.chat-new`: over the first thing in a chat that came while the person was away. It is the
/// agent's, so it sits at the left.
struct NewPill: View {
  let since: Date
  let now: Date

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Circle().fill(Token.dot).frame(width: Scale.icon2xs, height: Scale.icon2xs)
      Text("New since \(TranscriptFolding.rowTime(since, now: now))")
        .font(.system(size: Scale.fsMini, weight: .medium))
        .foregroundStyle(Palette.body)
        .fixedSize()
    }
    .padding(.horizontal, Scale.sp10)
    .frame(height: Scale.hCtlSm)
    .background(Capsule().fill(Token.card).strokeBorder(Token.border2, lineWidth: 1))
    .padding(.bottom, Scale.sp14)
    .accessibilityElement(children: .combine)
  }
}

/// Records that the person has the session in front of them, until they leave it or the app.
struct Looking: ViewModifier {
  let sessionID: String

  func body(content: Content) -> some View {
    content
      .onAppear { look() }
      .onDisappear { look() }
      .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in look() }
      .onReceive(NotificationCenter.default.publisher(for: NSApplication.willResignActiveNotification)) { _ in look() }
      .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in look() }
  }

  /// With another app in front, nothing here is being looked at.
  func look() { if NSApp?.isActive == true { LookedAt.shared.look(sessionID) } }
}

/// One arrival at a chat, and what was new in it.
struct Arrival {
  /// A chat that stayed open is read in one long wait after another, so its last answer is this old
  /// at most while it is current.
  static let longestWait: TimeInterval = 25

  let at: Date
  /// The look before this one.
  let looked: Date?
  private(set) var isSettled = false

  init(at: Date, looked: Date?) {
    self.at = at
    self.looked = looked
  }

  /// Settles once: with the first news, whose last look it answers with, or with the first read
  /// answered since the person came, as what a chat shows until then is what they saw last.
  mutating func settle(news: Date?, readAt: Date?) -> Date? {
    guard !isSettled else { return nil }
    if let looked, let news, news > looked {
      isSettled = true
      return looked
    }
    isSettled = readAt.map { $0 >= at } ?? false
    return nil
  }
}

/// Finds what is new in a chat as the person arrives, or comes back to the app: what is later than
/// `since`. What comes while they watch is not new.
struct FindsNew: ViewModifier {
  let transcript: Transcript
  /// The agent's role and whether it works, which decide what there is to read.
  let chat: Chat
  let sessionID: String
  let router: BackendRouter
  /// When the chat was opened, before its first read was asked for.
  let openedAt: Date
  var isWatching: @MainActor () -> Bool = { NSApp?.isActive == true }
  @Binding var since: Date?
  @State private var arrival: Arrival?
  @State private var readAt: Date?

  private var key: String { "chat:\(chat.id)" }
  private var resource: ResourceID { .transcript(sessionID, chat.id) }

  func body(content: Content) -> some View {
    content
      .onChange(of: transcript, initial: true) { settle() }
      // A read that changes nothing settles it too.
      .onChange(of: readAt) { settle() }
      .task(id: chat.id) {
        for await health in router.health(of: resource) { readAt = health.lastAnswer }
      }
      .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
        if arrival?.isSettled == true { arrive(at: Date(timeIntervalSinceNow: -Arrival.longestWait)) }
        settle()
      }
  }

  private func arrive(at: Date) { arrival = Arrival(at: at, looked: LookedAt.shared.at(key)) }

  private func settle() {
    if arrival == nil { arrive(at: openedAt) }
    // The answer is told before the chat shows it.
    guard isWatching(), router.latest(resource, as: Transcript.self)?.value == transcript,
      let newest = transcript.messages.last.flatMap({ TranscriptFolding.time($0.timestamp) })
    else { return }
    if arrival?.isSettled == false {
      let shown = TranscriptFolding.blocks(transcript.messages, role: chat.role, running: chat.status == .working)
      if let looked = arrival?.settle(news: TranscriptFolding.newestNews(shown), readAt: readAt) { since = looked }
    }
    if arrival?.isSettled == true { LookedAt.shared.look(key, newest) }
  }
}
