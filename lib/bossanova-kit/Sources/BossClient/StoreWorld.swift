import BossCore
import Foundation

extension FakeBackend.World {
  /// The chat that asks the question in the App Store pictures.
  public static let storeQuestionChatID = "c-coupon"
  public static let storeTerminalChatID = "c-promo"

  /// The made-up shop of the App Store pictures, and of the website's: the same sessions, in the
  /// same words. Nothing in it is a real project, person or ticket.
  public mutating func openShop(now: Date) {
    func ago(_ minutes: Double) -> Date { now.addingTimeInterval(-60 * minutes) }
    guard let org = organizations.first else { return }
    machines = [
      Machine(id: "d-studio", hostname: "studio-mac", isOnline: true, organizationID: org.id, activeSessions: 5, isEncryptionRequired: true),
      Machine(id: "d-box", hostname: "build-box", isOnline: true, organizationID: org.id, activeSessions: 2, isEncryptionRequired: true),
    ]
    func repository(_ name: String) -> Repository {
      Repository(
        id: "github.com/acme/\(name)", displayName: name, originURL: "https://github.com/acme/\(name)", organizationID: org.id,
        machineRepoIDs: ["d-studio": "r-\(name)", "d-box": "b-\(name)"])
    }
    repositories = ["storefront", "checkout", "api", "mobile"].map(repository)
    trustedRepositories = Set(repositories.map(\.id))
    (labels, savedViews, viewTabs, triggers) = ([], [], [], [])
    func job(
      _ id: String, _ name: String, _ repo: String, _ schedule: String, _ prompt: String, onBox: Bool = false, last: Double, next: Double,
      run: ScheduledJob.LastRun = .idle
    ) -> ScheduledJob {
      ScheduledJob(
        id: id, machineID: onBox ? "d-box" : "d-studio", machineName: onBox ? "build-box" : "studio-mac", repoID: "\(onBox ? "b" : "r")-\(repo)", name: name,
        prompt: prompt, schedule: schedule, lastRun: run, lastRunAt: ago(last), nextRunAt: now.addingTimeInterval(60 * next))
    }
    jobs = [
      job("j-access", "Check accessibility", "storefront", "0 7 * * 3", "Check every page with a screen reader and fix what it gets wrong.", last: 3000, next: 7000),
      job("j-deps", "Update dependencies", "storefront", "0 3 * * *", "Update the minor versions and open one pull request.", onBox: true, last: 400, next: 1040),
      job("j-errors", "Look into new errors", "api", "*/30 * * * *", "Find the cause of each new error and propose a fix.", onBox: true, last: 12, next: 18, run: .running),
      job("j-flaky", "Fix flaky tests", "checkout", "0 6 * * 1-5", "Find the test that failed most often this week, and fix it.", last: 220, next: 1220),
      job("j-notes", "Draft release notes", "mobile", "0 16 * * 5", "Write release notes from what was merged this week.", last: 4200, next: 2700),
      job("j-docs", "Check the docs", "storefront", "0 9 * * 1", "Compare the docs with the code and fix what is out of date.", last: 5600, next: 4480),
      job("j-slow", "Speed up slow queries", "api", "0 2 * * 6", "Find the slowest query of the week and make it faster.", onBox: true, last: 6200, next: 3800),
      job("j-words", "Translate new text", "mobile", "0 18 * * 1-5", "Translate the words added today.", last: 900, next: 540),
    ]

    func session(
      _ id: String, _ title: String, _ repo: String, pr: Int, ticket: Int, agent: String = "claude", kind: AttentionKind, phrase: String = "",
      sentence: String = "", minutes: Double, added: Int, deleted: Int, confidence: Confidence = .unspecified, chat: String = ""
    ) -> Session {
      let isWorking = kind == .inProgress
      let page = kind == .merge ? "https://proof.bossanova.dev/acme/\(id)" : ""
      var s = Session(
        id: id, title: title, repoID: "r-\(repo)", repoDisplayName: repo, repoOriginURL: "https://github.com/acme/\(repo)", organizationID: org.id,
        daemonID: "d-studio", branchName: "acm-\(ticket)", baseBranch: "main", prNumber: pr, prURL: "https://github.com/acme/\(repo)/pull/\(pr)",
        prAuthorLogin: "alex", prTargetBranch: "main", prHeadSHA: "f4dd792", prAddedLines: added, prDeletedLines: deleted, prChangedFiles: 8,
        checks: isWorking ? .pending : .passed, trackerID: "ACM-\(ticket)", trackerURL: "https://linear.app/acme/issue/ACM-\(ticket)",
        agentName: agent, hasActiveChat: isWorking, chatCount: 1, workingChatCount: isWorking ? 1 : 0,
        attention: Attention(
          kind: kind, sentence: sentence, since: ago(minutes), targetChatID: chat, proofURL: page, confidence: confidence, statusPhrase: phrase),
        createdAt: ago(minutes + 60), updatedAt: ago(minutes))
      (s.prProofURL, s.isPROpen) = (page, true)
      return s
    }
    sessions = [
      session(
        "coupon", "Apply one coupon per order", "checkout", pr: 652, ticket: 207, kind: .question, phrase: "? question",
        sentence: "Claude asked: If a shopper enters a second code, which one counts?", minutes: 4, added: 96, deleted: 31, chat: Self.storeQuestionChatID),
      session(
        "delivery", "Show delivery date at checkout", "storefront", pr: 1284, ticket: 214, kind: .merge, phrase: "✓ merge",
        sentence: "Verified with high confidence; ready to merge", minutes: 1, added: 27, deleted: 0, confidence: .high),
      session(
        "redis", "Move sessions to Redis", "api", pr: 918, ticket: 178, agent: "codex", kind: .review, phrase: "review",
        sentence: "Checks pass. It changes where sessions are stored, so it waits for you", minutes: 18, added: 412, deleted: 96, confidence: .moderate),
      session(
        "promo", "Rate limit the promo endpoint", "api", pr: 923, ticket: 221, kind: .inProgress, phrase: "checking 4/6", minutes: 2, added: 74, deleted: 6,
        chat: Self.storeTerminalChatID),
      session(
        "stripe", "Update Stripe to v19", "checkout", pr: 655, ticket: 209, agent: "codex", kind: .inProgress, phrase: "building", minutes: 5, added: 58, deleted: 49),
      session("cart", "Keep the cart when the app restarts", "mobile", pr: 377, ticket: 211, kind: .inProgress, phrase: "reviewing", minutes: 9, added: 71, deleted: 12),
      session("search", "Speed up product search", "api", pr: 921, ticket: 202, agent: "codex", kind: .inProgress, phrase: "verifying", minutes: 12, added: 163, deleted: 88),
    ]
    func chat(_ session: String, _ id: String, _ title: String, _ agent: String, _ status: ChatStatus, minutes: Double, preview: String = "") -> [Chat] {
      [Chat(id: id, sessionID: session, title: title, agentName: agent, preview: preview, status: status, createdAt: ago(minutes + 60), updatedAt: ago(minutes))]
    }
    chats = [
      "coupon": chat("coupon", Self.storeQuestionChatID, "Build ACM-207", "claude", .question, minutes: 4),
      "delivery": chat("delivery", "c-delivery", "Build ACM-214", "claude", .idle, minutes: 1),
      "redis": chat("redis", "c-redis", "Build ACM-178", "codex", .idle, minutes: 18),
      "promo": chat("promo", Self.storeTerminalChatID, "Build ACM-221", "claude", .working, minutes: 2, preview: Self.storeTerminal),
      "stripe": chat("stripe", "c-stripe", "Build ACM-209", "codex", .working, minutes: 5),
      "cart": chat("cart", "c-cart", "Build ACM-211", "claude", .working, minutes: 9),
      "search": chat("search", "c-search", "Build ACM-202", "codex", .working, minutes: 12),
    ]
    let format = ISO8601DateFormatter()
    func step(_ verb: String, _ object: String, seconds: Double) -> Transcript {
      Transcript(messages: [ChatMessage(id: 1, role: .tool, text: "", timestamp: format.string(from: now.addingTimeInterval(-seconds)), stepVerb: verb, stepObject: object)])
    }
    transcripts = [
      Self.storeQuestionChatID: Transcript(messages: [
        ChatMessage(id: 0, role: .user, text: "Build ACM-207: an order takes one coupon."),
        ChatMessage(id: 1, role: .tool, text: "", stepVerb: "Read", stepObject: "pricing/apply_coupon.go"),
        ChatMessage(id: 2, role: .tool, text: "", stepVerb: "Edit", stepObject: "pricing/apply_coupon.go"),
        ChatMessage(
          id: 3, role: .assistant,
          text: """
            The cart checked for one code, but the payment step added each applied coupon on its own. Both now call one function, and an order holds a single code.

            - `applyCoupon` is the only place a discount is worked out
            - 41 coupon tests pass, 6 of them new

            The ticket leaves one thing open: what happens when a shopper who already has a code enters another.
            """),
        ChatMessage(
          id: 4, role: .assistant, text: "If a shopper enters a second code, which one counts?",
          question: ChatQuestion(
            id: "q-coupon", title: "Second code", text: "If a shopper enters a second code, which one counts?",
            options: ["The one that saves the shopper more", "The first one, and tell them why", "The latest one they entered"])),
      ]),
      Self.storeTerminalChatID: step("Ran", "go test -race ./internal/limit", seconds: 18),
      "c-stripe": step("Edited", "payments/stripe_client.ts", seconds: 40),
      "c-cart": step("Read", "CartStore.swift", seconds: 65),
      "c-search": step("Ran", "make bench-search", seconds: 90),
    ]
  }

  /// What the terminal in the pictures shows, drawn as Claude Code draws it. The fake terminal ends
  /// it with its own prompt.
  private static let storeTerminal: String = {
    let (bold, dim, red, green, cyan, plain) = ("\u{1B}[1m", "\u{1B}[2m", "\u{1B}[31m", "\u{1B}[32m", "\u{1B}[36m", "\u{1B}[0m")
    let dot = "\(green)●\(plain)"
    return [
      "", "\(bold)> Rate limit the promo endpoint\(plain)", "",
      "\(dot) Reading the handler and its tests.", "",
      "\(dot) \(bold)Read\(plain)(internal/http/promo.go)", "  \(dim)⎿  Read 84 lines\(plain)", "",
      "\(dot) \(bold)Update\(plain)(internal/limit/promo.go)",
      "  \(dim)⎿  Added 3 lines, removed 1 line\(plain)",
      "     \(dim)40\(plain)   func promoLimit() rate.Limit {",
      "     \(red)41 -   return rate.Inf\(plain)",
      "     \(green)41 +   return rate.Every(time.Second)\(plain)",
      "     \(dim)42\(plain)   }",
      "     \(green)43 + \(plain)",
      "     \(green)44 + const promoBurst = 5\(plain)", "",
      "\(dot) \(bold)Update\(plain)(internal/http/promo.go)",
      "  \(dim)⎿  Added 4 lines\(plain)",
      "     \(green)27 +   if !limiter.Allow(shopper) {\(plain)",
      "     \(green)28 +     retryAfter(w, limiter.Next(shopper))\(plain)",
      "     \(green)29 +     return\(plain)",
      "     \(green)30 +   }\(plain)", "",
      "\(dot) \(bold)Bash\(plain)(go test -race ./internal/limit)",
      "  \(dim)⎿\(plain)  ok  acme/api/internal/limit  1.84s",
      "     18 passed, 0 failed", "",
      "\(dot) Each shopper gets five tries at once,", "  then one a second. After that the answer", "  is a 429 that says when to try again.", "",
      "\(dot) \(bold)Bash\(plain)(make lint)", "  \(dim)⎿\(plain)  0 issues", "",
      "\(dot) \(bold)Update\(plain)(docs/api/promo.md)",
      "  \(dim)⎿  Added 3 lines\(plain)",
      "     \(green)12 + ## Limits\(plain)",
      "     \(green)13 + Five tries at once, then one a second.\(plain)",
      "     \(green)14 + A 429 says when to try again.\(plain)", "",
      "\(dot) \(bold)Bash\(plain)(git push)", "  \(dim)⎿\(plain)  acm-221 -> acm-221", "",
      "\(dot) Pull request #923 is open. Four of its", "  six checks have passed.", "",
      "\(cyan)✻\(plain) Running the other checks… \(dim)(1m 12s)\(plain)", "",
    ].joined(separator: "\r\n")
  }()
}
