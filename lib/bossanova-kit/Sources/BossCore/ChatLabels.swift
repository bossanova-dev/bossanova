import Foundation

/// Who a chat belongs to (models.proto ChatRole): an unattended run's stages, or a person.
public enum ChatRole: String, Sendable, Codable {
  case unspecified, build, repair, verify, person, coordinator
}

/// What a session's chat lists call each chat (services/web/src/features/chat/lib/chatLabel.ts and
/// lib/bossalib/kit/chatlabel): a run's own chat goes by its stage, numbered from the second, with a
/// repair's reason after it, so three repairs read "repair: conflict", "repair 2: checks" and
/// "repair 3: review". A chat someone renamed keeps its name but still counts.
public enum ChatLabels {
  static let roleNames: [ChatRole: String] = [.build: "build", .verify: "verify", .repair: "repair"]

  public static func labels(_ chats: [Chat], sessionTitle: String) -> [String: String] {
    var labels: [String: String] = [:]
    var counts: [ChatRole: Int] = [:]
    for chat in oldestFirst(chats) {
      var label = chat.title.isEmpty ? "New chat" : chat.title
      if let role = roleNames[chat.role] {
        let count = counts[chat.role, default: 0] + 1
        counts[chat.role] = count
        label = agentLabel(chat, role: role, count: count, sessionTitle: sessionTitle)
      }
      labels[chat.id] = label
    }
    return labels
  }

  /// Oldest first, a chat without a time first of all, ties broken by id.
  static func oldestFirst(_ chats: [Chat]) -> [Chat] {
    chats.sorted { a, b in
      let (x, y) = (a.createdAt ?? .distantPast, b.createdAt ?? .distantPast)
      return x != y ? x < y : a.id < b.id
    }
  }

  static func agentLabel(_ chat: Chat, role: String, count: Int, sessionTitle: String) -> String {
    let title = chat.title.trimmingCharacters(in: .whitespaces).replacing(/\ \(resumed [0-9]+\)$/, with: "")
    guard isSystemTitle(title, role: role, sessionTitle: sessionTitle) else { return chat.title }
    let label = count > 1 ? "\(role) \(count)" : role
    if chat.role == .repair, let reason = title.wholeMatch(of: /repair(?: [0-9]+)?: (.*)/)?.1, !reason.isEmpty {
      return "\(label): \(reason)"
    }
    return label
  }

  static func isSystemTitle(_ title: String, role: String, sessionTitle: String) -> Bool {
    title.isEmpty || title.lowercased() == "new chat" || title == sessionTitle
      || title.wholeMatch(of: /(?i)(build|verify|repair)( [0-9]+)?/).map { $0.1.lowercased() == role } == true
      || title.wholeMatch(of: /repair(?: [0-9]+)?: (.*)/) != nil
      || title.hasPrefix("Repair: ")
      || (title.hasPrefix("Run \"") && title.hasSuffix("\""))
  }
}

extension ChatList {
  /// The chats as their lists show them, newest first, as the web's chat list does.
  public var newestFirst: [Chat] {
    chats.enumerated().sorted { a, b in
      let (x, y) = (a.element.createdAt ?? .distantPast, b.element.createdAt ?? .distantPast)
      return x != y ? x > y : a.offset < b.offset
    }.map(\.element)
  }

  /// The chat the session's work began in: its oldest.
  public var firstChat: Chat? { newestFirst.last }

  /// Each chat's name in the session titled `sessionTitle`.
  public func labels(sessionTitle: String) -> [String: String] {
    ChatLabels.labels(chats, sessionTitle: sessionTitle)
  }
}
