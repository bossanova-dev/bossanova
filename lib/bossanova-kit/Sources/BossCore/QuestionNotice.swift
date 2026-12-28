import Foundation

/// How a notification puts an agent's question: its words, and the answers behind a long press.
public struct QuestionNotice: Sendable, Equatable {
  public struct Action: Sendable, Equatable {
    public enum Kind: Sendable, Equatable {
      /// Answers with the option at this place in the question.
      case option(Int)
      case reply
      case open
    }

    public let kind: Kind
    public let title: String
    /// Approves something, so iOS asks for Face ID when the phone is locked.
    public let needsUnlock: Bool

    init(_ kind: Kind, _ title: String, needsUnlock: Bool = false) {
      (self.kind, self.title, self.needsUnlock) = (kind, title, needsUnlock)
    }

    /// What iOS hands back when the person picks it.
    public var id: String {
      switch kind {
      case .option(let i): "option:\(i)"
      case .reply: "reply"
      case .open: "open"
      }
    }
  }

  public let body: String
  /// Empty when the question can only be answered in the app, which a tap opens.
  public let actions: [Action]

  /// A long press lists at most ten actions.
  static let optionLimit = 8
  /// iOS shows this much of a notification, in UTF-16 units, and drops the rest without a sign.
  static let bodyLimit = 256
  /// It also stops after some sixteen lines on the screen, and a long line takes two or more.
  static let lineLimit = 10
  private static let readAll = Action(.open, "Read it all")

  public init(_ question: ChatQuestion, agent: String) {
    let whole = Self.body(question, agent: agent)
    body = Self.fitted(whole)
    actions = Self.actions(question, isCut: body != whole)
  }

  /// A task a chat registered: what is needed, then what there is to know. `isCut` says some of that
  /// was left out on the way here. No answer to it approves anything, so none needs the phone unlocked.
  public init(_ task: HumanTask, isCut: Bool) {
    let whole = [task.title, task.body].map(WatchItem.plain).filter { !$0.isEmpty }.joined(separator: "\n\n")
    body = Self.fitted(whole)
    let answers = task.options.prefix(Self.optionLimit).enumerated().map { Action(.option($0.offset), WatchItem.plain($0.element)) }
    actions = (isCut || body != whole ? [Self.readAll] : []) + answers + [Action(.reply, "Reply…")]
  }

  /// `text`, or as much of it as iOS shows with an ellipsis after it.
  static func fitted(_ text: String) -> String {
    let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
    guard lines.count <= lineLimit else {
      return fitted(lines.prefix(lineLimit).joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines) + "…")
    }
    guard text.utf16.count > bodyLimit else { return text }
    var (kept, room) = (text.startIndex, bodyLimit - 1)
    while kept < text.endIndex, text[kept].utf16.count <= room {
      room -= text[kept].utf16.count
      kept = text.index(after: kept)
    }
    let start = text[..<kept]
    // A very long word, as in a link, is cut where it stands.
    let word = start.lastIndex(where: \.isWhitespace).flatMap { start.distance(from: $0, to: kept) < 40 ? $0 : nil }
    return start[..<(word ?? kept)].trimmingCharacters(in: .whitespacesAndNewlines) + "…"
  }

  /// `action`'s id with the question it answers. A name is lent to one question after another, so an
  /// old notification can come to show a newer one's answers.
  public static func id(_ action: Action, for questionID: String) -> String { "\(action.id)@\(questionID)" }

  /// Splits what `id(_:for:)` made, and says whether it was about `questionID`.
  public static func read(actionID: String, about questionID: String) -> (action: String, isCurrent: Bool) {
    let parts = actionID.split(separator: "@", maxSplits: 1).map(String.init)
    guard parts.count == 2 else { return (actionID, true) }
    return (parts[0], parts[1] == questionID)
  }

  /// The answer an action stands for; nil for one that only opens the app.
  public static func answer(actionID: String, reply: String?) -> QuestionAnswer? {
    if actionID == "reply" {
      let words = (reply ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
      return words.isEmpty ? nil : .text(words)
    }
    guard actionID.hasPrefix("option:"), let index = Int(actionID.dropFirst("option:".count)), index >= 0 else { return nil }
    return .option(index)
  }

  private static func body(_ question: ChatQuestion, agent: String) -> String {
    guard question.isPermission else { return question.text }
    if question.isPlan { return "\(agent) has a plan ready" }
    let detail = question.detail.trimmingCharacters(in: .whitespacesAndNewlines)
    if question.title.hasPrefix("Bash command"), !detail.isEmpty { return "\(agent) wants to run \(detail)" }
    let asked = question.title.isEmpty ? question.text : question.title
    return asked.isEmpty ? "\(agent) needs your permission" : "\(agent) needs your permission: \(asked)"
  }

  /// `isCut` says the person sees only the start of the question.
  static func actions(_ question: ChatQuestion, isCut: Bool) -> [Action] {
    guard question.isAnswerable, !question.isMultiSelect else { return [] }
    let open = Action(.open, "Open in Bossanova")
    if question.isPermission {
      // Nobody should approve what the notification does not show in full, or was warned about.
      guard !isCut, !question.isDetailTruncated, question.warning.isEmpty,
        let yes = question.options.firstIndex(of: "Yes"), let no = question.options.firstIndex(where: { $0.hasPrefix("No") })
      else { return [open] }
      return [Action(.option(yes), "Yes", needsUnlock: true), Action(.option(no), "No"), open]
    }
    var actions = isCut ? [readAll] : []
    actions += question.options.prefix(optionLimit).enumerated().map { Action(.option($0.offset), $0.element) }
    if question.options.count > optionLimit, !isCut { actions.append(Action(.open, "More answers…")) }
    if question.hasFreeText { actions.append(Action(.reply, "Reply…")) }
    return actions
  }
}
