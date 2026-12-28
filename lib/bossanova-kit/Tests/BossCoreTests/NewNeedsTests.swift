import Foundation
import Testing

@testable import BossCore

/// The same story as bosso's pushnotify tests.
@Test("each new question is news, whatever else the session needs @human-tasks.AC554002") func eachNewQuestionIsNewsWhateverElseTheSessionNeeds() {
  func session(_ kind: AttentionKind, chat: String = "", minutes: Double = 0, tasks: [String] = [], names: String = "") -> [Session] {
    let since = Date(timeIntervalSince1970: minutes * 60)
    var s = Session(id: "s", title: "s", attention: Attention(kind: kind, since: since, targetChatID: chat, humanTaskID: names))
    s.humanTasks = tasks.map { HumanTask(id: $0, chatID: "c", title: $0) }
    return [s]
  }
  var needs = NewNeeds()
  #expect(needs.take(session(.merge)).new.isEmpty, "the first list is no news")
  for (name, now, new) in [
    ("a question while a merge waits", session(.question, chat: "c1", minutes: 1), ["s"]),
    ("another chat's question", session(.question, chat: "c2", minutes: 2), ["s"]),
    ("the older one, once that is answered", session(.question, chat: "c1", minutes: 1), []),
    ("a fault", session(.fix), []),
    ("the question the fault hid", session(.question, chat: "c2", minutes: 2), []),
    ("a task as well", session(.question, chat: "c2", minutes: 2, tasks: ["t1"]), ["s/t1"]),
    ("only tasks, one of them new", session(.question, tasks: ["t1", "t2"], names: "t1"), ["s/t2"]),
    ("a later question", session(.question, chat: "c1", minutes: 9, tasks: ["t1", "t2"]), ["s"]),
    ("nothing", [], []),
    ("the merge", session(.merge), ["s"]),
  ] {
    #expect(needs.take(now).new.map(\.id) == new, "\(name)")
  }
  #expect(needs.take([]).gone == ["s"])
  needs.forget()
  #expect(needs.take(session(.merge)).new.isEmpty, "another machine's list is no news")
}
