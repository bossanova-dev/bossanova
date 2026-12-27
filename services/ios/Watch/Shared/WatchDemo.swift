#if DEBUG
import BossCore
import Foundation

/// Made-up sessions, for screenshots and for trying the watch app without an iPhone. `BOSS_DEMO`
/// names the screen: `list`, `empty`, `signed-out`, a session's id, or that after `reply/`,
/// `type/`, `merge/` or `send/`.
enum WatchDemo {
  static let screen = ProcessInfo.processInfo.environment["BOSS_DEMO"]
  static let speech = ProcessInfo.processInfo.environment["BOSS_DEMO_SPEECH"]

  static var state: WatchState? {
    guard let screen else { return nil }
    let all = make(now: Date())
    switch screen {
    case "empty": return WatchState(working: all.working, hears: true, asOf: Date())
    case "quiet": return WatchState(hears: true, asOf: Date())
    case "signed-out": return WatchState(isSignedIn: false, asOf: Date())
    default: return all
    }
  }

  private static func make(now: Date) -> WatchState {
    func ask(_ id: String, _ session: String, _ agent: String = "Claude", minutes: Double, said: String = "", _ q: ChatQuestion) -> WatchItem {
      WatchItem(q, sessionID: id, chatID: "c", session: session, agent: agent, said: said, since: now.addingTimeInterval(-60 * minutes))
    }
    func task(_ id: String, _ session: String, minutes: Double, _ task: HumanTask) -> WatchItem {
      var task = task
      task.createdAt = now.addingTimeInterval(-60 * minutes)
      return WatchItem(task, sessionID: id, session: session, agent: "Claude")
    }
    func other(_ kind: WatchItem.Kind, _ id: String, _ session: String, _ agent: String = "Claude", minutes: Double, _ change: (inout WatchItem) -> Void) -> WatchItem {
      var item = WatchItem(kind: kind, sessionID: id, chatID: "c", session: session, agent: agent, since: now.addingTimeInterval(-60 * minutes))
      item.takesWords = true
      change(&item)
      return item
    }
    return WatchState(
      needs: [
        ask("question", "Retry failed payments", minutes: 2, ChatQuestion(
          id: "q", text: "Should a failed card be retried the same day, or wait until the next morning?",
          options: ["Same day", "Next morning", "Both, twice at most"], hasFreeText: true)),
        ask("short", "Image uploads", "Codex", minutes: 14, said: "The app runs in eu-west-1. us-east-1 costs a little less.", ChatQuestion(
          id: "s", text: "Which region should the bucket use?", options: ["eu-west-1", "us-east-1"], hasFreeText: true)),
        ask("permission", "Nightly backups", minutes: 1, ChatQuestion(
          id: "p", title: "Bash command", text: "Do you want to proceed?", options: ["Yes", "No, and tell Claude what to do"],
          kind: "permission", detail: "pnpm db:migrate --env staging")),
        ask("several", "Release notes", minutes: 5, ChatQuestion(
          id: "m", text: "Which sections should the notes have?", options: ["Features", "Fixes", "Upgrade steps", "Thanks"], isMultiSelect: true, hasFreeText: true)),
        ask("long", "Pricing page", minutes: 6, ChatQuestion(
          id: "l", text: "The yearly price now sits above the monthly one. Is that the order you want, and should the saving be shown as a percentage, as an amount, or left out until someone asks for it?",
          hasFreeText: true)),
        ask("command", "Nightly backups", minutes: 1, ChatQuestion(
          id: "c", title: "Bash command", text: "Do you want to proceed?", options: ["Yes", "No, and tell Claude what to do"],
          kind: "permission", detail: "find /srv/backups -name '*.sql.gz' -mtime +30 -print0 | xargs -0 rm -v && pnpm backups:verify --all --env production")),
        task("task", "Paid plans", minutes: 3, HumanTask(
          id: "t1", chatID: "c", title: "Which plan do we show first?",
          body: "Both prices are live. **Pro** earns more, but most people start on **Free**.\n\n- Pro: $20 a month\n- Free: one session", options: ["Pro", "Free"])),
        task("task", "Paid plans", minutes: 4, HumanTask(
          id: "t2", chatID: "c", title: "Pay once with a real card, and tell me what the receipt says", body: "Use the checkout on staging. It is refunded the same day.")),
        other(.merge, "merge", "Faster search across every repository", minutes: 20) { ($0.text, $0.note, $0.head) = ("Ready to merge", "Checks pass · +182 −47", "abc") },
        other(.fix, "fix", "Flaky login test", minutes: 31) { $0.text = "Two checks fail on the latest push." },
        other(.review, "review", "Rotate agent accounts", minutes: 140) { ($0.text, $0.note, $0.phoneOnly) = ("Needs your review", "Checks pass · +1210 −330", "See its review page") },
      ],
      working: [
        other(.working, "working", "Docs search", "Codex", minutes: 9) { $0.text = "Running the tests again with a fixed clock. Two of the three failures are gone." },
        other(.working, "working-2", "Chat list stream", minutes: 31) { $0.text = "Wiring the socket." },
      ], hears: true, asOf: now)
  }

  /// What the iPhone would say.
  static func reply(to request: WatchRequest) async -> WatchReply {
    try? await Task.sleep(for: .milliseconds(350))
    switch request.act {
    case .refresh: return WatchReply(state: state)
    case .answer: return WatchReply()
    case .hear(let chunk):
      let words = (speech ?? "Next morning, and email the customer first").split(separator: " ")
      return WatchReply(words: (chunk.isLast ? words[...] : words.prefix(chunk.index)).joined(separator: " "))
    }
  }
}
#endif
