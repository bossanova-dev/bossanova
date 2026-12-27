import BossCore
import Foundation

extension FakeBackend {
  /// The fixed moment preview data is relative to. Screenshot runs pin the clock here too, so
  /// ages such as "4h" never change between runs.
  public static let previewNow = Date(timeIntervalSince1970: 1_795_910_400)

  public static func preview() -> FakeBackend { FakeBackend(.preview) }
}

extension FakeBackend.World {
  /// Has the session's asking chat register two tasks, so its attention names the first.
  public mutating func askTasks(of id: String) {
    guard let i = sessions.firstIndex(where: { $0.id == id }) else { return }
    let chat = sessions[i].attention.targetChatID
    // Shared with the members, so the tasks can be handed to one.
    for j in organizations.indices where organizations[j].id == sessions[i].organizationID {
      organizations[j].isMemberSessionSharingEnabled = true
    }
    if members[sessions[i].organizationID, default: []].isEmpty {
      members[sessions[i].organizationID] = [OrganizationMember(id: "u-sam", name: "Sam Lee", email: "sam@example.com", userID: "u-sam")]
    }
    sessions[i].humanTasks = [
      HumanTask(
        id: "task-plan", chatID: chat, title: "Which plan do we show first?",
        body: "Both prices are live. **Pro** earns more, but most people start on **Free**.\n\n- Pro: $20 a month\n- Free: one session",
        options: ["Pro", "Free"], createdAt: sessions[i].updatedAt),
      HumanTask(id: "task-pay", chatID: chat, title: "Pay once with a real card, and tell me what the receipt says", createdAt: sessions[i].updatedAt),
    ]
    sessions[i].attention = Attention(
      kind: .question, sentence: "Which plan do we show first?", targetChatID: chat, actions: [.answer], humanTaskID: "task-plan")
  }

  /// A small, realistic fleet: every list group, a question waiting, a merge ready, an offline
  /// machine. Previews, tests and the verify driver's screenshots all use it.
  public static var preview: Self {
    let now = FakeBackend.previewNow
    func ago(_ minutes: Double) -> Date { now.addingTimeInterval(-minutes * 60) }
    let org = Organization(id: "org-acme", name: "Acme", isPersonal: false)
    let personal = Organization(id: "org-me", name: "Personal", isPersonal: true)
    let studio = Machine(
      id: "d-studio", hostname: "studio", isOnline: true, organizationID: org.id, activeSessions: 4,
      isEncryptionRequired: true)
    let laptop = Machine(
      id: "d-laptop", hostname: "laptop", isOnline: false, organizationID: org.id, activeSessions: 0,
      isEncryptionRequired: false)
    let web = Repository(
      id: "github.com/acme/web", displayName: "web", originURL: "https://github.com/acme/web",
      organizationID: org.id, machineRepoIDs: [studio.id: "r-web"])
    let api = Repository(
      id: "github.com/acme/api", displayName: "api", originURL: "https://github.com/acme/api",
      organizationID: org.id, machineRepoIDs: [studio.id: "r-api", laptop.id: "r-api-2"])
    let bug = SessionLabel(id: "l-bug", name: "bug", color: "#ff7a85")
    let ui = SessionLabel(id: "l-ui", name: "ui", color: "#8ab4ff")

    func session(
      _ id: String, _ title: String, repo: Repository, pr: Int? = nil, kind: AttentionKind = .unspecified,
      phrase: String = "", sentence: String = "", active: Bool = false, updated: Double, created: Double,
      added: Int = 0, deleted: Int = 0, files: Int = 0, checks: ChecksState = .unknown,
      confidence: Confidence = .unspecified, labels: [SessionLabel] = [], tracker: String? = nil,
      chats: Int? = nil, working: Int? = nil, targetChat: String = "", machine: Machine = studio
    ) -> Session {
      var s = Session(
        id: id, title: title, repoID: repo.machineRepoIDs[machine.id] ?? "", repoDisplayName: repo.displayName,
        repoOriginURL: repo.originURL, organizationID: org.id, daemonID: machine.id,
        branchName: "boss/\(id)", baseBranch: "main", prNumber: pr,
        prURL: pr.map { "https://github.com/acme/\(repo.displayName)/pull/\($0)" },
        prAuthorLogin: "dave", prTargetBranch: "main", prHeadSHA: pr == nil ? "" : "4f9c2a1e8b7d",
        prAddedLines: added, prDeletedLines: deleted, prChangedFiles: files, checks: checks,
        trackerID: tracker, trackerURL: tracker.map { "https://linear.app/acme/issue/\($0)" },
        agentName: "claude", model: "claude-opus-5-5", hasActiveChat: active, chatCount: chats,
        workingChatCount: working,
        attention: Attention(
          kind: kind, sentence: sentence, since: ago(updated), targetChatID: targetChat,
          proofURL: kind == .review || kind == .merge ? "https://proof.bossanova.dev/acme/\(id)" : "",
          confidence: confidence, statusPhrase: phrase),
        labels: labels, hasServeCommand: repo.displayName == "web",
        createdAt: ago(created), updatedAt: ago(updated))
      s.prProofURL = s.attention.proofURL
      return s
    }

    var w = Self()
    w.organizations = [org, personal]
    w.machines = [studio, laptop]
    w.repositories = [api, web]
    w.sessions = [
      session(
        "s-question", "Pick a retry policy for webhook deliveries", repo: api, pr: 4812, kind: .question,
        phrase: "? question", sentence: "The agent asks which retry policy to use.", active: false, updated: 12,
        created: 300, added: 142, deleted: 18, files: 6, checks: .passed, tracker: "BOS-2790", chats: 2, working: 0,
        targetChat: "c-q1"),
      session(
        "s-fix", "Fix flaky terminal resize test", repo: web, pr: 4809, kind: .fix, phrase: "checks failing",
        sentence: "Two checks fail on the latest push.", updated: 34, created: 900, added: 36, deleted: 12, files: 2,
        checks: .failed, labels: [bug], chats: 1, working: 0),
      session(
        "s-merge", "Add keyboard shortcuts sheet", repo: web, pr: 4801, kind: .merge, phrase: "✓ merge",
        sentence: "Checks pass and the proof is verified.", updated: 55, created: 1600, added: 388, deleted: 40,
        files: 11, checks: .passed, confidence: .high, labels: [ui], tracker: "BOS-2611", chats: 1, working: 0),
      session(
        "s-review", "Rotate agent accounts on rate limit", repo: api, pr: 4795, kind: .review, phrase: "review",
        sentence: "Waiting for your review.", updated: 140, created: 2900, added: 1210, deleted: 330, files: 24,
        checks: .passed, confidence: .moderate, chats: 3, working: 0),
      session(
        "s-working", "Stream chat list over the daemon socket", repo: api, pr: 4816, kind: .inProgress,
        phrase: "implementing", active: true, updated: 1, created: 45, added: 88, deleted: 3, files: 4,
        checks: .pending, chats: 1, working: 1),
      session(
        "s-working-2", "Document the design probe", repo: web, kind: .inProgress, phrase: "planning", active: true,
        updated: 6, created: 20, chats: 2, working: 1),
      session(
        "s-idle", "Tidy unused feature flags", repo: web, pr: 4770, kind: .unspecified, phrase: "draft",
        updated: 2880, created: 7200, added: 12, deleted: 240, files: 9, checks: .passed, chats: 1, working: 0),
      session(
        "s-done", "Bump Swift toolchain to 6.3", repo: api, pr: 4760, kind: .done, phrase: "merged",
        updated: 4320, created: 8000, added: 4, deleted: 4, files: 2, checks: .passed, chats: 1, working: 0,
        machine: laptop),
    ]
    w.findings = [
      SetupFinding(id: "agent-cli-on-path", title: "Agent CLI on daemon PATH", status: .ok),
      SetupFinding(
        id: "gh-auth", title: "GitHub CLI authenticated in daemon environment", status: .missing,
        evidence: "gh auth status: not logged in", recommendation: "Sign in with the GitHub CLI.",
        fixCommand: "gh auth login"),
      SetupFinding(id: "node-on-daemon-path", title: "Node.js on daemon PATH", status: .missing),
      SetupFinding(id: "tmux-on-daemon-path", title: "tmux on daemon PATH", status: .ok),
      SetupFinding(
        id: "skills-current", title: "Installed skills match daemon version", status: .missing,
        evidence: "no Bossanova skills are installed for any supported agent",
        recommendation: "Install Bossanova skills so coding agents can run Bossanova workflows.",
        fixCommand: "boss skills install"),
    ]
    w.jobs = [
      ScheduledJob(
        id: "j-nightly", machineID: studio.id, machineName: studio.hostname, repoID: "r-web", name: "nightly-deps",
        prompt: "/boss-sweep-deps", schedule: "0 3 * * *", timezone: "Asia/Tokyo", lastRun: .idle,
        lastRunAt: ago(420), nextRunAt: now.addingTimeInterval(16 * 3600)),
      ScheduledJob(
        id: "j-triage", machineID: studio.id, machineName: studio.hostname, repoID: "r-api", name: "triage-sentry",
        prompt: "/boss-triage", schedule: "*/30 * * * *", lastRun: .gated, lastRunAt: ago(12),
        nextRunAt: now.addingTimeInterval(18 * 60)),
      ScheduledJob(
        id: "j-paused", machineID: laptop.id, machineName: laptop.hostname, repoID: "r-api-2", name: "weekly-report",
        prompt: "Summarise the week", schedule: "0 9 * * 1", isEnabled: false),
    ]
    w.triggers = [
      OrgTrigger(
        id: "t-label", name: "Plan labeled issues", isEnabled: true, typeName: "github",
        kind: .github(eventTypes: ["issues.labeled"]), repoOriginURL: "https://github.com/acme/api",
        lastRun: TriggerRun(id: "i1", status: .launched, reason: "matched", receivedAt: ago(42), sessionID: "s-question")),
      OrgTrigger(
        id: "t-deploy", name: "Post-deploy smoke test", isEnabled: false, typeName: "http",
        kind: .http(endpointPath: "/v1/triggers/t-deploy"), repoOriginURL: "https://github.com/acme/web",
        lastRun: TriggerRun(id: "i2", status: .skipped, reason: "trigger_disabled", receivedAt: ago(1500))),
    ]
    w.billing = [
      org.id: OrgBilling(planName: "Team", seatCount: 5, status: "active", renewsAt: now.addingTimeInterval(20 * 86_400), isCloudAccessActive: true)
    ]
    w.apiTokens = [
      APIToken(
        id: "tok-ci", name: "CI pipeline", organizationID: org.id, organizationName: org.name,
        permissions: ["sessions:read", "sessions:write"], expiresAt: now.addingTimeInterval(40 * 86_400)),
      APIToken(id: "tok-dash", name: "Status dashboard", organizationID: org.id, organizationName: org.name, permissions: ["sessions:read"]),
    ]
    w.viewerStatus = ViewerDeviceStatus(isAvailable: true)
    w.viewerDevices = [
      ViewerDevice(id: "viewer-safari", label: "Safari on iPhone", createdAt: ago(25)),
      ViewerDevice(id: "viewer-chrome", label: "Chrome on macOS", createdAt: now.addingTimeInterval(-12 * 86_400)),
    ]
    w.localViewerDevices = [
      LocalViewerDevice(id: "viewer-safari", label: "Safari on iPhone", fingerprint: "R3TV-8LQE-C5YH-2MZK"),
      LocalViewerDevice(
        id: "viewer-chrome", label: "Chrome on macOS", fingerprint: "H6WD-PN4F-X2JS-7QBA", isApproved: true,
        approvedAt: now.addingTimeInterval(-12 * 86_400)),
    ]
    w.pendingDeviceJoins = [
      PendingDeviceJoin(
        id: "join-own-ipad",
        requesterName: "Dana Whitlock",
        requesterEmail: "dana@acme.dev",
        deviceLabel: "Safari on iPad",
        deviceKind: "browser",
        location: ApproximateLocation(
          city: "San Francisco",
          region: "California",
          countryCode: "US",
          latitude: 37.77,
          longitude: -122.42,
          networkPrefix: "198.51.100.0/24"
        ),
        isOtherUser: false,
        organizationName: org.name,
        expiresAt: now.addingTimeInterval(10 * 60)
      ),
      PendingDeviceJoin(
        id: "join-member-macbook",
        requesterName: "Sam Ortiz",
        requesterEmail: "sam@acme.dev",
        deviceLabel: "MacBook Pro",
        deviceKind: "daemon",
        location: ApproximateLocation(
          city: "Austin",
          region: "Texas",
          countryCode: "US",
          latitude: 30.27,
          longitude: -97.74,
          networkPrefix: "203.0.113.0/24"
        ),
        isOtherUser: true,
        organizationName: org.name,
        expiresAt: now.addingTimeInterval(8 * 60)
      ),
    ]
    w.deviceJoinCodes = [
      "join-own-ipad": "482917",
      "join-member-macbook": "731054",
    ]
    w.webhooks = [
      OrgWebhook(
        id: "wh-slack", url: "https://hooks.slack.com/services/T0/B0/x", description: "Team channel",
        eventTypes: ["session.needs_attention", "session.merged"], format: "slack"),
      OrgWebhook(id: "wh-ci", url: "https://ci.acme.dev/bossanova", eventTypes: ["session.merged"], isEnabled: false, format: "json"),
    ]
    w.webhookDeliveries = [
      "wh-slack": [
        WebhookDelivery(id: "d3", eventType: "session.needs_attention", status: "succeeded", attempts: 1, lastResponseCode: 200, createdAt: ago(8)),
        WebhookDelivery(id: "d2", eventType: "session.merged", isTest: true, status: "succeeded", attempts: 1, lastResponseCode: 200, createdAt: ago(95)),
        WebhookDelivery(id: "d1", eventType: "session.merged", status: "failed", attempts: 5, lastResponseCode: 502, lastError: "Bad Gateway", createdAt: ago(3100)),
      ]
    ]
    w.triggerRuns = [
      "t-label": [
        TriggerRun(id: "i1", status: .launched, reason: "matched", eventType: "issues.labeled", receivedAt: ago(42), sessionID: "s-question", daemonID: "d-studio", attempts: 1),
        TriggerRun(id: "i0", status: .filtered, reason: "filter_mismatch", eventType: "issues.labeled", receivedAt: ago(300)),
        TriggerRun(id: "i-1", status: .failed, reason: "placement_unavailable", eventType: "issues.labeled", receivedAt: ago(2900), attempts: 3, errorDetail: "studio was offline"),
      ]
    ]
    w.notes = [
      org.id: [
        OrganizationNote(id: "n1", body: "Run make lint before pushing\n\nCI is slower than the local gate; catch formatting here.", createdAt: ago(600)),
        OrganizationNote(id: "n2", body: "Never touch the billing tables by hand", createdAt: ago(5000)),
      ]
    ]
    w.members = [
      org.id: [
        OrganizationMember(id: "u1", name: "Dana Whitlock", email: "dana@acme.dev", isOwner: true, joinedAt: ago(90_000), lastSeenAt: ago(3), userID: "u1"),
        OrganizationMember(id: "u2", name: "Sam Ortiz", email: "sam@acme.dev", joinedAt: ago(40_000), lastSeenAt: ago(2000), userID: "u2"),
        OrganizationMember(id: "i1", name: "", email: "lee@acme.dev", isInvitePending: true),
      ]
    ]
    let used = AccountUsage(
      util5h: 0.62, util7d: 0.41, reset5h: now.addingTimeInterval(5400), reset7d: now.addingTimeInterval(3 * 86400), fetchedAt: ago(4))
    let spent = AccountUsage(util5h: 1, util7d: 0.88, reset5h: now.addingTimeInterval(1800), fetchedAt: ago(4))
    w.agentAccounts = [
      studio.id: [
        AgentAccountInfo(id: "a1", provider: "claude", label: "work", tier: "Max 20x", checkOutcome: "healthy", usage: used),
        AgentAccountInfo(id: "a2", provider: "claude", label: "personal", tier: "Max 5x", priority: 1, usage: spent),
        AgentAccountInfo(id: "a3", provider: "codex", label: "team", tier: "Pro", priority: 2),
      ]
    ]
    // The work account syncs to both machines; the laptop is offline, so only the studio's copy shows.
    w.syncedAccounts = SyncedAccounts(
      accounts: [
        SyncedAgentAccount(
          id: "sa-work", provider: "claude", label: "work",
          members: [.init(machineID: studio.id, localAccountID: "a1"), .init(machineID: laptop.id, localAccountID: "a9")]),
        SyncedAgentAccount(id: "sa-team", provider: "codex", label: "team", members: [.init(machineID: studio.id, localAccountID: "a3")]),
        SyncedAgentAccount(
          id: "sa-team-laptop", provider: "codex", label: "team", priority: 4, members: [.init(machineID: laptop.id, localAccountID: "a8")]),
      ],
      suggestions: [.init(firstID: "sa-team", secondID: "sa-team-laptop")])
    w.labels = [bug, ui, SessionLabel(id: "l-infra", name: "infra", color: "#b48cff")]
    w.timelines = [
      "s-merge": [
        TimelineStep(id: 0, at: ago(1600), title: "Session started", detail: "boss-build on studio"),
        TimelineStep(id: 1, at: ago(1500), title: "Draft PR opened", detail: "#4801"),
        TimelineStep(id: 2, at: ago(300), title: "Checks passed"),
        TimelineStep(id: 3, at: ago(120), title: "Proof verified", detail: "High confidence"),
        TimelineStep(id: 4, at: ago(55), title: "Waiting for your merge", state: .current),
      ]
    ]
    w.chats = [
      "s-question": [
        Chat(id: "c-q1", sessionID: "s-question", title: "boss-build", agentName: "claude", preview: "Which retry policy should deliveries use?", status: .question, createdAt: ago(300), updatedAt: ago(12)),
        Chat(id: "c-q2", sessionID: "s-question", title: "review", agentName: "codex", preview: "No blocking findings.", status: .idle, createdAt: ago(200), updatedAt: ago(90)),
      ],
      "s-working": [
        Chat(id: "c-w1", sessionID: "s-working", title: "boss-build", agentName: "claude", preview: "Running make test-bossd", status: .working, createdAt: ago(45), updatedAt: ago(1)),
      ],
      "s-working-2": [
        Chat(id: "c-w2", sessionID: "s-working-2", title: "boss-plan", agentName: "claude", preview: "Reading the probe notes", status: .working, createdAt: ago(20), updatedAt: ago(6)),
      ],
      "s-merge": [
        Chat(id: "c-m1", sessionID: "s-merge", title: "boss-build", agentName: "claude", preview: "Ready to merge.", status: .idle, createdAt: ago(1600), updatedAt: ago(55)),
      ],
      "s-fix": [
        Chat(id: "c-f1", sessionID: "s-fix", title: "repair", agentName: "claude", preview: "The resize test races the PTY.", status: .stopped, createdAt: ago(900), updatedAt: ago(34)),
      ],
    ]
    w.transcripts = [
      "c-q1": Transcript(messages: [
        ChatMessage(id: 0, role: .user, text: "Implement BOS-2790: retry failed webhook deliveries."),
        ChatMessage(id: 1, role: .assistant, text: "I'll start by reading the delivery worker and its tests."),
        ChatMessage(id: 2, role: .tool, text: "", stepVerb: "Read", stepObject: "services/bosso/internal/webhook/deliver.go"),
        ChatMessage(id: 3, role: .tool, text: "", stepVerb: "Edit", stepObject: "services/bosso/internal/webhook/retry.go"),
        ChatMessage(
          id: 4, role: .assistant,
          text: "Deliveries now retry through **one** helper:\n\n```go\nfunc retryDelay(attempt int) time.Duration {\n\treturn min(time.Second<<attempt, 5*time.Minute)\n}\n```\n\nBut the ticket doesn't say how aggressively."),
        ChatMessage(
          id: 5, role: .assistant, text: "Which retry policy should deliveries use?",
          question: ChatQuestion(
            id: "q-1", title: "Retry policy", text: "Which retry policy should deliveries use?",
            options: ["Exponential, 5 attempts over an hour", "Fixed, every 5 minutes for a day", "No retries"])),
      ]),
      "c-w1": Transcript(messages: [
        ChatMessage(id: 0, role: .user, text: "Stream the chat list over the daemon socket."),
        ChatMessage(id: 1, role: .assistant, text: "Wiring WatchChats through the unix-socket transport."),
        ChatMessage(id: 2, role: .tool, text: "", timestamp: ISO8601DateFormatter().string(from: ago(1.0 / 3)), stepVerb: "Ran", stepObject: "make test-bossd"),
      ]),
      "c-w2": Transcript(messages: [
        ChatMessage(id: 0, role: .user, text: "Write up what the design probe measures."),
        ChatMessage(id: 1, role: .tool, text: "", timestamp: ISO8601DateFormatter().string(from: ago(6)), stepVerb: "Read", stepObject: "docs/design/probe.md"),
      ]),
    ]
    return w
  }
}
