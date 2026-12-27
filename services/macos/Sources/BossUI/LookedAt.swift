import AppKit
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

/// Over the first thing in a chat that came while the person was away.
struct NewLine: View {
  var body: some View {
    HStack(spacing: Scale.sp10) {
      rule
      Text("New since you looked").font(.system(size: Scale.fsMini, weight: .medium)).foregroundStyle(Token.link).fixedSize()
      rule
    }
    .padding(.vertical, Scale.sp16)
    .accessibilityElement(children: .combine)
  }

  var rule: some View { Rectangle().fill(Token.accent.opacity(0.45)).frame(height: 1) }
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

/// Finds what is new in a chat as the person arrives, or comes back to the app: what is later than
/// `since`. What comes while they watch is not new.
struct FindsNew: ViewModifier {
  let chatID: String
  let transcript: Transcript
  let isLoading: Bool
  @Binding var since: Date?
  @State private var isSettled = false

  private var key: String { "chat:\(chatID)" }
  private var newest: Date? { transcript.messages.last.flatMap { TranscriptFolding.time($0.timestamp) } }

  func body(content: Content) -> some View {
    content
      .onChange(of: newest, initial: true) { settle() }
      .onChange(of: isLoading) { settle() }
      .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
        isSettled = false
        settle()
      }
  }

  private func settle() {
    guard NSApp?.isActive == true, !isLoading, let newest else { return }
    if !isSettled {
      isSettled = true
      if let looked = LookedAt.shared.at(key), newest > looked { since = looked }
    }
    LookedAt.shared.look(key, newest)
  }
}
