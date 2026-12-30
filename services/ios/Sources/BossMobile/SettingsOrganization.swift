import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// An organization's name, session sharing and other pages, then leaving or deleting it. Members
/// see the settings without being able to change them.
struct OrgGeneralPage: View {
  let model: AppModel
  let organizationID: String
  @Binding var path: [SettingsDestination]
  @SharedReader(.organizations) var organizations
  @State private var draft = ""
  @State private var isLeaving = false
  @State private var isDeleting = false
  @State private var typed = ""
  @FocusState private var isNameFocused: Bool

  var org: Organization? { organizations.first { $0.id == organizationID } }

  var body: some View {
    SettingsForm(org?.name ?? "General", lede: org.map { $0.isOwner ? "" : "You are a member of \($0.name). Only owners can change these settings." }) {
      if let org { sections(org) } else { ListNote(text: "This organization is no longer in your account.") }
    }
    .onAppear { draft = org?.name ?? "" }
    .onChange(of: isNameFocused) { if !isNameFocused { rename() } }
  }

  @ViewBuilder func sections(_ org: Organization) -> some View {
    Section(titled: "General") {
      if org.isOwner {
        HStack {
          Text("Name")
          TextField("Name", text: $draft).multilineTextAlignment(.trailing).foregroundStyle(Palette.secondary).focused($isNameFocused).submitLabel(.done)
        }
      } else {
        SetRow("Name") { SetValue(text: org.name) }
      }
      SetRow("Your role") { SetValue(text: org.isOwner ? "Owner" : "Member") }
      if org.isOwner {
        SetToggle("Share sessions with members", "Members can see and open each other’s sessions", isOn: Binding(get: { org.isMemberSessionSharingEnabled }, set: { on in
          model.write {
            try await $0.setMemberSessionSharing(organizationID: org.id, on)
            try? await $organizations.load()
          }
        }))
      } else {
        SetRow("Share sessions with members") { SetValue(text: org.isMemberSessionSharingEnabled ? "On" : "Off") }
      }
    }
    Section(titled: "In this organization") {
      ForEach(SettingsPages.organization(org).dropFirst(), id: \.page) { e in
        NavigationLink(value: e.page) {
          HStack {
            IconRow(icon: e.icon, title: e.label)
            Spacer()
            if e.label == "Members" { SetValue(text: "\(org.memberCount)") }
          }
        }
      }
    }
    // The server refuses both on a personal organization, so it shows neither.
    if !org.isPersonal {
      Section {
        RowButton("Leave organization…", isDanger: true) { isLeaving = true }
          .confirmationDialog("Leave \(org.name)?", isPresented: $isLeaving, titleVisibility: .visible) {
            Button("Leave", role: .destructive) { exit("You left \(org.name)") { try await $0.leaveOrganization(id: org.id) } }
          } message: {
            Text("You lose access to its sessions, settings and schedules. An owner can invite you back.")
          }
        if org.isOwner {
          RowButton("Delete organization…", isDanger: true) { isDeleting = true }
            .alert("Delete \(org.name)?", isPresented: $isDeleting) {
              TextField("Type \(org.name) to confirm", text: $typed)
              Button("Delete", role: .destructive) { exit("\(org.name) deleted") { try await $0.deleteOrganization(id: org.id) } }.disabled(typed != org.name)
              Button("Cancel", role: .cancel) { typed = "" }
            } message: {
              Text("Its settings, members, schedules, triggers, webhooks and notes are deleted. Repositories and pull requests stay on GitHub.")
            }
        }
      } header: { CardTitle("Danger zone") }
    }
  }

  func exit(_ done: String, _ body: @escaping @MainActor (any BossBackend) async throws -> Void) {
    model.write(done) {
      try await body($0)
      path = []
      try? await $organizations.load()
    }
  }

  func rename() {
    guard let org else { return }
    let name = draft.trimmingCharacters(in: .whitespaces)
    guard name != org.name, !name.isEmpty else { return draft = org.name }
    Task {
      do {
        try await model.router.current.renameOrganization(id: org.id, name: name)
        try? await $organizations.load()
      } catch {
        draft = org.name
        model.banner = AppModel.Banner(text: "The name could not be saved. \(error.localizedDescription)", isError: true)
      }
    }
  }
}

/// The members, active then invited. Owners set roles, remove people and revoke invitations;
/// everyone leaves from their own row.
struct MembersPage: View {
  let model: AppModel
  let organizationID: String
  let exited: () -> Void
  @SharedReader(.organizations) var organizations
  @State private var members: [OrganizationMember]?
  @State private var error: String?
  @State private var query = ""
  @State private var asking: Ask?
  @State private var isInviting = false

  struct Ask: Identifiable {
    let member: OrganizationMember
    let exit: MemberMenu.Exit
    var id: String { member.id }
  }

  var org: Organization? { organizations.first { $0.id == organizationID } }
  var orgName: String { org?.name ?? "this organization" }
  var callerEmail: String { if case .signedIn(let email) = model.account?.state { email } else { "" } }
  var shown: [OrganizationMember] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return (members ?? []).filter { q.isEmpty || "\($0.displayName) \($0.email)".lowercased().contains(q) }
  }

  var body: some View {
    SettingsForm("Members") {
      ListState(error: error, count: members == nil ? nil : shown.count, loading: "Loading members…", empty: "No members match.", retry: reload)
      let active = shown.filter { !$0.isInvited }
      let invited = shown.filter(\.isInvited)
      if !active.isEmpty { Section(titled: "Active") { ForEach(active) { row($0) } } }
      if !invited.isEmpty { Section(titled: "Invited") { ForEach(invited) { row($0) } } }
    }
    .searchable(text: $query, prompt: "Search by name or email")
    .toolbar {
      if org?.isOwner == true {
        ToolbarItem(placement: .primaryAction) {
          Button("Invite") { isInviting = true }
        }
      }
    }
    .phoneSheet(isPresented: $isInviting) {
      InviteSheet(orgName: orgName, known: Set((members ?? []).map { $0.email.lowercased() })) { email, isOwner in
        try await model.router.current.inviteMember(organizationID: organizationID, email: email, isOwner: isOwner)
      } sent: {
        Task { await reload() }
      }
    }
    .task { await reload() }
    .refreshable { await reload() }
    .confirmationDialog(
      asking.map { $0.exit == .leave ? "Leave \(orgName)?" : "Remove \($0.member.displayName) from \(orgName)?" } ?? "",
      isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }), titleVisibility: .visible, presenting: asking
    ) { ask in
      Button(ask.exit == .leave ? "Leave" : "Remove member", role: .destructive) { confirm(ask) }
    } message: { ask in
      Text(
        ask.exit == .leave
          ? "You lose access to its sessions, settings and schedules. An owner can invite you back."
          : "They lose access to \(orgName)’s sessions. Sessions they started stay.")
    }
  }

  func row(_ m: OrganizationMember) -> some View {
    let menu = MemberMenu(
      member: m, isCaller: m.isCaller(email: callerEmail), canManage: org?.isOwner ?? false, canLeave: !(org?.isPersonal ?? true),
      ownerCount: OrganizationMember.activeOwnerCount(members ?? []))
    return HStack(spacing: Scale.sp12) {
      Text(String(m.displayName.prefix(1)).uppercased()).font(Face.smallMedium)
        .frame(width: 34, height: 34).background(Circle().fill(Token.btnHover)).accessibilityHidden(true)
      RowWords(title: m.displayName, detail: m.isInvited ? (m.isInviteAccepted ? "Accepted, waiting for sign-in" : "Invitation sent") : m.email)
      Spacer(minLength: 0)
      Text(m.isOwner ? "Owner" : "Member").font(Face.mini).foregroundStyle(Palette.secondary)
      MoreMenu("Actions for \(m.displayName)") {
        if !menu.roles.isEmpty {
          Section("Role") {
            ForEach(menu.roles, id: \.isOwner) { r in
              Toggle(r.title, isOn: Binding(get: { r.isCurrent }, set: { _ in if !r.isCurrent { setRole(m, r.isOwner) } })).disabled(r.refusal != nil)
            }
          }
        }
        Button("Copy email") { model.copyFromMenu(m.email, "Email copied") }
        if let exit = menu.exit {
          Button(exit == .leave ? "Leave…" : exit == .remove ? "Remove…" : "Revoke invitation", role: .destructive) { take(exit, m) }
        }
      }
    }
    .swipeActions(allowsFullSwipe: false) {
      if let exit = menu.exit {
        Button { take(exit, m) } label: { Label(menu: exit == .leave ? "Leave…" : exit == .remove ? "Remove…" : "Revoke", .x) }.tint(Token.redFill)
      }
    }
  }

  /// An invitation is revoked at once: it can be sent again. Leaving and removing ask.
  func take(_ exit: MemberMenu.Exit, _ m: OrganizationMember) {
    if exit == .revoke {
      change("Invitation revoked") { try await $0.removeMember(organizationID: organizationID, m) }
    } else {
      asking = Ask(member: m, exit: exit)
    }
  }

  func confirm(_ ask: Ask) {
    if ask.exit == .leave {
      model.write("You left \(orgName)") {
        try await $0.leaveOrganization(id: organizationID)
        exited()
        try? await $organizations.load()
      }
    } else {
      change("\(ask.member.displayName) removed from \(orgName)") { try await $0.removeMember(organizationID: organizationID, ask.member) }
    }
  }

  func setRole(_ m: OrganizationMember, _ isOwner: Bool) {
    change("\(m.displayName) is now \(isOwner ? "an owner" : "a member")") {
      try await $0.setMemberRole(organizationID: organizationID, m, isOwner: isOwner)
    }
  }

  func change(_ done: String, _ body: @escaping @MainActor (any BossBackend) async throws -> Void) {
    model.write(done) {
      try await body($0)
      await reload()
    }
  }

  func reload() async {
    do {
      members = try await model.router.current.members(organizationID: organizationID)
      error = nil
    } catch { self.error = error.localizedDescription }
  }
}

/// What agents in the organization should know.
struct NotesPage: View {
  let model: AppModel
  let organizationID: String
  @State private var notes: [OrganizationNote]?
  @State private var quota: NoteQuota?
  @State private var deleting: OrganizationNote?
  @State private var error: String?
  @State private var isAdding = false

  var body: some View {
    SettingsForm("Notes", lede: quota?.usage) {
      ListState(error: error, count: notes?.count, loading: "Loading notes…", empty: "No notes yet.", retry: reload)
      ForEach(notes ?? []) { note in
        VStack(alignment: .leading, spacing: 0) {
          RowWords(title: note.parts.title, detail: note.parts.detail)
          if let at = note.createdAt { Text(Day.short(at)).font(Face.mini).foregroundStyle(Palette.tertiary).padding(.bottom, Scale.sp3) }
        }
          // It asks first, so it neither goes with a full swipe nor takes the role that removes the row.
          .swipeActions(allowsFullSwipe: false) {
            Button("Delete…") { deleting = note }.tint(Token.redFill)
          }
          .contextMenu { Button("Delete…", role: .destructive) { deleting = note } }
      }
    }
    .toolbar {
      AddButton(label: "New note") { isAdding = true }
    }
    .confirmationDialog(
      "Delete “\(deleting?.parts.title ?? "")”?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
      titleVisibility: .visible, presenting: deleting
    ) { note in
      Button("Delete note", role: .destructive) { delete(note) }
    } message: { _ in
      Text("Agents in this organization stop seeing it. It can’t be brought back.")
    }
    .task { await reload() }
    .refreshable { await reload() }
    .phoneSheet(isPresented: $isAdding) {
      NewNoteSheet { title, detail in
        do {
          try await model.router.current.addNote(organizationID: organizationID, body: OrganizationNote.compose(title: title, detail: detail))
          await reload()
          return nil
        } catch {
          if let spent = error as? NoteQuotaExceeded { quota = spent.quota }
          return error.localizedDescription
        }
      }
    }
  }

  func delete(_ note: OrganizationNote) {
    model.write("Note deleted") {
      try await $0.deleteNote(organizationID: organizationID, id: note.id)
      await reload()
    }
  }

  func reload() async {
    let backend = model.router.current
    do {
      notes = try await backend.notes(organizationID: organizationID)
      error = nil
    } catch { self.error = error.localizedDescription }
    if let read = try? await backend.noteQuota(organizationID: organizationID) { quota = read }
  }
}

private struct NewNoteSheet: View {
  /// Saves the note; the reason when it could not.
  let save: (String, String) async -> String?
  @State private var title = ""
  @State private var detail = ""
  @State private var error: String?
  @State private var isSaving = false
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SheetFrame(title: "New note", isUnsaved: !(title + detail).isEmpty) {
      TokenForm {
        TextField("Title", text: $title)
        TextField("What agents should know", text: $detail, axis: .vertical).lineLimit(4...12)
        if let error { ErrorNote(error) }
      }
      .closesKeyboard()
      .toolbar {
        SaveButton(isOff: title.trimmingCharacters(in: .whitespaces).isEmpty, isBusy: isSaving) {
          isSaving = true
          Task {
            error = await save(title, detail)
            isSaving = false
            if error == nil { dismiss() }
          }
        }
      }
    }
  }
}

/// The plan and whether cloud features are included. Paying is for the web: Apple takes no app that
/// sells a plan, or sends a person to buy one, outside its own payments.
struct BillingPage: View {
  let model: AppModel
  let organizationID: String
  @Dependency(\.date.now) var now
  @State private var billing: OrgBilling?
  @State private var error: String?

  var body: some View {
    SettingsForm("Billing") {
      if let error { ErrorNote(error) { Task { await load() } } }
      if let billing {
        Section(titled: "Plan") {
          if let plan = billing.summary(now: now) {
            RowWords(title: plan.title, detail: plan.detail)
          } else {
            RowWords(title: billing.planlessPhoneNote, detail: billing.freePlan?.covers)
          }
          SetRow("Cloud access", billing.cloudFeatures) {
            StatusDot(text: billing.isCloudAccessActive ? "Included" : "Not included", intent: billing.isCloudAccessActive ? .success : .muted)
          }
        }
        if let plan = billing.freePlan, plan.covers != nil { FreePlanPlaces(model: model, plan: plan) { await load() } }
      } else if error == nil {
        LoadingNote()
      }
    }
    .task { await load() }
  }

  func load() async {
    do {
      billing = try await model.router.current.billing(organizationID: organizationID)
      error = nil
    } catch { self.error = error.localizedDescription }
  }
}

/// Whether Bossanova hosts the organization's review pages and who may open them, then where each
/// daemon publishes.
struct ReviewPagesPage: View {
  let model: AppModel
  let organizationID: String
  @SharedReader(.organizations) var organizations
  @SharedReader(.machines) var all
  @State private var hosting: ProofHosting?
  @State private var ownBucket: [String: Bool] = [:]
  @State private var isSaving = false
  @State private var error: String?

  var org: Organization? { organizations.first { $0.id == organizationID } }
  var isOwner: Bool { org?.isOwner ?? false }
  var machines: [Machine] { all.filter { $0.organizationID == organizationID } }

  var body: some View {
    SettingsForm("Review pages") {
      if let error { ErrorNote(error, retry: hosting == nil ? { Task { await load() } } : nil) }
      // A switch not read yet would show as off.
      if hosting != nil {
        Section {
          SetToggle(
            "Host review pages on Bossanova", isOwner ? nil : "Set by owners",
            isOn: Binding(get: { hosting?.isEnabled ?? false }, set: { on in save { $0.isEnabled = on } }))
          SetPicker(
            "Who can view", selection: Binding(get: { hosting?.isLinkSharingEnabled ?? false }, set: { on in save { $0.isLinkSharingEnabled = on } }),
            options: [(false, "Members"), (true, "Anyone with the link")])
        } header: { CardTitle("General") } footer: {
          FootNote("On by default; an owner can turn it off. Keeps each page for 90 days. Code from private repositories is stored on Bossanova’s servers.")
        }
        .disabled(!isOwner || isSaving)
      } else if error == nil {
        LoadingNote()
      }
      Section(titled: "Your own host") {
        if machines.isEmpty { NoRows($all, "No computers in this organization.", model: model) }
        ForEach(machines) { m in
          NavigationLink { MachinePage(model: model, machine: m) } label: {
            RowWords(title: m.hostname, detail: ProofHosting.publishing(ownBucket: ownBucket[m.id], hosting: hosting, isOnline: m.isOnline))
          }
          .disabled(!m.isOnline)
        }
      }
    }
    .task { await load() }
    .task(id: machines.map(\.id)) {
      let backend = model.router.current
      await withTaskGroup(of: (String, Bool?).self) { group in
        for m in machines where m.isOnline { group.addTask { (m.id, try? await backend.machineSettings(machineID: m.id).hasOwnProofBucket) } }
        for await (id, own) in group { if let own { ownBucket[id] = own } }
      }
    }
  }

  func load() async {
    do {
      hosting = try await model.router.current.proofHosting(organizationID: organizationID)
      error = nil
    } catch { self.error = error.localizedDescription }
  }

  func save(_ change: (inout ProofHosting) -> Void) {
    guard let before = hosting else { return }
    var next = before
    change(&next)
    hosting = next
    isSaving = true
    let wanted = next
    Task {
      do {
        hosting = try await model.router.current.setProofHosting(organizationID: organizationID, wanted)
        error = nil
      } catch {
        hosting = before
        self.error = error.localizedDescription
      }
      isSaving = false
    }
  }
}

/// The organization's triggers. Switching one, its runs, its secret and deleting it are here; its
/// form opens on the web.
struct TriggersPage: View {
  let model: AppModel
  let organizationID: String
  @State private var triggers: [OrgTrigger]?
  @State private var eventNames: [String: String] = [:]
  @State private var error: String?
  /// Reading again brings no plan.
  @State private var isPlanMissing = false
  @State private var deleting: OrgTrigger?

  var body: some View {
    SettingsForm(
      "Triggers",
      lede: "A trigger starts a session when an event arrives: an HTTP request signed with its secret, or a GitHub event on one of this organization’s repositories."
    ) {
      ListState(error: error, count: triggers?.count, loading: "Loading triggers…", empty: "No triggers yet.", retry: isPlanMissing ? nil : { await reload() })
      ForEach((triggers ?? []).sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }) { t in
        NavigationLink { TriggerPage(model: model, organizationID: organizationID, trigger: t, eventNames: eventNames) { Task { await reload() } } } label: {
          SetRow(t.name, "\(t.typeLabel) · \(t.firesOn(eventNames: eventNames))") { StatusDot(text: "", intent: t.isEnabled ? .success : .muted) }
            .accessibilityValue(t.isEnabled ? "Enabled" : "Disabled")
        }
        .swipeActions(allowsFullSwipe: false) {
          Button { deleting = t } label: { Label(menu: "Delete…", .trash) }.tint(Token.redFill)
          TurnButton(isOn: t.isEnabled) { on in write { try await $0.setTriggerEnabled(id: t.id, on) } }
        }
      }
    }
    .toolbar {
      AddButton(label: "New trigger, opens in your browser") { model.openExternal(model.webURL("\(organizationID)/settings/triggers/new")) }
    }
    .asksToDelete($deleting, name: \.name, says: { _ in OrgTrigger.deleteWarning }) { t in write { try await $0.deleteTrigger(id: t.id) } }
    .task { await reload() }
    .refreshable { await reload() }
  }

  func write(_ body: @escaping @MainActor (any BossBackend) async throws -> Void) {
    model.write {
      try await body($0)
      await reload()
    }
  }

  func reload() async {
    let backend = model.router.current
    do {
      triggers = try await backend.triggers(organizationID: organizationID)
      (error, isPlanMissing) = (nil, false)
    } catch let e as BackendError where e.kind == .forbidden {
      (error, isPlanMissing) = ("Triggers need an active Bossanova Cloud plan.", true)
    } catch { (self.error, isPlanMissing) = ("The triggers couldn’t be loaded. \(error.localizedDescription)", false) }
    eventNames = (try? await backend.triggerEventNames()) ?? [:]
  }
}

private struct TriggerPage: View {
  let model: AppModel
  let organizationID: String
  @State var trigger: OrgTrigger
  let eventNames: [String: String]
  let changed: () -> Void
  @State private var runs: [TriggerRun]?
  @State private var runsError: String?
  @State private var secret: String?
  @State private var isRotating = false
  @State private var isDeleting = false
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SettingsForm(trigger.name) {
      Section {
        SetToggle("Enabled", "Turned off, events no longer start sessions", isOn: Binding(get: { trigger.isEnabled }, set: { setEnabled($0) }))
        SetRow("Type") { SetValue(text: trigger.typeLabel) }
        SetRow("Repository") { SetValue(text: Repository.key(originURL: trigger.repoOriginURL)) }
        SetRow("Fires on") { SetValue(text: trigger.firesOn(eventNames: eventNames)) }
        if case .http(let path) = trigger.kind, !path.isEmpty { SetRow("Endpoint") { CopyValue(text: path, value: path, model: model).font(Face.monoMini) } }
        if !trigger.managedBy.isEmpty { SetRow("Managed by") { SetValue(text: trigger.managedBy) } }
      }
      if case .http = trigger.kind {
        Section(titled: "Signing secret") {
          if let secret {
            SecretRow(
              title: "New secret", detail: "Copy it now: it is not shown again. Senders using the old secret are refused from now on.", value: secret,
              model: model) { self.secret = nil }
          } else {
            RowButton("Rotate the secret…") { isRotating = true }
              .confirmationDialog("Rotate the signing secret?", isPresented: $isRotating, titleVisibility: .visible) {
                Button("Rotate") { model.write { secret = try await $0.rotateTriggerSecret(id: trigger.id) } }
              } message: { Text("Requests signed with the current secret are refused once the new one is made.") }
          }
        }
      }
      Section(titled: "Recent runs") {
        ListState(error: runsError, count: runs?.count, loading: "Loading runs…", empty: "Nothing has fired it yet.", retry: loadRuns)
        ForEach(runs ?? []) { r in
          OutcomeRow(
            status: r.status.label, intent: r.status.intent, event: eventNames[r.eventType] ?? r.eventType,
            detail: [r.reasonText, r.errorDetail].filter { !$0.isEmpty }.joined(separator: " · "), at: r.receivedAt)
        }
      }
      Section {
        RowButton("Edit in browser") { model.openExternal(model.webURL("\(organizationID)/settings/triggers/\(trigger.id)")) }
        RowButton("Delete trigger…", isDanger: true) { isDeleting = true }
          .confirmationDialog("Delete “\(trigger.name)”?", isPresented: $isDeleting, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
              model.write {
                try await $0.deleteTrigger(id: trigger.id)
                changed()
                dismiss()
              }
            }
          } message: { Text(OrgTrigger.deleteWarning) }
      }
    }
    .task { await loadRuns() }
  }

  func loadRuns() async {
    do {
      runs = try await model.router.current.triggerRuns(id: trigger.id)
      runsError = nil
    } catch { runsError = "The runs couldn’t be loaded. \(error.localizedDescription)" }
  }

  func setEnabled(_ on: Bool) {
    let before = trigger.isEnabled
    trigger.isEnabled = on
    model.write {
      do { try await $0.setTriggerEnabled(id: trigger.id, on) } catch {
        trigger.isEnabled = before
        throw error
      }
      changed()
    }
  }
}

/// One run or delivery: its outcome and event, why, and how long ago.
private struct OutcomeRow: View {
  let status: String
  let intent: DisplayIntent
  let event: String
  let detail: String
  let at: Date?
  @Dependency(\.date.now) var now

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp4) {
      HStack {
        StatusDot(text: status, intent: intent)
        if !event.isEmpty { Text(event).font(Face.small).foregroundStyle(Palette.secondary).lineLimit(1) }
        Spacer()
        if let at { Text(RelativeTime.since(at, now: now) + " ago").font(Face.mini).foregroundStyle(Palette.tertiary) }
      }
      if !detail.isEmpty { Text(detail).font(Face.mini).foregroundStyle(Palette.secondary) }
    }
    .padding(.vertical, Scale.sp3)
  }
}

/// The organization's session webhooks, owners only.
struct WebhooksPage: View {
  let model: AppModel
  let organizationID: String
  @State private var isAdding = false
  @State private var secret: String?
  @State private var webhooks: [OrgWebhook]?
  @State private var error: String?
  @State private var deleting: OrgWebhook?

  var body: some View {
    SettingsForm("Webhooks") {
      if let secret {
        SecretRow(
          title: "Signing secret", detail: "Copy it now: it is not shown again. The endpoint checks each delivery with it.", value: secret, model: model
        ) { self.secret = nil }
      }
      ListState(error: error, count: webhooks?.count, loading: "Loading webhooks…", empty: "No webhooks yet.", retry: reload)
      ForEach(webhooks ?? []) { w in
        NavigationLink { WebhookPage(model: model, organizationID: organizationID, webhook: w) { Task { await reload() } } } label: {
          SetRow(w.title, w.isRetireOnly ? OrgWebhook.retireOnlyExplanation : w.sortedEventTypes.joined(separator: ", ")) {
            StatusDot(text: "", intent: w.isEnabled ? .success : .muted)
          }
          .accessibilityValue(w.isEnabled ? "Enabled" : "Disabled")
        }
        .swipeActions(allowsFullSwipe: false) {
          Button { deleting = w } label: { Label(menu: "Delete…", .trash) }.tint(Token.redFill)
          // A retire-only webhook can be turned off, never back on.
          if w.isEnabled || !w.isRetireOnly {
            TurnButton(isOn: w.isEnabled) { on in write { try await $0.setWebhookEnabled(organizationID: organizationID, id: w.id, on) } }
          }
        }
      }
    }
    .toolbar {
      AddButton(label: "New webhook") { isAdding = true }
    }
    .phoneSheet(isPresented: $isAdding, detents: [.large]) {
      WebhookSheet(model: model, organizationID: organizationID) { _, made in
        secret = made
        Task { await reload() }
      }
    }
    .asksToDelete($deleting, name: \.title, says: { _ in OrgWebhook.deleteWarning }) { w in
      write { try await $0.deleteWebhook(organizationID: organizationID, id: w.id) }
    }
    .task { await reload() }
    .refreshable { await reload() }
  }

  func write(_ body: @escaping @MainActor (any BossBackend) async throws -> Void) {
    model.write {
      try await body($0)
      await reload()
    }
  }

  func reload() async {
    do {
      webhooks = try await model.router.current.webhooks(organizationID: organizationID)
      error = nil
    } catch { self.error = "The webhooks couldn’t be loaded. \(error.localizedDescription)" }
  }
}

private struct WebhookPage: View {
  let model: AppModel
  let organizationID: String
  @State var webhook: OrgWebhook
  let changed: () -> Void
  @State private var deliveries: [WebhookDelivery]?
  @State private var deliveriesError: String?
  @State private var secret: String?
  @State private var isRotating = false
  @State private var isDeleting = false
  @State private var isEditing = false
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SettingsForm(webhook.title) {
      Section {
        SetToggle("Enabled", webhook.isRetireOnly ? OrgWebhook.retireOnlyExplanation : nil, isOn: Binding(get: { webhook.isEnabled }, set: { setEnabled($0) }))
          // A retire-only webhook can be turned off, never back on.
          .disabled(webhook.isRetireOnly && !webhook.isEnabled)
        SetRow("Endpoint") { SetValue(text: webhook.endpointName) }
        if !webhook.description.isEmpty { SetRow("Description") { SetValue(text: webhook.description) } }
        SetRow("Events") { SetValue(text: webhook.sortedEventTypes.joined(separator: ", ")) }
        if !webhook.format.isEmpty { SetRow("Format") { SetValue(text: webhook.format) } }
        if !webhook.managedBy.isEmpty { SetRow("Managed by") { SetValue(text: webhook.managedBy) } }
      }
      if !webhook.isRetireOnly {
        Section(titled: "Signing secret") {
          if let secret {
            SecretRow(
              title: "New secret", detail: "Copy it now: it is not shown again. Deliveries are signed with it from now on.", value: secret, model: model
            ) { self.secret = nil }
          } else {
            RowButton("Rotate the secret…") { isRotating = true }
              .confirmationDialog("Rotate the signing secret?", isPresented: $isRotating, titleVisibility: .visible) {
                Button("Rotate") { model.write { secret = try await $0.rotateWebhookSecret(organizationID: organizationID, id: webhook.id) } }
              } message: { Text("The endpoint must accept the new secret before the next delivery, or it will refuse it.") }
          }
        }
      }
      Section(titled: "Recent deliveries") {
        if !webhook.isRetireOnly, webhook.isEnabled, !webhook.eventTypes.isEmpty {
          Menu { ForEach(webhook.sortedEventTypes, id: \.self) { type in Button(type) { sendTest(type) } } } label: {
            Text("Send a test event…").foregroundStyle(Token.link).frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
          }
        }
        ListState(
          error: deliveriesError, count: deliveries?.count, loading: "Loading deliveries…", empty: "Nothing has been sent yet.", retry: loadDeliveries)
        ForEach(deliveries ?? []) { d in
          OutcomeRow(
            status: d.statusLabel, intent: d.statusIntent, event: d.eventType + (d.isTest ? " (test)" : ""),
            detail: ["\(d.responseText) · \(d.attempts) \(d.attempts == 1 ? "attempt" : "attempts")", d.lastError].filter { !$0.isEmpty }.joined(separator: " · "),
            at: d.createdAt)
        }
      }
      Section {
        if !webhook.isRetireOnly {
          RowButton("Edit webhook") { isEditing = true }
        }
        RowButton("Delete webhook…", isDanger: true) { isDeleting = true }
          .confirmationDialog("Delete “\(webhook.title)”?", isPresented: $isDeleting, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
              model.write {
                try await $0.deleteWebhook(organizationID: organizationID, id: webhook.id)
                changed()
                dismiss()
              }
            }
          } message: { Text(OrgWebhook.deleteWarning) }
      }
    }
    .phoneSheet(isPresented: $isEditing, detents: [.large]) {
      WebhookSheet(model: model, organizationID: organizationID, existing: webhook) { saved, _ in
        webhook = saved
        changed()
      }
    }
    .task { await loadDeliveries() }
  }

  func loadDeliveries() async {
    do {
      deliveries = try await model.router.current.webhookDeliveries(organizationID: organizationID, id: webhook.id)
      deliveriesError = nil
    } catch { deliveriesError = "The deliveries couldn’t be loaded. \(error.localizedDescription)" }
  }

  func setEnabled(_ on: Bool) {
    let before = webhook.isEnabled
    webhook.isEnabled = on
    model.write {
      do { try await $0.setWebhookEnabled(organizationID: organizationID, id: webhook.id, on) } catch {
        webhook.isEnabled = before
        throw error
      }
      changed()
    }
  }

  func sendTest(_ type: String) {
    model.write {
      let d = try await $0.sendWebhookTest(organizationID: organizationID, id: webhook.id, eventType: type)
      deliveries = [d] + (deliveries ?? []).filter { $0.id != d.id }
    }
  }
}

private extension OrgTrigger {
  static let deleteWarning = "Events stop starting sessions. Sessions it already started stay."
}

private extension OrgWebhook {
  static let deleteWarning = "Session events stop going to this endpoint."
}
