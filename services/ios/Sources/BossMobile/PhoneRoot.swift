import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// The app: sign-in until there is an account, then the sessions with the sidebar as a drawer over
/// them, and an open session on top, as the web lays itself out on a phone.
public struct PhoneRoot: View {
  @Bindable var model: AppModel
  /// False for the preview world, which has no account to sign in to.
  let needsSignIn: Bool
  /// Nil in the preview world, which has nothing to be notified about.
  let push: PushRegistration?
  let watch: WatchBridge?
  @Environment(\.scenePhase) private var phase

  public init(model: AppModel, needsSignIn: Bool, push: PushRegistration? = nil, watch: WatchBridge? = nil) {
    self.model = model
    self.needsSignIn = needsSignIn
    self.push = push
    self.watch = watch
  }

  var isSignedOut: Bool { needsSignIn && model.account?.isSignedIn != true }

  public var body: some View {
    Group {
      if isSignedOut, let account = model.account {
        SignInScreen(account: account)
      } else {
        SignedInRoot(model: model, watch: watch)
      }
    }
    .animation(.smooth, value: isSignedOut)
    .tint(Token.accent)
    .foregroundStyle(Palette.body)
    .background(Palette.content.ignoresSafeArea())
    // Left to itself, iOS can draw a grey band with a line along it behind the bars.
    .scrollEdgeEffectStyle(.soft, for: .all)
    .preferredColorScheme(model.theme.colorScheme)
    .environment(push)
    // Here and not further in, so a file shared while signed out waits for the sign-in.
    .onOpenURL { IncomingFile.take($0, model) }
    .onChange(of: isSignedOut) {
      guard isSignedOut else { return }
      watch?.signedOut()
      SessionTitles.shared?.clear()
      LastPlace.clear()
      LastRepository.clear()
      TranscriptStore().clear()
      model.sentFiles.clear()
      model.incomingFiles = []
      model.catchUp = nil
      model.forgetHeld()
      model.forgetLeaving()
      model.forgetDrafts()
      model.proofThumbnails.clear()
    }
    .task(id: phase == .active) { if phase == .active { await model.sendHeldMessages() } }
    .task(id: PushCause(
      isSignedOut: isSignedOut, isOn: model.notifyWhenNeeded, answers: model.answersFromNotification,
      isLive: model.showsLiveStatus, isActive: phase == .active)) {
      if phase == .active { await push?.refresh() }
    }
  }
}

/// What can change whether, or under which token, this phone is notified.
private struct PushCause: Equatable {
  let isSignedOut, isOn, answers, isLive, isActive: Bool
}

extension AppTheme {
  var colorScheme: ColorScheme? {
    switch self {
    case .system: nil
    case .light: .light
    case .dark: .dark
    }
  }
}

struct SignedInRoot: View {
  @Bindable var model: AppModel
  var watch: WatchBridge?
  @SharedReader(.sessions) var list
  @SharedReader(.machines) var machines
  @Environment(PushRegistration.self) private var push: PushRegistration?
  @State private var isSettingsShown = false
  @State private var lastSteps = LastSteps()
  @State private var pull = DrawerPull()
  @Environment(\.scenePhase) private var phase

  var path: Binding<[OnePaneStep]> {
    Binding(
      // The page that gives this iPhone its place back is the list's own.
      get: { $list.loadError as? BackendError == .deviceNeedsPlace ? [] : lastSteps.or(model.steps(in: list.sessions)) },
      set: { model.goBack(to: $0, in: list.sessions) })
  }

  var body: some View {
    NavigationStack(path: path) {
      Group {
        if model.isTrashShown { TrashScreen(model: model) } else { SessionsScreen(model: model) }
      }
      .gesture(EdgePull(changed: { pull.x = $0 }, ended: { pull.letGo($0, heading: $1, in: model) }))
      .navigationDestination(for: OnePaneStep.self) { SessionScreen(step: $0, model: model) }
    }
    .overlay { CatchUpLayer(model: model) }
    .overlay { Drawer(model: model, isSettingsShown: $isSettingsShown, pull: pull) }
    .overlay(alignment: .top) { BannerHost(model: model) }
    // Outside the sheets, so every sheet's frame can show the toast over itself.
    .modifier(SessionSheets(model: model, isSettingsShown: $isSettingsShown))
    .environment(model)
    .task { LastPlace.reopen(in: model) }
    // Once for any change of list, from the tabs, the side menu or a filter.
    .sensoryFeedback(.selection, trigger: ListPlace(view: model.view, saved: model.savedViewID, quick: model.quick, isTrash: model.isTrashShown))
    .onChange(of: phase) {
      guard phase == .background else { return }
      LastPlace.save(model)
      LastChance.run { await model.finishLeaving() }
    }
    .onChange(of: model.selectedSessionID, initial: true) {
      // A tapped notification can open a session from under the settings.
      if model.selectedSessionID != nil { isSettingsShown = false }
      // A session opened as the app starts is told here twice, and the second time would move it off
      // the chat it was opened on.
      guard model.selectedSessionID == nil || model.selectedSessionID != model.placedSessionID else { return }
      model.sessionSelected(list.sessions.first { $0.id == model.selectedSessionID })
    }
    // Enrolment that needs another device opens Settings on Security & access by itself.
    .onChange(of: model.settingsOpenRequest) { isSettingsShown = true }
    .onChange(of: model.requestedSettingsPage) { if model.requestedSettingsPage != nil { isSettingsShown = true } }
    .onChange(of: list, initial: true) { if !list.isAwaitingAnswer { SnapshotWriter.save(list, model: model) } }
    .task(id: card) { await push?.changed(card) }
    .onChange(of: ownSessions, initial: true) { if let ownSessions { watch?.changed(ownSessions) } }
    // From a session on the watch, by Handoff.
    .onContinueUserActivity(WatchItem.activity) { if let id = $0.userInfo?["session_id"] as? String { model.open(sessionID: id) } }
    .onOpenURL { if let id = LiveCard.sessionID(in: $0) { model.open(sessionID: id) } }
    // It comes over whatever else was open.
    .onChange(of: model.incomingFiles.isEmpty) { if !model.incomingFiles.isEmpty { closeSheets() } }
  }

  func closeSheets() {
    isSettingsShown = false
    model.isNewSessionShown = false
    model.isNamingView = false
    (model.answeringSession, model.newChatSessionID, model.sendBackSession, model.confirmingComputer) = (nil, nil, nil, nil)
    (model.historySession, model.chatTrashSession, model.labelSession, model.labelPickerSessionID) = (nil, nil, nil, nil)
    model.servicesSessionID = nil
    (model.movingSession, model.isMergeOrderShown) = (nil, false)
  }

  /// What the Lock Screen card would show; nil until the sessions and machines are known.
  var card: LiveCard? {
    guard push != nil, let ownSessions else { return nil }
    return LiveCard(sessions: ownSessions)
  }

  /// The sessions on the person's own machines; nil until both are known.
  var ownSessions: [Session]? {
    guard !list.isAwaitingAnswer, !machines.isEmpty else { return nil }
    let own = Set(machines.map(\.id))
    return list.sessions.filter { own.contains($0.daemonID) }
  }
}

/// Which list is on screen.
private struct ListPlace: Equatable {
  let view: BuiltinView
  let saved: String?
  let quick: QuickSelection
  let isTrash: Bool
}

/// Finishes something as the person leaves the app, in the seconds iOS gives it.
@MainActor
enum LastChance {
  static func run(_ work: @escaping @MainActor () async -> Void) {
    var id = UIBackgroundTaskIdentifier.invalid
    let end = {
      guard id != .invalid else { return }
      UIApplication.shared.endBackgroundTask(id)
      id = .invalid
    }
    id = UIApplication.shared.beginBackgroundTask(expirationHandler: { MainActor.assumeIsolated(end) })
    Task {
      await work()
      end()
    }
  }
}

/// The session and chat that were open as the person left, for when iOS ends the app before they are
/// back. After an hour away the list is the better start.
@MainActor
enum LastPlace {
  private static let key = "lastPlace"

  static func save(_ model: AppModel, now: Date = Date()) {
    guard let session = model.selectedSessionID else { return clear() }
    UserDefaults.standard.set(["session": session, "chat": model.selectedChatID ?? "", "left": now.timeIntervalSince1970], forKey: key)
  }

  static func reopen(in model: AppModel, now: Date = Date()) {
    // A tapped notification or a screenshot run has already said where to go.
    guard model.selectedSessionID == nil, DemoRoute.current == nil, let place = UserDefaults.standard.dictionary(forKey: key),
      let session = place["session"] as? String, let left = place["left"] as? Double, now.timeIntervalSince1970 - left < 3600
    else { return }
    let chat = place["chat"] as? String ?? ""
    model.open(sessionID: session, tab: chat.isEmpty ? nil : .chats, chatID: chat.isEmpty ? nil : chat)
  }

  static func clear() { UserDefaults.standard.removeObject(forKey: key) }
}

/// Keeps the last list for the next launch. Only a signed-in list is kept, and signing out clears it.
@MainActor
enum SnapshotWriter {
  static func save(_ list: SessionList, model: AppModel) {
    guard model.account?.isSignedIn == true else { return }
    Task.detached(priority: .utility) {
      SessionSnapshot.save(list)
      SessionTitles.shared?.save(list.sessions)
    }
  }
}

/// The sheets, confirmations and dialogs any screen can ask the model for.
struct SessionSheets: ViewModifier {
  @Bindable var model: AppModel
  @Binding var isSettingsShown: Bool
  @SharedReader(.sessions) var list

  struct SessionID: Identifiable { let id: String }

  /// More's Labels… names the session by id, a row's menu by value; both open the one picker.
  var labelled: Binding<Session?> {
    Binding(
      get: { model.labelSession ?? model.labelPickerSessionID.flatMap { id in list.sessions.first { $0.id == id } } },
      set: { if $0 == nil { (model.labelSession, model.labelPickerSessionID) = (nil, nil) } })
  }

  var newChat: Binding<Session?> {
    Binding(
      get: { model.newChatSessionID.flatMap { id in list.sessions.first { $0.id == id } } },
      set: { if $0 == nil { model.newChatSessionID = nil } })
  }

  /// By id, so the sheet follows its session as services come and go.
  var services: Binding<Session?> {
    Binding(
      get: { model.servicesSessionID.flatMap { id in list.sessions.first { $0.id == id } } },
      set: { if $0 == nil { model.servicesSessionID = nil } })
  }

  func body(content: Content) -> some View {
    content
      .phoneSheet(isPresented: $model.isNewSessionShown, detents: [.large]) { NewSessionSheet(model: model) }
      .phoneSheet(isPresented: Binding(get: { !model.incomingFiles.isEmpty }, set: { if !$0 { model.incomingFiles = [] } }), detents: [.large]) {
        SendToSheet(model: model)
      }
      .phoneSheet(item: $model.answeringSession, detents: [.fraction(0.85), .large]) { AnswerSheet(session: $0, model: model) }
      .phoneSheet(item: newChat) { NewChatSheet(session: $0, model: model) }
      .phoneSheet(item: $model.sendBackSession, detents: [.medium]) { SendBackSheet(session: $0, model: model) }
      .phoneSheet(item: $model.confirmingComputer, detents: [.large]) { ConfirmComputerSheet(device: $0, model: model) }
      .phoneSheet(item: $model.historySession) { HistorySheet(session: $0, model: model) }
      .phoneSheet(item: $model.movingSession, detents: [.medium, .large]) { MoveSessionSheet(session: $0, model: model) }
      .phoneSheet(isPresented: $model.isMergeOrderShown, detents: [.large]) { MergeOrderSheet(model: model) }
      .phoneSheet(item: $model.chatTrashSession) { ChatTrashSheet(session: $0, model: model) }
      .phoneSheet(item: services) { ServicesSheet(session: $0, model: model) }
      .phoneSheet(item: labelled) { LabelSheet(session: $0, model: model) }
      .phoneSheet(isPresented: $model.isNamingView, detents: [.medium]) { NewViewSheet(model: model) }
      .phoneSheet(isPresented: $isSettingsShown, detents: [.large]) { SettingsScreen(model: model) }
      .alert(
        model.confirm?.title ?? "",
        isPresented: Binding(get: { model.confirm != nil }, set: { if !$0 { model.confirm = nil } }), presenting: model.confirm
      ) { c in
        Button(c.actionTitle, role: c.isDestructive ? .destructive : nil) { Task { await c.action() } }.keyboardShortcut(c.isDestructive ? nil : .defaultAction)
        Button(c.cancelTitle, role: .cancel) {}
      } message: { Text($0.message) }
  }
}

/// The web's toast as a glass capsule under the status bar, with Undo while it is up.
struct BannerHost: View {
  let model: AppModel
  /// A sheet draws its own over the one beneath it, which alone speaks, taps and times the toast.
  var isRoot = true
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    VStack {
      if let b = model.visibleBanner {
        Toast(banner: b) { close(b) }
          // The next toast starts where this one did, however far this one was pushed.
          .id(b.id)
          .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
          .task(id: b.id) {
            guard isRoot else { return }
            AccessibilityNotification.Announcement(b.text).post()
            guard let stays = b.stays else { return }
            do { try await Task.sleep(for: stays) } catch { return }
            close(b)
          }
      }
    }
    .animation(.snappy(duration: 0.3), value: model.visibleBanner)
    .sensoryFeedback(trigger: model.visibleBanner?.id) { _, new in
      guard isRoot, new != nil, let b = model.visibleBanner else { return nil }
      switch b.feel {
      case .success: return .success
      case .error: return .error
      case .light: return .impact(weight: .light)
      case .none: return nil
      }
    }
  }

  func close(_ b: AppModel.Banner) {
    if model.banner?.id == b.id { model.banner = nil }
  }
}

/// One toast. It covers the bar beneath it, so a flick up puts it away, as a tap does; it follows
/// the finger until then.
struct Toast: View {
  let banner: AppModel.Banner
  let close: () -> Void
  @State private var push: CGFloat = 0
  /// Falls back to false by itself when the system takes the touch away.
  @GestureState private var isHeld = false

  var body: some View {
    HStack(spacing: Scale.sp10) {
      Image(web: banner.isError ? .info : .check, size: Scale.fs18).foregroundStyle(banner.isError ? Token.red : Token.green)
      Text(banner.text).font(Face.smallMedium).foregroundStyle(Palette.title).lineLimit(4).frame(maxWidth: .infinity, alignment: .leading)
      if let undo = banner.undo {
        Button("Undo") {
          undo()
          close()
        }
        .font(Face.smallMedium.weight(.semibold))
        .foregroundStyle(Token.link)
        .frame(minHeight: Phone.target)
      }
    }
    .padding(.horizontal, Scale.sp16)
    .padding(.vertical, banner.undo == nil ? Scale.sp14 : Scale.sp4)
    .glassEffect(.regular.tint(Palette.content.opacity(0.92)).interactive(), in: .rect(cornerRadius: 24))
    // Glass takes no touches of its own, so between the words and Undo they fell to the bar beneath.
    .contentShape(.rect(cornerRadius: 24))
    .padding(.horizontal, Phone.gutter)
    .offset(y: push)
    .onTapGesture(perform: close)
    // Ahead of Undo, so a flick that starts on it moves the toast and a tap there still undoes.
    .highPriorityGesture(
      DragGesture(minimumDistance: 8, coordinateSpace: .global)
        .updating($isHeld) { _, held, _ in held = true }
        .onChanged { push = Self.follow($0.translation.height) }
        .onEnded { if Self.isFlickedAway($0.translation.height, heading: $0.predictedEndTranslation.height) { close() } }
    )
    .onChange(of: isHeld) { if !isHeld { withAnimation(.snappy(duration: 0.25)) { push = 0 } } }
    .accessibilityElement(children: .contain)
    .accessibilityAction(named: "Dismiss", close)
  }

  /// Up goes with the finger; down gives a little, since there is nowhere to go.
  nonisolated static func follow(_ y: CGFloat) -> CGFloat { y < 0 ? y : min(y / 6, 10) }

  /// A short push up is enough, or a quick flick heading up.
  nonisolated static func isFlickedAway(_ y: CGFloat, heading: CGFloat) -> Bool { y < -24 || (y < 0 && heading < -60) }
}

/// Where a screenshot run opens the preview world, from `BOSS_DEMO`: a view, a session's screen or
/// a sheet.
public struct DemoRoute: Sendable {
  let parts: [String]

  public static var current: DemoRoute? {
    ProcessInfo.processInfo.environment["BOSS_DEMO"].map { DemoRoute(parts: $0.split(separator: "/").map(String.init)) }
  }

  /// The preview world. On the `unreachable` route nothing can be read at first, and the route after
  /// it opens as usual; the connection is back after twelve seconds.
  public static func backend() -> FakeBackend {
    let fake = FakeBackend.preview()
    if current?.parts.first == "unreachable" { fake.fail(with: BackendError(.offline, "Bossanova Cloud is unreachable")) }
    if current?.parts.first == "long" { fake.update(Self.lengthenNames) }
    if current?.parts.first == "store" { fake.update { $0.openShop(now: FakeBackend.previewNow) } }
    if current?.parts.first == "free" { Self.fillFreePlaces(fake, isLeftOut: current?.parts.last == "place") }
    if current?.parts.first == "views" {
      fake.update { w in
        w.savedViews = ["FreshClaim", "Bossanova", "Merging", "Uploads", "Waiting on review"].map { name in
          SavedView(id: "v-\(name)", name: name, filter: FacetFilter())
        }
      }
    }
    return fake
  }

  /// `free/place`: another device has the Free plan's place. Any other `free` route: two computers,
  /// one of them left out, and the route after it. `free/empty` has no session on the other one.
  private static func fillFreePlaces(_ fake: FakeBackend, isLeftOut: Bool) {
    let ago = { (minutes: Double) in FakeBackend.previewNow.addingTimeInterval(-60 * minutes) }
    let plan = FreePlan(
      maxComputers: 1, maxDevices: 1,
      computers: [.init(id: "studio", name: "studio-mac", isIncluded: true), .init(id: "box", name: "build-box", isIncluded: false)],
      devices: [
        .init(id: "web", name: "Chrome on Mac", isIncluded: isLeftOut, lastUsedAt: ago(4)),
        .init(id: "me", name: "iPhone", isIncluded: !isLeftOut, lastUsedAt: ago(1), isIPhone: true, isThisDevice: true),
      ], isThisDeviceLeftOut: isLeftOut)
    fake.update { w in
      w.freePlan = plan
      if current?.parts.last == "empty" { w.sessions = [] }
      for id in w.billing.keys { w.billing[id] = OrgBilling(freePlan: plan) }
    }
    if isLeftOut { fake.fail(with: .deviceNeedsPlace) }
  }

  /// Names as long as people make them, which must neither cover nor push out what sits beside them.
  private static func lengthenNames(_ world: inout FakeBackend.World) {
    let more = "-with-a-name-nobody-thought-would-ever-get-this-long"
    let words = " and everything else that turned out to depend on it, in every service at once"
    for i in world.sessions.indices {
      world.sessions[i].title += words
      world.sessions[i].repoDisplayName += more
      world.sessions[i].branchName += more
    }
    for i in world.archivedSessions.indices { (world.archivedSessions[i].title += words, world.archivedSessions[i].repoDisplayName += more) }
    for key in world.chats.keys { for i in world.chats[key]!.indices { world.chats[key]![i].title += words } }
    for i in world.machines.indices { world.machines[i].hostname += more }
    for i in world.repositories.indices { world.repositories[i].displayName += more }
    for i in world.organizations.indices { world.organizations[i].name += words }
    for i in world.labels.indices { world.labels[i].name += more }
    for i in world.savedViews.indices { world.savedViews[i].name += words }
    for i in world.jobs.indices { world.jobs[i].name += more }
  }

  @MainActor public func apply(to model: AppModel) {
    // A real page in place of the preview's, for its pictures.
    if let page = ProcessInfo.processInfo.environment["BOSS_DEMO_PROOF"].flatMap(URL.init(string:)) {
      (model.router.current as? FakeBackend)?.update { $0.proofPageStandIn = page }
    }
    let fake = model.router.current as? FakeBackend
    let machines = fake?.world.machines ?? []
    model.previewDevices = DeviceList(
      preview: machines.enumerated().map { i, m in
        DeviceList.Device(
          id: "dev-\(m.id)", kind: .daemon, label: "", cloudID: m.id, fingerprint: i == 0 ? "K7QN-W2FD-6XHB-M4TR" : "P3VC-5LJA-ZE6S-Q5NY",
          addedAt: FakeBackend.previewNow.addingTimeInterval(-86400 * Double(20 - i)), trust: i == 0 && parts.first == "untrusted" ? .unconfirmed : .trusted)
      } + [
        DeviceList.Device(id: "dev-web", kind: .browser, label: "Safari on Mac", fingerprint: "2SKD-EGZR-YBO6-MFTQ", addedAt: FakeBackend.previewNow.addingTimeInterval(-86400 * 9)),
        DeviceList.Device(id: "dev-me", kind: .browser, label: "Bossanova for iPhone", fingerprint: "MR3D-T2S6-RSU5-FJRB", addedAt: FakeBackend.previewNow, isThisDevice: true),
      ],
      newDevices: NewDevices(letsIn: parts.last != "off"), letIn: ["dev-web"],
      trusts: { d in fake?.update { $0.unconfirmedMachines.remove(d.cloudID) } })
    switch parts.first {
    case "needs": model.show(.view(.needs))
    case "working": model.show(.view(.working))
    case "trash": model.sidebarSelection = .trash
    case "drawer": model.isSidebarPopoverShown = true
    case "filter": model.isFilterMenuShown = true
    case "reconnecting":
      Task {
        // Once the rows have been answered, every read starts failing.
        try? await Task.sleep(for: .seconds(1))
        (model.router.current as? FakeBackend)?.fail(with: BackendError(.offline, "Bossanova Cloud is unreachable"))
        model.router.readAgain()
      }
      if parts.count > 1 { DemoRoute(parts: Array(parts.dropFirst())).apply(to: model) }
    case "store":
      // The App Store pictures: store/<list|question|review|markup|terminal|new|schedules>, in the made-up shop.
      switch parts.last {
      case "question": model.open(sessionID: "coupon", tab: .chats, chatID: FakeBackend.World.storeQuestionChatID)
      case "review", "markup": model.open(sessionID: "delivery", tab: .proof)
      case "terminal": model.open(sessionID: "promo", tab: .terminal, chatID: FakeBackend.World.storeTerminalChatID)
      case "new":
        model[draft: .newSession] = "Let shoppers reorder from a past order. Keep the sizes, and say so when something is sold out."
        model.isNewSessionShown = true
      case "schedules": model.requestedSettingsPage = .scheduler
      default: break
      }
    case "long", "free":
      if parts.count > 1 { DemoRoute(parts: Array(parts.dropFirst())).apply(to: model) }
    case "unreachable":
      Task {
        try? await Task.sleep(for: .seconds(12))
        fake?.fail(with: nil)
      }
      if parts.count > 1 { DemoRoute(parts: Array(parts.dropFirst())).apply(to: model) }
    case "offline-machine", "offline-line":
      // A registered machine that went offline four minutes ago, with no session left or beside them.
      (model.router.current as? FakeBackend)?.update { world in
        if parts.first == "offline-machine" { world.sessions = [] }
        world.offlineMachines = [
          Machine(id: "studio", hostname: "studio", isOnline: false, lastConnectedAt: FakeBackend.previewNow.addingTimeInterval(-240))
        ]
      }
    case "services":
      // services/<stopped|running|waiting|failed>, on the session whose project has a serve command.
      guard let id = fake?.world.sessions.first(where: \.hasServeCommand)?.id else { break }
      fake?.update { w in
        guard let at = w.sessions.firstIndex(where: { $0.id == id }) else { return }
        w.sessions[at].isServeRunning = ["running", "waiting"].contains(parts.last)
        if parts.last == "running" {
          w.sessions[at].serviceLinks = [
            ServiceLink(label: "web", url: "https://studio.tail1234.ts.net:5173"), ServiceLink(label: "api", url: "https://studio.tail1234.ts.net:8082"),
          ]
        }
        if parts.last == "failed" {
          w.sessions[at].serveError = """
            The serve command stopped with status 1:
            > web@1.0.0 dev /Users/you/web
            > vite --port 5173 --strictPort --host studio.tail1234.ts.net
            error when starting dev server:
            Error: Port 5173 is already in use
                at Server.onError (file:///Users/you/web/node_modules/vite/dist/node/chunks/dep-BB45zftM.js:45596:18)
                at Server.emit (node:events:518:28)
                at emitErrorNT (node:net:1976:8)
            """
        }
      }
      DemoRoute(parts: ["session", id, "details"]).apply(to: model)
    case "held":
      for text in ["And add a test for the case where the receiver answers 410.", "Then update the changelog."] {
        model.hold(
          HeldMessage(entry: OutboxEntry(text: text, hasFiles: false, messages: []), sessionID: "s-question", chatID: "c-q1", heldAt: Date(), reason: .prompt))
      }
      if parts.count > 1 { model.open(sessionID: "s-question", tab: .chats, chatID: "c-q1") }
    case "offers":
      // offers, or offers/<rule|accounts>.
      fake?.update { $0.makeOffers(now: FakeBackend.previewNow) }
      switch parts.last {
      case "rule":
        model.beginCatchUp(Array((fake?.world.sessions ?? []).needIDs.prefix(1)))
        Task {
          while model.ruleOffer == nil { try? await Task.sleep(for: .milliseconds(20)) }
          if let id = model.catchUp?.currentID { model.catchUp?.finish(id, .skipped) }
        }
      case "accounts": model.requestedSettingsPage = .agentAccounts
      default:
        // Both are read once a minute or less, and the first read is over.
        Task {
          try? await SharedReader(.repositories).load()
          try? await SharedReader(.planLeft).load()
        }
      }
    case "limit":
      // limit, or limit/waiting: the chat's agent is at its limit.
      fake?.update { $0.limitChat("c-q1", now: FakeBackend.previewNow, isWaiting: parts.last == "waiting") }
      model.open(sessionID: "s-question", tab: .chats, chatID: "c-q1")
    case "stack":
      // stack/<chat|details|order|move>, or the list alone.
      fake?.update { $0.stackSessions(now: FakeBackend.previewNow) }
      switch parts.last {
      case "chat": model.open(sessionID: "tax-report", tab: .chats, chatID: FakeBackend.World.stackedChatID)
      case "details": DemoRoute(parts: ["session", "tax-report", "details"]).apply(to: model)
      case "order": model.isMergeOrderShown = true
      case "move": model.movingSession = fake?.world.sessions.first { $0.id == "export" }
      default: break
      }
    case "builder":
      // builder/<chat|order>, or the list alone.
      fake?.update { $0.buildPullRequests(now: FakeBackend.previewNow) }
      switch parts.last {
      case "chat": model.open(sessionID: FakeBackend.World.supervisorID, tab: .chats, chatID: FakeBackend.World.buildingChatID)
      case "order": model.isMergeOrderShown = true
      default: break
      }
    case "settings-security": model.requestedSettingsPage = .security
    case "settings-devices": model.requestedSettingsPage = .devices
    case "untrusted":
      // The session's computer is not confirmed yet: a file fails, and the way to confirm it shows.
      if let first = machines.first { fake?.update { $0.unconfirmedMachines = [first.id] } }
      if parts.count > 1, parts[1] == "devices" {
        model.requestedSettingsPage = .devices
      } else {
        model.open(sessionID: "s-question", tab: parts.count > 1 ? .terminal : .chats, chatID: "c-q1")
      }
    case "prompt":
      // Claude waits on a prompt that could not be read, with a message behind it.
      (model.router.current as? FakeBackend)?.update { w in w.transcripts["c-q1"]?.messages.removeAll { $0.question != nil } }
      model.hold(
        HeldMessage(entry: OutboxEntry(text: "Ok", hasFiles: false, messages: []), sessionID: "s-question", chatID: "c-q1", heldAt: Date(), reason: .prompt))
      model.open(sessionID: "s-question", tab: .chats, chatID: "c-q1")
    case "permission":
      // A long command cut off at the top, with a warning and a countdown, whose id has moved on.
      fake?.update { w in
        guard let at = w.transcripts["c-q1"]?.messages.lastIndex(where: { $0.question != nil }) else { return }
        w.movedPrompts = parts.last == "gone" ? 9 : 2
        w.transcripts["c-q1"]?.messages[at].question = ChatQuestion(
          id: "p", text: "Do you want to proceed?", options: ["Yes", "No"], kind: "permission",
          detail: (1...14).map { "  expect(head.title, path\($0)).toContain('Bossanova')" }.joined(separator: "\n") + "\npnpm build > /tmp/og/build.log 2>&1; pnpm exec playwright test | tail -60",
          warning: "Claude Code can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. Read the command, and don't go ahead if you can't tell what it does. ⚠ Claude Code will automatically block this request in 1:44, to avoid holding up an unattended session",
          isDetailTruncated: true)
      }
      model.open(sessionID: "s-question", tab: .chats, chatID: "c-q1")
    case "signedout":
      // The chat's Claude has lost its sign-in since the person's last message.
      fake?.update { w in
        w.transcripts["c-q1"]?.messages.removeAll { $0.question != nil }
        w.transcripts["c-q1"]?.messages += [
          ChatMessage(id: 9001, role: .user, text: "Add a test for a receiver that answers 410.", timestamp: "2026-07-24T09:41:00Z"),
          ChatMessage(id: 9002, role: .assistant, text: "Login expired · Please run /login", timestamp: "2026-07-24T09:41:05Z"),
        ]
        for (id, chats) in w.chats { for at in chats.indices where chats[at].id == "c-q1" { w.chats[id]?[at].status = .idle } }
      }
      model.open(sessionID: "s-question", tab: .chats, chatID: "c-q1")
    case "words":
      // The question also takes the person's own words, on the page the rest of the route names.
      fake?.update { w in
        guard let at = w.transcripts["c-q1"]?.messages.lastIndex(where: { $0.question != nil }) else { return }
        w.transcripts["c-q1"]?.messages[at].question?.hasFreeText = true
      }
      DemoRoute(parts: Array(parts.dropFirst())).apply(to: model)
    case "plan":
      // A plan to approve; plan/part is cut short, and plan/none came without its text, as Grok's does.
      fake?.update { w in
        guard let at = w.transcripts["c-q1"]?.messages.lastIndex(where: { $0.question != nil }) else { return }
        let plan = """
          ## Retry failed webhooks

          Deliveries that fail are dropped today. This keeps them and tries again.

          1. Add a `retry_at` column to **webhook_deliveries**.
          2. Try again after 1, 5 and 30 minutes, then give up.
          3. Show the next try on the deliveries page.

          ```sql
          ALTER TABLE webhook_deliveries ADD COLUMN retry_at timestamptz;
          ```

          ### Tests

          - A receiver that answers 500 twice, then 200
          - A receiver that answers 410 is not tried again
          """
        w.transcripts["c-q1"]?.messages[at].question = ChatQuestion(
          id: "plan", title: "Claude's plan", text: "Would you like to proceed?", options: ["Yes, and use auto mode", "Yes, manually approve edits"],
          hasFreeText: true, kind: "permission", detail: parts.last == "none" ? "" : plan, isDetailTruncated: parts.last == "part")
      }
      model.open(sessionID: "s-question", tab: .chats, chatID: "c-q1")
    case "new": model.isNewSessionShown = true
    case "sendto":
      if let file = PickedFile.keep(Data("lane,rate\nAMS-NYC,1.94\n".utf8), named: "freight-rates.csv") { model.incomingFiles = [file] }
    case "sent":
      // A message with files from this phone, one from another device, and one whose files are gone.
      let chart = UIGraphicsImageRenderer(size: CGSize(width: 640, height: 480)).image { c in
        UIColor.systemIndigo.setFill()
        c.fill(CGRect(x: 0, y: 0, width: 640, height: 480))
        UIColor.white.setFill()
        for at in 0..<6 { c.fill(CGRect(x: 60 + at * 90, y: 400 - at * 50, width: 60, height: 40 + at * 50)) }
      }
      fake?.update { w in
        w.chatFiles = ["upload-7.png": chart.pngData() ?? Data(), "upload-8.csv": Data("lane,rate\nAMS-NYC,1.94\n".utf8)]
        w.transcripts["c-m1", default: Transcript(messages: [], exists: true)].messages.append(
          ChatMessage(id: 89, role: .user, text: "/tmp/bossd-chat-uploads-1/upload-5.png /tmp/bossd-chat-uploads-1/upload-6.png From last month"))
        w.transcripts["c-m1", default: Transcript(messages: [], exists: true)].messages.append(
          ChatMessage(id: 90, role: .user, text: "/tmp/bossd-chat-uploads-1/upload-7.png /tmp/bossd-chat-uploads-1/upload-8.csv From my other device"))
      }
      let picture = UIGraphicsImageRenderer(size: CGSize(width: 390, height: 520)).image { c in
        UIColor.systemTeal.setFill()
        c.fill(CGRect(x: 0, y: 0, width: 390, height: 520))
        UIColor.white.setFill()
        for y in stride(from: 40, to: 480, by: 60) { c.fill(CGRect(x: 30, y: y, width: 330 - y / 3, height: 26)) }
      }
      let files = [PickedFile.keep(picture.pngData() ?? Data(), named: "IMG_8882.png"), PickedFile.keep(Data("a,b".utf8), named: "freight-rates.csv")]
      model.filesForChat["c-m1"] = files.compactMap { $0 }
      model.open(sessionID: "s-merge", tab: .chats, chatID: "c-m1")
    case "live":
      // The Lock Screen card, for a screenshot: the preview world has nothing else to put it there.
      Task {
        @SharedReader(.sessions) var list
        try? await $list.load()
        SessionTitles.shared?.save(list.sessions)
        SystemCards().start(LiveCard(sessions: list.sessions), now: Date())
      }
    case "answer", "catchup", "tasks":
      Task {
        @SharedReader(.sessions) var list
        try? await $list.load()
        if parts.first == "tasks" {
          // The demo world with a chat that asked two tasks: tasks for their cards, tasks/chat for the chat, tasks/list for its list.
          (model.router.current as? FakeBackend)?.update { w in
            w.askTasks(of: "s-question")
            // tasks/idle: the chat asked and stopped, with no question of its agent's own.
            guard parts.last == "idle" else { return }
            w.transcripts["c-q1"]?.messages.removeAll { $0.question != nil }
            for at in w.chats["s-question"]?.indices ?? 0..<0 { w.chats["s-question"]?[at].status = .idle }
          }
          @SharedReader(.organizations) var organizations
          try? await $organizations.load()
          try? await $list.load()
          guard let s = list.sessions.first(where: { $0.id == "s-question" }) else { return }
          if parts.last == "list" { DemoRoute(parts: ["session", s.id, "chats"]).apply(to: model) } else if parts.count > 1 { model.open(sessionID: s.id, tab: .chats, chatID: s.attention.targetChatID) } else {
            model.beginAnswer(s)
          }
        } else if parts.first == "answer" {
          model.answeringSession = list.sessions.first { $0.id == (parts.count > 1 ? parts[1] : "s-question") }
        } else {
          var pass = CatchUp(ids: list.sessions.needIDs)
          // catchup/2 opens on the third card, and catchup/9 on the end.
          for id in pass.ids.prefix(parts.count > 1 ? Int(parts[1]) ?? 0 : 0) { pass.finish(id, .skipped) }
          model.catchUp = pass
        }
      }
    case "restarting":
      // A computer that stays away long enough for the list behind its page to lose it.
      fake?.update { $0.looksAway = 8 }
      model.requestedSettingsPage = .machines
    case "settings":
      switch parts.count {
      case 1: model.settingsOpenRequest += 1
      case 2: model.requestedSettingsPage = SettingsPages.named(parts[1])
      default: model.requestedSettingsPage = .org(parts[1], parts[2])
      }
    case "session":
      guard parts.count > 1 else { return }
      let id = parts[1]
      model.open(sessionID: id, tab: parts.count > 2 && parts[2] == "proof" ? .proof : parts.count > 2 && parts[2] == "terminal" ? .terminal : .chats)
      guard parts.count > 2 else { return }
      Task {
        // After the stack has opened the session, whose opening defaults would replace the place.
        try? await Task.sleep(for: .milliseconds(600))
        switch parts[2] {
        case "details": model.go(.details)
        case "chats": model.go(.chatList)
        case "chat" where parts.count > 3: model.go(.chat(parts[3]))
        case "newchat": model.newChatSessionID = id
        default: break
        }
      }
    default: break
    }
  }
}
