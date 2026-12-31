import BossCore
import BossCrypto
import BossProto
import Connect
import Foundation
import SwiftProtobuf

// The settings and organization administration CloudBackend speaks: scheduled jobs, repository
// and machine settings, notes and members, triggers, webhooks, review-page hosting, billing,
// API tokens, the person's profile and preferences, and agents.
extension CloudBackend {
  public func triggers(organizationID: String) async throws -> [OrgTrigger] {
    var req = Bossanova_V1_ListTriggersRequest()
    req.organizationID = organizationID
    return try call(await client.listTriggers(request: req, headers: [:])).triggers.map(OrgTrigger.init)
      .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
  }

  public func triggerEventNames() async throws -> [String: String] {
    let catalog = try call(await client.getTriggerCatalog(request: .init(), headers: [:])).catalog
    var names: [String: String] = [:]
    for type in catalog.types {
      for e in type.eventTypes where !e.displayName.isEmpty { names[e.id] = e.displayName }
    }
    return names
  }

  public func setTriggerEnabled(id: String, _ on: Bool) async throws {
    var req = Bossanova_V1_UpdateTriggerRequest()
    req.id = id
    req.isEnabled = on
    _ = try call(await client.updateTrigger(request: req, headers: [:]))
  }

  public func deleteTrigger(id: String) async throws {
    var req = Bossanova_V1_DeleteTriggerRequest()
    req.id = id
    _ = try call(await client.deleteTrigger(request: req, headers: [:]))
  }

  public func rotateTriggerSecret(id: String) async throws -> String {
    var req = Bossanova_V1_RotateTriggerSecretRequest()
    req.id = id
    return try call(await client.rotateTriggerSecret(request: req, headers: [:])).secret
  }

  public func triggerRuns(id: String) async throws -> [TriggerRun] {
    var req = Bossanova_V1_ListTriggerInvocationsRequest()
    req.triggerID = id
    req.limit = 25
    return try call(await client.listTriggerInvocations(request: req, headers: [:])).invocations.map(TriggerRun.init)
  }

  public func webhooks(organizationID: String) async throws -> [OrgWebhook] {
    var req = Bossanova_V1_ListSessionWebhooksRequest()
    req.organizationID = organizationID
    return try call(await client.listSessionWebhooks(request: req, headers: owner(of: req.organizationID))).webhooks.map(OrgWebhook.init)
      .sorted { $0.title.localizedStandardCompare($1.title) == .orderedAscending }
  }

  public func webhookChoices(organizationID: String) async throws -> (formats: [WebhookChoice], events: [WebhookChoice]) {
    var formats = Bossanova_V1_ListSessionWebhookFormatsRequest()
    formats.organizationID = organizationID
    var events = Bossanova_V1_ListSessionWebhookEventTypesRequest()
    events.organizationID = organizationID
    async let f = client.listSessionWebhookFormats(request: formats, headers: owner(of: formats.organizationID))
    async let e = client.listSessionWebhookEventTypes(request: events, headers: owner(of: events.organizationID))
    return try (
      call(await f).formats.map { WebhookChoice(id: $0.id, label: $0.displayLabel.isEmpty ? $0.id : $0.displayLabel, detail: $0.description_p) },
      call(await e).eventTypes.map { WebhookChoice(id: $0.type, label: $0.type, detail: $0.description_p) }.sorted { $0.id < $1.id }
    )
  }

  public func saveWebhook(organizationID: String, _ draft: WebhookDraft, existing: OrgWebhook?) async throws -> (webhook: OrgWebhook, secret: String?) {
    let url = draft.url.trimmingCharacters(in: .whitespaces)
    let name = draft.name.trimmingCharacters(in: .whitespaces)
    guard let existing else {
      var req = Bossanova_V1_CreateSessionWebhookRequest()
      req.organizationID = organizationID
      req.url = url
      req.description_p = name
      req.eventTypes = draft.eventTypes.sorted()
      req.isEnabled = true
      req.format = draft.format
      req.contentMode = draft.isFullContent ? .full : .metadata
      let made = try call(await client.createSessionWebhook(request: req, headers: owner(of: req.organizationID)))
      return (OrgWebhook(made.webhook), made.secret)
    }
    let stored = WebhookDraft(existing)
    var req = Bossanova_V1_UpdateSessionWebhookRequest()
    req.organizationID = organizationID
    req.id = existing.id
    req.url = url
    req.description_p = name
    req.eventTypes = draft.eventTypes.sorted()
    req.shouldReplaceEventTypes = true
    req.isEnabled = draft.isEnabled
    // Sent only when changed: an unchanged format fails if the server has since dropped it.
    if draft.format != stored.format { req.format = draft.format }
    if draft.isFullContent != stored.isFullContent { req.contentMode = draft.isFullContent ? .full : .metadata }
    return (OrgWebhook(try call(await client.updateSessionWebhook(request: req, headers: owner(of: req.organizationID))).webhook), nil)
  }

  public func setWebhookEnabled(organizationID: String, id: String, _ on: Bool) async throws {
    // Only is_enabled is sent, so a toggle never rewrites the URL or events from a stale row.
    var req = Bossanova_V1_UpdateSessionWebhookRequest()
    req.organizationID = organizationID
    req.id = id
    req.isEnabled = on
    _ = try call(await client.updateSessionWebhook(request: req, headers: owner(of: req.organizationID)))
  }

  public func deleteWebhook(organizationID: String, id: String) async throws {
    var req = Bossanova_V1_DeleteSessionWebhookRequest()
    req.organizationID = organizationID
    req.id = id
    _ = try call(await client.deleteSessionWebhook(request: req, headers: owner(of: req.organizationID)))
  }

  public func rotateWebhookSecret(organizationID: String, id: String) async throws -> String {
    var req = Bossanova_V1_RotateSessionWebhookSecretRequest()
    req.organizationID = organizationID
    req.id = id
    return try call(await client.rotateSessionWebhookSecret(request: req, headers: owner(of: req.organizationID))).secret
  }

  public func sendWebhookTest(organizationID: String, id: String, eventType: String) async throws -> WebhookDelivery {
    var req = Bossanova_V1_SendSessionWebhookTestEventRequest()
    req.organizationID = organizationID
    req.webhookID = id
    req.eventType = eventType
    return WebhookDelivery(try call(await client.sendSessionWebhookTestEvent(request: req, headers: owner(of: req.organizationID))).delivery)
  }

  public func webhookDeliveries(organizationID: String, id: String) async throws -> [WebhookDelivery] {
    var req = Bossanova_V1_ListSessionWebhookDeliveriesRequest()
    req.organizationID = organizationID
    req.webhookID = id
    req.pageSize = 25
    return try call(await client.listSessionWebhookDeliveries(request: req, headers: owner(of: req.organizationID))).deliveries.map(WebhookDelivery.init)
  }

  public func proofHosting(organizationID: String) async throws -> ProofHosting {
    var req = Bossanova_V1_GetOrganizationProofHostingRequest()
    req.organizationID = organizationID
    let h = try call(await client.getOrganizationProofHosting(request: req, headers: [:])).proofHosting
    return ProofHosting(isEnabled: h.isEnabled, isLinkSharingEnabled: h.isLinkSharingEnabled)
  }

  public func setProofHosting(organizationID: String, _ hosting: ProofHosting) async throws -> ProofHosting {
    var req = Bossanova_V1_SetOrganizationProofHostingRequest()
    req.organizationID = organizationID
    req.isEnabled = hosting.isEnabled
    req.isLinkSharingEnabled = hosting.isLinkSharingEnabled
    let h = try call(await client.setOrganizationProofHosting(request: req, headers: owner(of: req.organizationID))).proofHosting
    return ProofHosting(isEnabled: h.isEnabled, isLinkSharingEnabled: h.isLinkSharingEnabled)
  }

  public func billing(organizationID: String) async throws -> OrgBilling {
    var req = Bossanova_V1_GetOrganizationBillingRequest()
    req.organizationID = organizationID
    let b = try call(await client.getOrganizationBilling(request: req, headers: [:])).billing
    // Only words the page, so a failed read leaves it as it was before the free plan.
    let access = try? call(await client.getCloudAccessStatus(request: .init(), headers: [:])).status
    return OrgBilling(
      planName: b.planName, seatCount: Int(b.seatCount), status: b.subscriptionStatus,
      renewsAt: b.hasRenewsAt ? b.renewsAt.dateValue : nil, endsAt: b.hasEndsAt ? b.endsAt.dateValue : nil,
      trialEndsAt: b.hasTrialEndsAt ? b.trialEndsAt.dateValue : nil, isCloudAccessActive: b.isCloudAccessActive,
      freePlan: access.flatMap(freePlan))
  }

  public func freePlan() async throws -> FreePlan? {
    freePlan(try call(await client.getCloudAccessStatus(request: .init(), headers: [:])).status)
  }

  public func takeFreeDevicePlace() async throws -> FreePlan? {
    freePlan(try call(await client.takeFreeClientPlace(request: .init(), headers: [:])).status)
  }

  public func showComputer(id: String) async throws -> FreePlan? {
    var req = Bossanova_V1_TakeFreeDaemonPlaceRequest()
    req.daemonID = id
    let status = try call(await client.takeFreeDaemonPlace(request: req, headers: [:])).status
    presence.forgetRegistered()
    return freePlan(status)
  }

  private func freePlan(_ s: Bossanova_V1_CloudAccessStatus) -> FreePlan? {
    guard s.isFreeTier else { return nil }
    let thisDevice = contentGate.enrolment?.deviceID
    return FreePlan(
      maxComputers: Int(s.maxDaemonCount), maxDevices: Int(s.maxClientCount),
      computers: s.daemons.map { .init(id: $0.daemonID, name: $0.hostname.isEmpty ? $0.daemonID : $0.hostname, isIncluded: $0.isIncluded) },
      devices: s.clients.map {
        .init(
          id: $0.deviceID, name: $0.label.isEmpty ? "Another device" : $0.label, isIncluded: $0.isIncluded,
          lastUsedAt: $0.hasLastUsedAt ? $0.lastUsedAt.dateValue : nil, isIPhone: $0.kind == .iphone, isThisDevice: $0.deviceID == thisDevice)
      },
      isThisDeviceLeftOut: s.isClientOverLimit)
  }

  public func billingPortalURL(organizationID: String, returnURL: URL) async throws -> URL {
    var req = Bossanova_V1_CreateBillingPortalSessionRequest()
    req.organizationID = organizationID
    req.returnURL = returnURL.absoluteString
    let raw = try call(await client.createBillingPortalSession(request: req, headers: [:])).url
    guard let url = httpsURL(raw) else { throw BackendError(.failed, "The billing portal answered with no usable link") }
    return url
  }

  public func createOrganization(name: String) async throws -> Organization {
    var req = Bossanova_V1_CreateOrganizationRequest()
    req.name = name
    return Organization(try call(await client.createOrganization(request: req, headers: [:])).organization)
  }

  public func renameOrganization(id: String, name: String) async throws {
    var req = Bossanova_V1_RenameOrganizationRequest()
    req.organizationID = id
    req.name = name
    _ = try call(await client.renameOrganization(request: req, headers: owner(of: req.organizationID)))
  }

  public func setMemberSessionSharing(organizationID: String, _ on: Bool) async throws {
    var req = Bossanova_V1_SetMemberSessionSharingRequest()
    req.organizationID = organizationID
    req.isEnabled = on
    _ = try call(await client.setMemberSessionSharing(request: req, headers: owner(of: req.organizationID)))
  }

  public func leaveOrganization(id: String) async throws {
    var req = Bossanova_V1_LeaveOrganizationRequest()
    req.organizationID = id
    _ = try call(await client.leaveOrganization(request: req, headers: [:]))
  }

  public func deleteOrganization(id: String) async throws {
    var req = Bossanova_V1_DeleteOrganizationRequest()
    req.organizationID = id
    _ = try call(await client.deleteOrganization(request: req, headers: owner(of: req.organizationID)))
  }

  public func apiTokens() async throws -> [APIToken] {
    try call(await client.listApitokens(request: .init(), headers: [:])).tokens.map {
      APIToken(
        id: $0.id, name: $0.name, organizationID: $0.organizationID, organizationName: $0.organizationName,
        permissions: $0.permissions, expiresAt: $0.hasExpiresAt ? $0.expiresAt.dateValue : nil,
        revokedAt: $0.hasRevokedAt ? $0.revokedAt.dateValue : nil)
    }
  }

  public func permissions() async throws -> (all: [PermissionSpec], effective: [String]) {
    let r = try call(await client.listPermissions(request: .init(), headers: [:]))
    return (r.permissions.map { PermissionSpec(slug: $0.slug, isReadOnly: $0.isReadOnly) }, r.effectivePermissions)
  }

  public func createAPIToken(name: String, organizationID: String, permissions: [String], expiresAt: Date?) async throws -> String {
    var req = Bossanova_V1_CreateAPITokenRequest()
    req.name = name
    req.organizationID = organizationID
    req.permissions = permissions
    if let expiresAt { req.expiresAt = .init(date: expiresAt) }
    return try call(await client.createApitoken(request: req, headers: [:])).plaintext
  }

  public func revokeAPIToken(id: String) async throws {
    var req = Bossanova_V1_RevokeAPITokenRequest()
    req.id = id
    _ = try call(await client.revokeApitoken(request: req, headers: [:]))
  }

  public func viewerDevices() async throws -> [ViewerDevice] {
    try call(await client.listViewerDevices(request: .init(), headers: [:])).viewerDevices.map {
      ViewerDevice(id: $0.id, label: $0.label, createdAt: $0.hasCreatedAt ? $0.createdAt.dateValue : nil)
    }
  }

  public func deleteViewerDevice(id: String) async throws {
    var req = Bossanova_V1_DeleteViewerDeviceRequest()
    req.id = id
    _ = try call(await client.deleteViewerDevice(request: req, headers: [:]))
  }

  /// The machine's agents, the one it runs when none is chosen first. Only the machine's owner
  /// reads its settings; anyone else gets the daemon's order, as on the web.
  public func agents(machineID: String) async throws -> [String] {
    var req = Bossanova_V1_ProxyListAgentsRequest()
    req.daemonID = machineID
    let names = try call(await client.proxyListAgents(request: req, headers: [:])).agents.map(\.name)
    var settings = Bossanova_V1_ProxyGetDaemonSettingsRequest()
    settings.daemonID = machineID
    let preferred = (try? call(await client.proxyGetDaemonSettings(request: settings, headers: [:])).settings.defaultAgent) ?? ""
    return AgentChoice.defaultFirst(names, defaultAgent: preferred)
  }

  public func agentModels(machineID: String, agent: String) async throws -> [AgentModel] {
    var req = Bossanova_V1_ProxyListAgentModelsRequest()
    req.daemonID = machineID
    req.agentName = agent
    return try call(await client.proxyListAgentModels(request: req, headers: [:])).models.map {
      AgentModel(
        id: $0.id, displayName: $0.displayName, detail: $0.description_p, supportedEfforts: $0.supportedEfforts,
        defaultEffort: $0.defaultEffort, isDefault: $0.isDefault)
    }
  }

  public func githubLogin() async throws -> String? {
    let r = try call(await client.getUserGitHubIdentity(request: .init(), headers: [:]))
    return r.hasIdentity && !r.identity.githubLogin.isEmpty ? r.identity.githubLogin : nil
  }

  public func renameUser(_ name: String) async throws -> String {
    var req = Bossanova_V1_UpdateUserProfileRequest()
    req.name = name
    let r = try call(await client.updateUserProfile(request: req, headers: [:]))
    return r.hasProfile ? r.profile.name : name
  }

  public func accountPreferences() async throws -> AccountPreferences {
    let p = try call(await client.getUserPreferences(request: .init(), headers: [:])).preferences
    return AccountPreferences(
      theme: p.theme == .light ? .light : p.theme == .dark ? .dark : .system,
      opensOnReviewPage: p.sessionOpenTarget != .chat, layout: p.sessionsLayout == .list ? .list : .board,
      showIdle: p.isIdleShown, pinnedActions: p.pinnedActions, isNotifyAllOrgs: p.isNotifyAllOrgs,
      isSaved: p.hasUpdatedAt, grouping: ListGrouping(wire: p.sessionsDisplay.grouping),
      subSessions: SubSessions(wire: p.sessionsDisplay.subSessions))
  }

  public func updateAccountPreferences(_ patch: PreferencesPatch) async throws {
    var req = Bossanova_V1_UpdateUserPreferencesRequest()
    if let t = patch.theme {
      switch t {
      case .system: req.theme = .system
      case .light: req.theme = .light
      case .dark: req.theme = .dark
      }
    }
    if let o = patch.opensOnReviewPage { req.sessionOpenTarget = o ? .proof : .chat }
    if let l = patch.layout { req.sessionsLayout = l == .list ? .list : .board }
    if let i = patch.showIdle { req.isIdleShown = i }
    if let ids = patch.pinnedActions { req.pinnedActions.actions = ids }
    if let all = patch.isNotifyAllOrgs { req.isNotifyAllOrgs = all }
    if patch.grouping != nil || patch.subSessions != nil {
      let p = try call(await client.getUserPreferences(request: .init(), headers: [:])).preferences
      req.sessionsDisplay = p.sessionsDisplay.applying(
        grouping: patch.grouping, subSessions: patch.subSessions, hadStored: p.hasSessionsDisplay)
    }
    _ = try call(await client.updateUserPreferences(request: req, headers: [:]))
  }

  public func registerPushDevice(token: String, isSandbox: Bool, purpose: PushPurpose) async throws {
    var req = Bossanova_V1_RegisterPushDeviceRequest()
    req.token = token
    req.environment = isSandbox ? .sandbox : .production
    req.purpose =
      switch purpose {
      case .notification: .unspecified
      case .liveStatus: .liveStatus
      case .liveStatusStart: .liveStatusStart
      }
    _ = try call(await client.registerPushDevice(request: req, headers: [:]))
  }

  public func unregisterPushDevice(token: String) async throws {
    var req = Bossanova_V1_UnregisterPushDeviceRequest()
    req.token = token
    _ = try call(await client.unregisterPushDevice(request: req, headers: [:]))
  }

  public func contentKeys() async throws -> [KeyRef: Data] {
    guard let sealer else { return [:] }
    return try await sealer.keys.all()
  }

  public func scheduledJobs() async throws -> [ScheduledJob] {
    let req = Bossanova_V1_ProxyListCronJobsRequest()
    let headers = try await signed(ViewerCommand.listCronJobs(req), for: .everyMachine)
    return try call(await client.proxyListCronJobs(request: req, headers: headers)).jobs.map {
      ScheduledJob($0.job, machineID: $0.daemonID, machineName: $0.daemonHostname)
    }
  }

  /// The organization bosso checks a sealed cron body against: the job's repository organization,
  /// the personal organization for a repository no organization claims, or the machine's claim
  /// organization for a job with no repository. Empty when it cannot be read, so the sealer refuses.
  func organizationID(for job: ScheduledJob) async -> String {
    if job.repoID.isEmpty {
      return ((try? await machines()) ?? []).first { $0.id == job.machineID }?.organizationID ?? ""
    }
    let repositories = (try? await repositories()) ?? []
    guard let repository = repositories.first(where: { $0.machineRepoIDs[job.machineID] == job.repoID }) else {
      return ""
    }
    return repository.organizationID.isEmpty ? await personalOrganizationID() : repository.organizationID
  }

  public func setJobEnabled(_ job: ScheduledJob, _ enabled: Bool) async throws {
    var req = Bossanova_V1_ProxyUpdateCronJobRequest()
    req.daemonID = job.machineID
    req.id = job.id
    req.isEnabled = enabled
    req.organizationID = await organizationID(for: job)
    let (sealed, headers) = try await sealedAndSigned(req, for: .machine(job.machineID), arm: ViewerCommand.updateCronJob)
    _ = try Self.scheduleResult(await client.proxyUpdateCronJob(request: sealed, headers: headers))
  }

  public func runJobNow(_ job: ScheduledJob) async throws -> String? {
    var req = Bossanova_V1_ProxyRunCronJobNowRequest()
    req.daemonID = job.machineID
    req.id = job.id
    let headers = try await signed(ViewerCommand.runCronJobNow(req), for: .machine(job.machineID))
    let r = try Self.scheduleResult(await client.proxyRunCronJobNow(request: req, headers: headers))
    return r.skippedReason.isEmpty ? nil : r.skippedReason
  }

  public func saveJob(_ job: ScheduledJob) async throws -> ScheduledJob {
    let stored: Bossanova_V1_CronJob
    let organizationID = await organizationID(for: job)
    if job.id.isEmpty {
      var req = Bossanova_V1_ProxyCreateCronJobRequest()
      req.organizationID = organizationID
      req.daemonID = job.machineID
      req.repoID = job.repoID
      req.name = job.name
      req.prompt = job.prompt
      req.schedule = job.schedule
      req.timezone = job.timezone
      req.isEnabled = job.isEnabled
      req.targetChatID = job.targetChatID
      job.writeLimits(to: &req)
      let (sealed, headers) = try await sealedAndSigned(req, for: .machine(job.machineID), arm: ViewerCommand.createCronJob)
      stored = try call(await client.proxyCreateCronJob(request: sealed, headers: headers)).job
      if stored.targetChatID != job.targetChatID {
        try await deleteJob(ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName))
        throw ScheduledJob.targetDropped
      }
      let saved = ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName)
      if !job.hasLimits(in: saved) {
        // Deleted, so a second press of Add makes one job and not two.
        try await deleteJob(saved)
        throw ScheduledJob.limitsDropped
      }
    } else {
      var req = Bossanova_V1_ProxyUpdateCronJobRequest()
      req.organizationID = organizationID
      req.daemonID = job.machineID
      req.id = job.id
      req.name = job.name
      req.prompt = job.prompt
      req.schedule = job.schedule
      req.timezone = job.timezone
      req.isEnabled = job.isEnabled
      if let target = job.changedTargetChatID {
        req.targetChatID = target
        if !target.isEmpty && job.cancelsInProgress { req.concurrencyPolicy = .skip }
      }
      job.writeLimits(to: &req)
      let (sealed, headers) = try await sealedAndSigned(req, for: .machine(job.machineID), arm: ViewerCommand.updateCronJob)
      stored = try call(await client.proxyUpdateCronJob(request: sealed, headers: headers)).job
      if let target = job.changedTargetChatID, stored.targetChatID != target { throw ScheduledJob.targetDropped }
      if !job.hasLimits(in: ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName)) {
        if let back = job.withoutDroppedLimit { _ = try await saveJob(back) }
        throw ScheduledJob.limitsDropped
      }
    }
    return ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName)
  }

  public func deleteJob(_ job: ScheduledJob) async throws {
    var req = Bossanova_V1_ProxyDeleteCronJobRequest()
    req.daemonID = job.machineID
    req.id = job.id
    let headers = try await signed(ViewerCommand.deleteCronJob(req), for: .machine(job.machineID))
    _ = try call(await client.proxyDeleteCronJob(request: req, headers: headers))
  }

  public func notes(organizationID: String) async throws -> [OrganizationNote] {
    var req = Bossanova_V1_ListOrganizationNotesRequest()
    req.organizationID = organizationID
    req.pageSize = 200
    return try call(await client.listOrganizationNotes(request: req, headers: [:])).notes.map(OrganizationNote.init)
  }

  public func addNote(organizationID: String, body: String) async throws {
    var req = Bossanova_V1_CreateOrganizationNoteRequest()
    req.organizationID = organizationID
    req.body = body
    req.idempotencyKey = UUID().uuidString.lowercased()
    let response = await client.createOrganizationNote(request: req, headers: [:])
    if case .failure(let e) = response.result, let quota = Self.spentQuota(e) { throw NoteQuotaExceeded(quota: quota) }
    _ = try call(response)
  }

  /// The quota a ResourceExhausted write carries in its OrganizationNoteQuotaExceeded detail; nil
  /// for any other error, or an exhausted one without the detail.
  static func spentQuota(_ e: ConnectError) -> NoteQuota? {
    guard e.code == .resourceExhausted else { return nil }
    let details: [Bossanova_V1_OrganizationNoteQuotaExceeded] = e.unpackedDetails()
    return details.first.flatMap { $0.hasQuota ? NoteQuota($0.quota) : nil }
  }

  public func noteQuota(organizationID: String) async throws -> NoteQuota {
    var req = Bossanova_V1_GetOrganizationNoteQuotaRequest()
    req.organizationID = organizationID
    return NoteQuota(try call(await client.getOrganizationNoteQuota(request: req, headers: [:])).quota)
  }

  public func deleteNote(organizationID: String, id: String) async throws {
    var req = Bossanova_V1_DeleteOrganizationNoteRequest()
    req.organizationID = organizationID
    req.id = id
    _ = try call(await client.deleteOrganizationNote(request: req, headers: [:]))
  }

  public func members(organizationID: String) async throws -> [OrganizationMember] {
    var req = Bossanova_V1_ListOrganizationMembersRequest()
    req.organizationID = organizationID
    return try call(await client.listOrganizationMembers(request: req, headers: [:])).members.map(OrganizationMember.init)
  }

  public func setMemberRole(organizationID: String, _ member: OrganizationMember, isOwner: Bool) async throws {
    var req = Bossanova_V1_SetOrganizationMemberRoleRequest()
    req.organizationID = organizationID
    req.userID = member.userID
    req.workosMembershipID = member.workosMembershipID
    req.role = isOwner ? .owner : .user
    _ = try call(await client.setOrganizationMemberRole(request: req, headers: owner(of: req.organizationID)))
  }

  public func inviteMember(organizationID: String, email: String, isOwner: Bool) async throws {
    var req = Bossanova_V1_InviteOrganizationMemberRequest()
    req.organizationID = organizationID
    req.email = email
    req.role = isOwner ? .owner : .user
    _ = try call(await client.inviteOrganizationMember(request: req, headers: owner(of: req.organizationID)))
  }

  /// A pending invitation goes by its id; a member by its user and membership ids.
  public func removeMember(organizationID: String, _ member: OrganizationMember) async throws {
    var req = Bossanova_V1_RemoveOrganizationMemberRequest()
    req.organizationID = organizationID
    if member.isInvitePending {
      req.invitationID = member.invitationID
    } else {
      req.userID = member.userID
      req.workosMembershipID = member.workosMembershipID
    }
    _ = try call(await client.removeOrganizationMember(request: req, headers: owner(of: req.organizationID)))
  }

  public func repoSettings(_ repo: Repository, machineID: String) async throws -> RepoSettings {
    var req = Bossanova_V1_ProxyGetRepoRequest()
    req.daemonID = machineID
    req.repoID = repo.machineRepoIDs[machineID] ?? ""
    return RepoSettings(try call(await client.proxyGetRepo(request: req, headers: [:])).settings)
  }

  public func gitHubUpdates(_ repo: Repository) async throws -> GitHubUpdates {
    // The free plan is refused the App's list, so ask which plan it is first.
    if try call(await client.getCloudAccessStatus(request: .init(), headers: [:])).status.isFreeTier {
      return GitHubUpdates(speed: .withinAMinute, needsCloud: true)
    }
    let app = try call(await client.listGitHubAppRepos(request: .init(), headers: [:]))
    return GitHubUpdates(
      speed: GitHubUpdates.speed(
        of: repo, installed: app.repos.filter(\.installed).map(\.repoOriginURL),
        unconfirmed: app.unverifiedInstallations.map(\.accountLogin)))
  }

  public func gitHubInstallURL() async throws -> URL {
    guard let url = httpsURL(try call(await client.getGitHubAppInstallURL(request: .init(), headers: [:])).installURL) else {
      throw BackendError(.failed, "GitHub’s page could not be opened: the server sent no usable link")
    }
    return url
  }

  public func turnOffInstantUpdates(origin: String) async throws {
    var req = Bossanova_V1_DisconnectGitHubAppRepoRequest()
    req.repoOriginURL = origin
    _ = try call(await client.disconnectGitHubAppRepo(request: req, headers: [:]))
  }

  public func updateRepoSettings(_ repo: Repository, machineID: String, _ s: RepoSettings) async throws {
    var req = Bossanova_V1_ProxyUpdateRepoRequest()
    req.daemonID = machineID
    req.repoID = repo.machineRepoIDs[machineID] ?? ""
    req.displayName = s.displayName
    req.mergeStrategy = s.mergeStrategy == .rebase ? .rebase : s.mergeStrategy == .squash ? .squash : .merge
    req.canAutoMerge = s.canAutoMerge
    req.canAutoMergeDependabot = s.canAutoMergeDependabot
    req.canAutoRepair = s.canAutoRepair
    req.shouldKeepBranchesCurrent = s.shouldKeepBranchesCurrent
    req.shouldArchiveSessionsAfterMerge = s.shouldArchiveSessionsAfterMerge
    req.shouldArchiveSessionsAfterPrClose = s.shouldArchiveSessionsAfterPrClose
    req.shouldArchiveIdleSessions = s.shouldArchiveIdleSessions
    req.shouldCopyEnvFiles = s.shouldCopyEnvFiles
    if let v = s.shouldStackSameCode { req.shouldStackSameCode = v }
    req.canAutoDeleteBranches = s.canAutoDeleteBranches
    req.canAutoRotate = s.canAutoRotate
    if let v = s.lookAfter, v.choice != .unanswered { req.lookAfterPrs = .init(v) }
    if !s.hasSealedScripts {
      req.setupScript = s.setupScript
      req.serveScript = s.serveScript
    }
    if let u = s.updatedAt { req.expectedUpdatedAt = Google_Protobuf_Timestamp(millisecondsOf: u) }
    let headers = try await signed(ViewerCommand.updateRepo(req), for: .machine(machineID))
    _ = try call(await client.proxyUpdateRepo(request: req, headers: headers))
  }

  static func machineSettings(_ d: Bossanova_V1_DaemonSettings) -> MachineSettings {
    let control: String
    switch d.cloudControl {
    case .full: control = CloudAccess.full.label
    case .readOnly: control = CloudAccess.viewOnly.label
    case .private: control = CloudAccess.statusOnly.label
    default: control = "Computer default"
    }
    var settings = MachineSettings(
      name: d.daemonName, worktreeBaseDir: d.worktreeBaseDir, pollIntervalSeconds: Int(d.pollIntervalSeconds),
      defaultAgent: d.defaultAgent, isNotificationsEnabled: d.isNotificationsEnabled,
      isAccountRotationEnabled: d.isAccountRotationEnabled, isProofPagesEnabled: d.isProofPagesEnabled,
      isErrorTrackingEnabled: d.isErrorTrackingEnabled, isEventTracingEnabled: d.isEventTracingEnabled,
      cloudControl: control, hasOwnProofBucket: d.hasOwnProofBucket_p, isEncryptionRequired: d.isEncryptionRequired,
      addedAgents: d.agents.filter(\.isAdded).map { AddedAgent(name: $0.name, title: $0.displayName) })
    // A computer that does not know the settings yet sends none.
    if d.planLeftStartSeconds > 0 {
      settings.planLeft = PlanLeftSettings(
        isOn: d.shouldOfferPlanLeft, keepPercent: Int(d.planLeftKeepPercent), startSeconds: Int(d.planLeftStartSeconds),
        maxWaitingPRs: Int(d.planLeftMaxWaitingPrCount))
    }
    return settings
  }

  public func machineSettings(machineID: String) async throws -> MachineSettings {
    var req = Bossanova_V1_ProxyGetDaemonSettingsRequest()
    req.daemonID = machineID
    return Self.machineSettings(try call(await client.proxyGetDaemonSettings(request: req, headers: [:])).settings)
  }

  public func updateMachineSettings(machineID: String, _ s: MachineSettings) async throws {
    var u = Bossanova_V1_DaemonSettingsUpdate()
    if let n = s.name { u.daemonName = n }
    u.worktreeBaseDir = s.worktreeBaseDir
    u.pollIntervalSeconds = Int32(s.pollIntervalSeconds)
    u.defaultAgent = s.defaultAgent
    if let v = s.isNotificationsEnabled { u.isNotificationsEnabled = v }
    if let v = s.isAccountRotationEnabled { u.isAccountRotationEnabled = v }
    if let v = s.isProofPagesEnabled { u.isProofPagesEnabled = v }
    if let p = s.planLeft {
      u.shouldOfferPlanLeft = p.isOn
      u.planLeftKeepPercent = Int32(clamping: p.keepPercent)
      u.planLeftStartSeconds = Int32(clamping: p.startSeconds)
      u.planLeftMaxWaitingPrCount = Int32(clamping: p.maxWaitingPRs)
    }
    u.isErrorTrackingEnabled = s.isErrorTrackingEnabled
    u.isEventTracingEnabled = s.isEventTracingEnabled
    var req = Bossanova_V1_ProxyUpdateDaemonSettingsRequest()
    req.daemonID = machineID
    req.update = u
    let headers = try await signed(ViewerCommand.updateDaemonSettings(req), for: .machine(machineID))
    _ = try call(await client.proxyUpdateDaemonSettings(request: req, headers: headers))
  }

  public func setEncryptionRequired(machineID: String, _ on: Bool) async throws -> MachineSettings {
    guard on else { throw BackendError(.failed, "Turn encryption off on that computer.") }
    var u = Bossanova_V1_DaemonSettingsUpdate()
    u.isEncryptionRequired = true
    var req = Bossanova_V1_ProxyUpdateDaemonSettingsRequest()
    req.daemonID = machineID
    req.update = u
    let headers = try await signed(ViewerCommand.updateDaemonSettings(req), for: .machine(machineID))
    return Self.machineSettings(try call(await client.proxyUpdateDaemonSettings(request: req, headers: headers)).settings)
  }
}

extension BackendError {
  /// A schedule write's refusal, which keeps its own words; nil for any other error.
  public static func refusal(_ e: ConnectError) -> BackendError? {
    let codes: [Code] = [.failedPrecondition, .invalidArgument, .resourceExhausted]
    return codes.contains(e.code) ? BackendError(.refused, e.message ?? e.localizedDescription) : nil
  }
}

extension CloudBackend {
  static func scheduleResult<T>(_ r: ResponseMessage<T>) throws -> T {
    if case .failure(let e) = r.result, let refused = BackendError.refusal(e) { throw refused }
    return try result(r)
  }
}
