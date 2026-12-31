import BossClient
import BossCore
import Dependencies
import Foundation
import Observation
import Sharing

/// What the sidebar has selected: a built-in view, a favorite or the Trash. Quick filters by
/// organization, machine and repository are toggles beside the selection, as on the web.
public enum SidebarItem: Hashable, Sendable {
  case view(BuiltinView)
  case saved(String)
  case favorite(String)
  case trash

  /// The favorite target of a view, which names its tab in the person's order; nil for the rest.
  public var viewTarget: String? {
    switch self {
    case .view(let view): view.target
    case .saved(let id): "view:\(id)"
    case .favorite, .trash: nil
    }
  }
}

public enum DetailTab: String, CaseIterable, Identifiable, Sendable {
  case chats, terminal, proof

  public var id: String { rawValue }
  public var title: String {
    switch self {
    case .chats: "Chats"
    case .terminal: "Terminal"
    case .proof: "Review page"
    }
  }
  public var icon: WebIconName {
    switch self {
    case .chats: .chat
    case .terminal: .terminal
    case .proof: .proof
    }
  }
}

/// The window's state and the actions screens run. Reads come from shared keys; writes are plain
/// backend calls whose failures land in `banner`.
@MainActor
@Observable
public final class AppModel {
  /// The built-in view on screen. Choosing one shows its own filter unedited, as its tab does on
  /// the web; Needs you and Working are All sessions filtered to that status.
  public var view: BuiltinView = .all {
    didSet {
      savedViewID = nil
      isTrashShown = false
      showOwnFilter(view.filter)
    }
  }
  /// The Trash shows in the list's place, as the web's `/trash` route does.
  public var isTrashShown = false
  /// The sidebar's organization, machine and repository picks: on All sessions, those the filter
  /// makes, as the web's `quickSelectionOf` reads them. Picking replaces the filter with the picks
  /// alone, starting All sessions afresh.
  public var quick: QuickSelection {
    get { view == .all && savedViewID == nil ? QuickSelection(filter: filter) : QuickSelection() }
    set {
      view = .all
      filter = newValue.filter
    }
  }
  /// The saved view whose filter the list shows, if one is open, and its name.
  public var savedViewID: String? { didSet { if savedViewID == nil { savedViewName = nil } } }
  public var savedViewName: String?
  /// The current filter is being named as a new view, in the row under the view tabs.
  public var isNamingView = false
  /// The session whose label picker is open, from its More actions menu.
  public var labelPickerSessionID: String?
  /// Whether the sidebar shows beside the pane. A wide window starts with it, a narrower one without.
  public var isSidebarShown = true
  /// Whether the one-pane window shows the sidebar in a popover from its breadcrumb row.
  public var isSidebarPopoverShown = false
  /// Whether the breadcrumb row shows Find in view in place of New session.
  public var isFindShown = false
  /// Bumped by ⌘F and the command menu's Find in view: the find box takes the keyboard and selects
  /// its text, so typing replaces it, as on the web.
  public var findRequest = 0

  /// Bumped by Enter in Find in view: the list takes the keyboard on its first session, so the
  /// arrows go on through what Find left, as on the web.
  public var listFocusRequest = 0

  /// The view tab the keyboard is on after v, ringed as a highlighted card is; nil while the
  /// board or the list has the keyboard (ViewTabKeys.swift).
  public var focusedViewTab: SidebarItem?

  /// Opens Find in view with the keyboard in it.
  public func find() {
    if selectedSessionID != nil { selectedSessionID = nil }
    isFindShown = true
    findRequest += 1
  }

  /// Hands the keyboard from Find in view to the list, at its first session.
  public func focusList() {
    listFocusRequest += 1
  }
  public var selectedSessionID: String? { didSet { openedPullRequestID = nil } }
  /// The session the list's keys point at (the web's board selection): the arrows and j and k
  /// move it, and Enter or → opens it. Distinct from the open session, so moving never opens one.
  public var highlightedSessionID: String?
  public var detailTab: DetailTab = .chats { didSet { (onePanePage, openedPullRequestID) = (nil, nil) } }
  /// A chat picked takes what is typed, though the person had left the last one's box: on the
  /// Terminal tab nothing else ends the shortcuts.
  public var selectedChatID: String? { didSet { (onePanePage, openedPullRequestID, hasLeftReply) = (nil, nil, false) } }
  /// The open session showing its coordinator chat, as the sidebar's Orchestrators rows open it,
  /// until another session is opened. A chat picked by hand still wins.
  public private(set) var coordinatorSessionID: String?
  /// A one-pane window's own screen, Details or the chat list, while it shows; a wider window shows
  /// them beside the view. Choosing a view or a chat leaves it.
  public private(set) var onePanePage: SessionPlace?
  /// The session `sessionSelected` last placed. Until it is the selected one, the place is still the
  /// session's before it.
  public private(set) var placedSessionID: String?
  /// The open session with its chats, once a phone's session screen has read them.
  public var openChats: OpenChats?

  public struct OpenChats: Equatable {
    public let session: Session
    public let chats: [Chat]

    public init(session: Session, chats: [Chat]) { (self.session, self.chats) = (session, chats) }
  }
  public var isInspectorShown = true
  /// Whether the open session has a review page, whose replies pane takes the details panel's
  /// place beside it. The open session's view keeps it current.
  public var openSessionHasProofPage = false
  /// Details opened over the review page; as on the web it lasts until closed or the session
  /// changes, and is not remembered.
  public var isDetailsOverReviewShown = false
  /// How the window arranges its panes; the root view sets it from the window's width.
  public private(set) var windowLayout: WindowLayout = .wide
  /// Whether narrowing the window hid the inspector, so widening it again brings it back.
  private var isInspectorFoldedByWidth = false
  public var search = ""
  /// What the list is filtered by: the open view's own filter, or the person's edit of it.
  public var filter = FacetFilter()
  /// The open view's own filter, which the filter bar's Clear (Reset on a saved view) returns to.
  public private(set) var viewFilter = FacetFilter()
  /// A saved view keeps its chips out of sight until it is edited or the Filter menu is opened on
  /// it, as on the web.
  public private(set) var showsSavedFilter = false
  // Preferences, kept between launches.
  public var ordering: SessionOrdering = .quickest { didSet { prefs.set(ordering.rawValue, forKey: "ordering") } }
  /// The person's own grouping and sub-sessions, which signed in follow the account to the web. An
  /// open saved view's stand over them.
  public var grouping: ListGrouping = .status {
    didSet {
      prefs.set(grouping.rawValue, forKey: "grouping")
      push(PreferencesPatch(grouping: grouping), if: grouping != oldValue)
    }
  }
  public var subSessions: SubSessions = .nested {
    didSet {
      prefs.set(subSessions.rawValue, forKey: "subSessions")
      push(PreferencesPatch(subSessions: subSessions), if: subSessions != oldValue)
    }
  }
  /// Changes to a saved view's display on their way to it, over what the shared list last read.
  private var viewDisplayEdits: [String: ViewDisplayOptions] = [:]
  /// The saved views' order as just dragged, until the server's own list has it.
  private var viewOrderEdit: [String]?
  /// The parent rows the person folded, by family key; every other parent is open.
  public private(set) var foldedFamilies: Set<String> = []
  /// Writes preferences and saved view displays in the order they were made, since each sends a
  /// whole stored value and a late one would put back what an earlier one replaced.
  @ObservationIgnored let displayWrites = SerialWrites()
  /// The board until chosen otherwise, as the web defaults (services/web/src/features/sessions/lib/displayOptions.ts).
  public var layout: SessionsLayout = .board {
    didSet {
      prefs.set(layout.rawValue, forKey: "layout")
      push(PreferencesPatch(layout: layout), if: layout != oldValue)
    }
  }
  /// The layout the list draws: the chosen one, or the list when the window shows one pane.
  public var shownLayout: SessionsLayout { windowLayout.shown(layout) }

  /// Follows the window's width. Leaving the wide layout folds the inspector away, as the web
  /// folds its side panels; coming back to it restores the inspector if the width hid it.
  public func setWindowLayout(_ new: WindowLayout) {
    guard new != windowLayout else { return }
    if new == .wide {
      if isInspectorFoldedByWidth { isInspectorShown = true }
      isInspectorFoldedByWidth = false
    } else if windowLayout == .wide, isInspectorShown {
      isInspectorShown = false
      isInspectorFoldedByWidth = true
    }
    windowLayout = new
  }

  /// Each working session's last step, for its row.
  public internal(set) var lastSteps: [String: AgentStep] = [:]
  public let proofThumbnails = ProofThumbnails()
  /// The files sent from this device, which its chats show under their messages.
  public let sentFiles = SentFiles()
  /// Files another app handed over, until the person picks the chat they are for.
  public var incomingFiles: [URL] = []
  /// Files picked for a chat, by its id, until its reply box takes them.
  public var filesForChat: [String: [URL]] = [:]

  /// The details rows and cards show beside the title and status.
  public var properties: [RowProperty] = RowProperty.defaults {
    didSet { prefs.set(properties.map(\.rawValue), forKey: "rowProperties") }
  }
  /// Where a session opens: its review page when it has one, or its chats.
  public var opensOnReviewPage = true {
    didSet {
      prefs.set(opensOnReviewPage, forKey: "opensOnReviewPage")
      push(PreferencesPatch(opensOnReviewPage: opensOnReviewPage), if: opensOnReviewPage != oldValue)
    }
  }
  /// Light, dark or the system's; applied to every window.
  public var theme: AppTheme = .system {
    didSet {
      prefs.set(theme.rawValue, forKey: "theme")
      applyTheme()
      push(PreferencesPatch(theme: theme), if: theme != oldValue)
    }
  }
  public var notifyWhenNeeded = true { didSet { prefs.set(notifyWhenNeeded, forKey: "notifyWhenNeeded") } }
  /// The iPhone's notifications show a session's question and its answers.
  public var answersFromNotification = true { didSet { prefs.set(answersFromNotification, forKey: "answersFromNotification") } }
  /// The iPhone keeps a card on the Lock Screen while an agent works or needs the person.
  public var showsLiveStatus = true { didSet { prefs.set(showsLiveStatus, forKey: "showsLiveStatus") } }
  /// Notify about sessions in every organization; otherwise only the one the list is narrowed to.
  public var notifyAllOrganizations = true {
    didSet {
      prefs.set(notifyAllOrganizations, forKey: "notifyAllOrganizations")
      push(PreferencesPatch(isNotifyAllOrgs: notifyAllOrganizations), if: notifyAllOrganizations != oldValue)
    }
  }
  public var hasCompletedFirstRun = false { didSet { prefs.set(hasCompletedFirstRun, forKey: "hasCompletedFirstRun") } }
  /// The session actions pinned beside the More actions menu, as action ids. Signed in they follow
  /// the account, shared with the web; this Mac keeps the last copy.
  public var pinnedActions: [String] = SessionAction.defaultPins { didSet { prefs.set(pinnedActions, forKey: "pinnedActions") } }
  @ObservationIgnored var preferenceSync: Task<Void, Never>?
  @ObservationIgnored private var sessionsReadSync: Task<Void, Never>?
  /// Set while adopting the account's preferences, so adopting them does not write them back.
  @ObservationIgnored var isAdopting = false
  @ObservationIgnored let prefs: UserDefaults
  public var isNewSessionShown = false
  /// The machine and agent New session opens on, when it was opened for one.
  public var newSessionStart: NewSessionStart?
  /// A request to open New chat for this session in its own window, answered by the main window.
  public var newChatSessionID: String?
  /// The chat list's arrow keys move through chats without taking the keyboard from the list;
  /// a click, Enter or → puts it in the chat's reply box.
  public var keepsKeyboardOnChatList = false
  /// Bumped by Enter or → on the chat list: the open chat's reply box takes the keyboard.
  public var replyFocusRequest = 0
  /// The person took the keyboard out of the chat's reply box or terminal, by Escape or a click
  /// elsewhere, so letters are shortcuts until it is back there or in an answer's own field.
  @ObservationIgnored public var hasLeftReply = false
  /// The chat that became the shown one by itself, whose conversation so leaves the keyboard alone.
  @ObservationIgnored public var swappedChatID: String?
  /// Until then a character typed outside any field is dropped: see `dropStrayTyping`.
  @ObservationIgnored private var strayUntil: ContinuousClock.Instant?

  /// The shown chat changed by itself, perhaps under a reply being typed.
  public func chatSwapped(to chatID: String) {
    swappedChatID = chatID
    if !hasLeftReply { dropStrayTyping() }
  }

  /// Letters are dropped until the typing pauses, so a reply's end never reaches another agent
  /// (useWorkbenchKeys.ts `dropStrayTyping`).
  public func dropStrayTyping() { strayUntil = .now + .seconds(1) }

  public var isDroppingStrayTyping: Bool { strayUntil.map { ContinuousClock.now < $0 } ?? false }

  /// The chat over whose reply box the person answers what the session's other chats ask: each next
  /// question opens there by itself, until Later.
  public var answeringInChatID: String?
  /// Long answers the agent has whose task is still open, by task id: trying again only closes it.
  @ObservationIgnored private var sentAnswers: [String: String] = [:]
  /// Each chat's unsent reply by chat id, as the web's chatDrafts.ts keeps it: a reply outlives a
  /// chat switch and the chat view's layout change. `subscript(draft:)` keeps the other sheets' words here.
  public var replyDrafts: [String: String] = [:] { didSet { if replyDrafts != oldValue { saveDraftsSoon() } } }
  /// Where drafts outlive the app. Setting it brings back those already there.
  @ObservationIgnored public var draftStore: DraftStore? { didSet { readDraftStore() } }
  /// Until the drafts on disk are read, saving would lose them.
  @ObservationIgnored var isDraftStoreRead = false
  @ObservationIgnored var draftSave: Task<Void, Never>?
  /// Each chat's sent replies its transcript has not shown yet, by chat id, as the web's outbox.
  public var outbox: [String: [OutboxEntry]] = [:]
  /// Messages that could not go yet, oldest first, in every chat.
  public var held: [HeldMessage] = [] { didSet { if isHeldStoreRead { heldStore?.save(held) } } }
  @ObservationIgnored var heldTries: [String: Date] = [:]
  /// Where held messages outlive the app. Setting it brings back those already there.
  @ObservationIgnored public var heldStore: HeldMessageStore? { didSet { readHeldStore() } }
  /// Until the messages on disk are read, saving would lose them.
  @ObservationIgnored var isHeldStoreRead = false
  /// The files in each chat's reply box, by chat id, kept beside its words. `replyFiles(for:chatID:)`
  /// reads it.
  @ObservationIgnored var replyFiles: [String: (generation: Int, daemonID: String, files: ReplyFiles)] = [:]
  /// Settings opens on the Scheduler when the command menu asks for it.
  public var opensSchedulerInSettings = false
  /// Settings opens on this page when another view asks for it (for example, to approve this Mac).
  public var requestedSettingsPage: SettingsDestination?
  /// The filter menu, which `f` opens from the list as on the web.
  public var isFilterMenuShown = false { didSet { if isFilterMenuShown { showsSavedFilter = true } } }
  public var isCommandMenuShown = false
  public var isShortcutsShown = false
  /// Whether the recovery-phrase sheet is open.
  public var isRecoveryPhraseShown = false
  /// Set once this launch has offered a recovery phrase, in the first run or the sheet, so Later
  /// means "not now" and the next launch asks again until the roster has a recovery key.
  @ObservationIgnored public var hasOfferedRecoveryPhrase = false
  @ObservationIgnored var recoveryPhraseCheck: Task<Void, Never>?
  public var renamingSessionID: String?
  /// The chat whose rename sheet is open, from its row's menu or the session's ⋯.
  public var renamingChatID: String?
  public var confirm: Confirmation?
  public var banner: Banner?
  /// The schedules being started by hand, so a second press starts nothing more.
  public internal(set) var startingSchedules: Set<String> = []
  /// The sessions and chats a swipe took off their lists, hidden there while Undo can still bring
  /// them back and until they are gone.
  public internal(set) var leaving: Set<String> = []
  @ObservationIgnored var leavings: [String: Leaving] = [:]
  /// How long a swiped row waits for Undo.
  @ObservationIgnored public var undoHold: Duration = .seconds(5)
  /// Where the open session last stood among those that need the person, from 0, so the next one
  /// is still the next once it no longer needs them.
  @ObservationIgnored public var queuePlace = 0
  /// The session whose Services menu is open.
  public var servicesSessionID: String?
  /// The starts (true) and stops of a session's services asked for here and not done yet.
  var serving: [String: Bool] = [:]
  /// The merges started here, by session: running, then done for `mergedShown`.
  public internal(set) var merges: [String: MergeStage] = [:]
  @ObservationIgnored public var mergedShown: Duration = .seconds(2)
  /// The screens open now on which a person compares a computer's fingerprint.
  public var comparisons: Set<UUID> = []
  /// The banner, unless a person compares a fingerprint. Its words can be the cloud's, which can
  /// write another fingerprint in them, so it waits until the comparison is over.
  public var visibleBanner: Banner? { comparisons.isEmpty ? banner : nil }

  public struct Confirmation: Identifiable, Sendable {
    public let id = UUID()
    public var title: String
    public var message: String
    public var actionTitle: String
    public var isDestructive: Bool
    public var cancelTitle = "Cancel"
    /// Return takes the cancel button, for an action that cannot be undone.
    public var isCancelDefault = false
    public var action: @MainActor @Sendable () async -> Void

    public init(
      title: String, message: String, actionTitle: String, isDestructive: Bool, cancelTitle: String = "Cancel",
      isCancelDefault: Bool = false, action: @escaping @MainActor @Sendable () async -> Void
    ) {
      self.title = title
      self.message = message
      self.actionTitle = actionTitle
      self.isDestructive = isDestructive
      self.cancelTitle = cancelTitle
      self.isCancelDefault = isCancelDefault
      self.action = action
    }
  }

  public struct Banner: Identifiable, Equatable, Sendable {
    public let id = UUID()
    public var text: String
    public var isError: Bool
    /// Shown as an Undo button while the banner is up.
    public var undo: (@MainActor @Sendable () -> Void)?
    /// What the Mac's Edit menu calls the thing Undo takes back, as in "Undo Archive".
    public var undoName = ""
    /// A button that leads somewhere, such as What's new, where there is nothing to undo.
    public struct Link: Sendable {
      public var title: String
      public var open: @MainActor @Sendable () -> Void

      public init(_ title: String, open: @escaping @MainActor @Sendable () -> Void) {
        self.title = title
        self.open = open
      }
    }
    public var link: Link?
    /// Does it again, once undone.
    public var redo: (@MainActor @Sendable () -> Void)?
    /// Stays until it is closed, for what ended while the person may have been away.
    public var isKept = false
    /// How long it stays by itself, if it goes by itself.
    public var stays: Duration? { isKept ? nil : .seconds(isError || undo != nil || link != nil ? 6 : 3) }
    /// What the phone does in the hand as the banner shows.
    public enum Feel: Sendable { case success, error, light, none }
    private var ownFeel: Feel?
    /// Its own, else light for something Undo takes back, which is no more than a tap.
    public var feel: Feel { ownFeel ?? (isError ? .error : undo != nil ? .light : .success) }

    public init(text: String, isError: Bool, feel: Feel? = nil, undo: (@MainActor @Sendable () -> Void)? = nil) {
      self.text = text
      self.isError = isError
      self.ownFeel = feel
      self.undo = undo
    }

    public static func == (a: Banner, b: Banner) -> Bool { a.id == b.id }
  }

  /// The pass through what needs the person, while it is open.
  public var catchUp: CatchUp?
  /// Out of the way while a session is open, and back where it was on the return to the list.
  public var isCatchUpShown: Bool { catchUp != nil && selectedSessionID == nil }
  /// The session whose question is being answered over the list.
  public var answeringSession: Session?
  /// The session whose send-back note is being written.
  public var sendBackSession: Session?
  /// The session whose history is shown.
  public var historySession: Session?
  /// The session whose deleted chats are shown, to restore.
  public var chatTrashSession: Session?
  /// The session whose labels are being edited.
  public var labelSession: Session?
  /// The computers a session could go to. Held, as a reader made for one look knows none yet.
  @ObservationIgnored @SharedReader(.machines) public var machines
  /// The session a person is choosing another computer for.
  public var movingSession: Session?
  /// The order to merge in, with what waits for nothing but a merge.
  public var isMergeOrderShown = false
  /// The sessions and `MergePlace`s with a change to their stack or order on its way, by id.
  public internal(set) var changingStacks: Set<String> = []
  /// The offers answered here, until the computers say so themselves.
  public internal(set) var answeredOffers: Set<String> = []
  /// The merge rule the pass ends with.
  public internal(set) var ruleOffer: RuleOffer?
  /// The agent that is taking a chat over, by the chat's id.
  public internal(set) var continuing: [String: String] = [:]
  /// The merge runs whose end is still to be told, by `MergePlace.id`.
  @ObservationIgnored var followedRuns: Set<String> = []
  /// How often a merge run is asked how it stands.
  @ObservationIgnored public var mergeRunPoll: Duration = .seconds(5)

  /// This Mac's bossd, as the app's supervisor sees it: nil where the app does not supervise it.
  public var daemon: DaemonInfo?

  public struct DaemonInfo: Equatable, Sendable {
    public var phase: DaemonPhase
    public var isManagedByApp: Bool

    public init(phase: DaemonPhase, isManagedByApp: Bool) {
      self.phase = phase
      self.isManagedByApp = isManagedByApp
    }
  }

  /// Sign-in state; nil where the app has no account flow, such as screenshot runs.
  public var account: AccountModel?
  /// The account's devices; the preview world, which has no account, sets its own.
  public var devices: DeviceList? { account?.devices ?? previewDevices }
  public var previewDevices: DeviceList?
  /// The computer whose fingerprint is being compared.
  public var confirmingComputer: DeviceList.Device?
  public var pendingDeviceJoin: PendingDeviceJoin?
  public var pendingDeviceJoins: [PendingDeviceJoin] = []
  @ObservationIgnored private var deferredDeviceJoinIDs: Set<String> = []
  @ObservationIgnored private var inProgressDeviceJoinID: String?
  @ObservationIgnored private var inProgressDeviceJoinOwner: UUID?
  @ObservationIgnored private var queuedDeviceJoinID: String?
  @ObservationIgnored var deviceJoinPoll: Task<Void, Never>?
  @ObservationIgnored public var isApplicationActive: @MainActor () -> Bool = { Platform.isActive }

  public var isDeviceJoinInProgress: Bool { inProgressDeviceJoinID != nil }

  public func setDeviceJoinInProgress(_ inProgress: Bool, for requestID: String, owner: UUID? = nil) {
    if inProgress {
      guard pendingDeviceJoin?.id == requestID else { return }
      inProgressDeviceJoinID = requestID
      inProgressDeviceJoinOwner = owner
    } else if inProgressDeviceJoinID == requestID,
      owner == nil || inProgressDeviceJoinOwner == nil || inProgressDeviceJoinOwner == owner
    {
      inProgressDeviceJoinID = nil
      inProgressDeviceJoinOwner = nil
    }
  }

  /// This Mac's own bossd, the only place that approves browsers and new devices for it: signed in
  /// or out, never the cloud, which only relays their requests. The app sets bossd's socket;
  /// screenshot runs set their fake.
  @ObservationIgnored public var thisMachine: any ThisMachine = UnconfiguredBackend()
  /// This Mac's bossd, asked to approve this Mac's own enrolment with no code to compare; nil
  /// where there is none, such as screenshot runs.
  @ObservationIgnored public var localDeviceApprover: (any LocalDeviceApprover)?
  /// This Mac's enrolment for the signed-in account, shared by Settings and the enrolment the app
  /// starts by itself (DeviceAutoEnrol.swift).
  @ObservationIgnored var deviceEnrol: DeviceEnrolModel?
  @ObservationIgnored var deviceEnrolIdentity: String?
  @ObservationIgnored var autoEnrol: Task<Void, Never>?
  /// Bumped when enrolment needs the person: the main window opens Settings, on the page
  /// `requestedSettingsPage` names.
  public var settingsOpenRequest = 0

  /// Whether this app reaches sessions only through Bossanova Cloud, as the TestFlight Mac app does:
  /// its sandbox keeps it from this Mac's bossd, so it never offers to work locally.
  @ObservationIgnored public var isCloudOnly = false

  /// Runs a `boss` command on this Mac and throws its output when it fails.
  public typealias BossRunner = @MainActor ([String]) async throws -> Void
  /// How the app runs `boss`; nil where it has none to run, such as previews and the fake backend.
  @ObservationIgnored public var runBoss: BossRunner?
  /// What the cloud may do on this Mac; nil where the app has no `boss` to ask.
  @ObservationIgnored public var cloudAccess: (any CloudAccessSetting)?
  /// Starts this Mac's bossd again at once; nil where the app does not start it.
  @ObservationIgnored public var startDaemon: (@MainActor () -> Void)?
  @ObservationIgnored @Dependency(\.backend) public var router
  /// Whether the sessions page says its reads are failing behind the rows.
  public let sessionsNotice = ReadNotice()

  public init(account: AccountModel? = nil, preferences: UserDefaults = .standard) {
    self.account = account
    prefs = preferences
    ordering = preferences.string(forKey: "ordering").flatMap(SessionOrdering.init) ?? .quickest
    grouping = preferences.string(forKey: "grouping").flatMap(ListGrouping.init) ?? .status
    subSessions = preferences.string(forKey: "subSessions").flatMap(SubSessions.init) ?? .nested
    layout = preferences.string(forKey: "layout").flatMap(SessionsLayout.init) ?? .board
    properties = preferences.stringArray(forKey: "rowProperties").map(RowProperty.parse) ?? RowProperty.defaults
    opensOnReviewPage = preferences.object(forKey: "opensOnReviewPage") as? Bool ?? true
    notifyWhenNeeded = preferences.object(forKey: "notifyWhenNeeded") as? Bool ?? true
    answersFromNotification = preferences.object(forKey: "answersFromNotification") as? Bool ?? true
    showsLiveStatus = preferences.object(forKey: "showsLiveStatus") as? Bool ?? true
    notifyAllOrganizations = preferences.object(forKey: "notifyAllOrganizations") as? Bool ?? true
    hasCompletedFirstRun = preferences.bool(forKey: "hasCompletedFirstRun")
    pinnedActions = preferences.stringArray(forKey: "pinnedActions") ?? SessionAction.defaultPins
    theme = preferences.string(forKey: "theme").flatMap(AppTheme.init) ?? .system
    applyTheme()
  }

  /// Keeps `sessionsNotice` with the sessions read from the first time the page draws, and on
  /// while the page is away, so a failure is timed from when it began.
  public func startFollowingSessionsRead() {
    guard sessionsReadSync == nil else { return }
    let health = router.health(of: ResourceID("sessions"))
    sessionsReadSync = Task { [weak self] in
      for await next in health { self?.sessionsNotice.update(next) }
    }
  }

  /// The words and tone of the sessions notice. The supervised bossd explains a failure only
  /// while the window reads it.
  public var sessionsConnection: ConnectionState {
    sessionsNotice.state(daemon: router.current.crossesNetwork ? nil : daemon?.phase)
  }

  /// Follows the backend: on a change, such as sign-in, closes what the old one opened, and adopts
  /// the account's preferences once the person has saved any on some device. Signed out, this
  /// Mac's own choices stand.
  public func startFollowingBackend() {
    guard preferenceSync == nil else { return }
    let router = router
    // Read now: a change of backend before the task runs must count as one.
    let current = router.generation
    preferenceSync = Task { [weak self] in
      var followed = current
      for await (backend, generation) in router.backends() {
        // The open session and chat belong to the backend that listed them. Coming back to the app
        // sends the same one again, and must leave the person where they were.
        if followed != generation { self?.leaveBackend() }
        followed = generation
        guard let p = try? await backend.accountPreferences(), p.isSaved else { continue }
        self?.adopt(p)
      }
    }
  }

  /// Asks this Mac's bossd whether the person still needs a recovery phrase and offers the sheet
  /// when they do. bossd may still be starting or signing in, so an unanswered check retries a few
  /// times; an answer, either way, ends it.
  public func startRecoveryPhraseCheck(attempts: Int = 6, interval: Duration = .seconds(10)) {
    guard recoveryPhraseCheck == nil, !hasOfferedRecoveryPhrase, hasCompletedFirstRun else { return }
    recoveryPhraseCheck = Task { [weak self] in
      for attempt in 0..<attempts {
        guard let self, !Task.isCancelled else { return }
        if let needed = try? await self.thisMachine.recoveryPhraseNeeded() {
          self.recoveryPhraseCheck = nil
          if needed { self.offerRecoveryPhrase() }
          return
        }
        if attempt + 1 < attempts { try? await Task.sleep(for: interval) }
      }
      self?.recoveryPhraseCheck = nil
    }
  }

  /// Opens the recovery-phrase sheet once per launch, never over the first run, which has its own
  /// recovery step.
  public func offerRecoveryPhrase() {
    guard !hasOfferedRecoveryPhrase, hasCompletedFirstRun else { return }
    hasOfferedRecoveryPhrase = true
    isRecoveryPhraseShown = true
  }

  public func startPollingDeviceJoins(interval: Duration = .seconds(5)) {
    guard deviceJoinPoll == nil else { return }
    deviceJoinPoll = Task { [weak self] in
      while !Task.isCancelled {
        guard let self else { return }
        await self.refreshDeviceJoins()
        do {
          try await Task.sleep(for: interval)
        } catch {
          return
        }
      }
    }
  }

  public func stopPollingDeviceJoins() {
    deviceJoinPoll?.cancel()
    deviceJoinPoll = nil
  }

  public func refreshDeviceJoins() async {
    guard let listed = try? await thisMachine.pendingDeviceJoins() else { return }
    // This Mac's own enrolment request is approved by its daemon or another device, never here.
    let ownIDs = deviceEnrol?.ownRequestIDs ?? []
    let requests = listed.filter { !ownIDs.contains($0.id) }
    let ordered = Self.orderedDeviceJoins(requests)
    pendingDeviceJoins = ordered
    let liveIDs = Set(ordered.map(\.id))
    deferredDeviceJoinIDs.formIntersection(liveIDs)
    if let current = pendingDeviceJoin {
      if let updated = ordered.first(where: { $0.id == current.id }), updated != current {
        pendingDeviceJoin = updated
      }
      return
    }
    guard queuedDeviceJoinID == nil else { return }
    guard isApplicationActive() else { return }
    if let next = ordered.first(where: { !$0.isOtherUser && !deferredDeviceJoinIDs.contains($0.id) }) {
      pendingDeviceJoin = next
    }
  }

  public func deferDeviceJoin(_ request: PendingDeviceJoin) {
    deferredDeviceJoinIDs.insert(request.id)
    if queuedDeviceJoinID == request.id {
      queuedDeviceJoinID = nil
    }
    setDeviceJoinInProgress(false, for: request.id)
    if pendingDeviceJoin?.id == request.id {
      pendingDeviceJoin = nil
    }
  }

  public func completeDeviceJoin(_ request: PendingDeviceJoin) {
    pendingDeviceJoins.removeAll { $0.id == request.id }
    // A request handled by another device stays live; keep it from auto-reopening until it leaves.
    deferredDeviceJoinIDs.insert(request.id)
    if queuedDeviceJoinID == request.id {
      queuedDeviceJoinID = nil
    }
    setDeviceJoinInProgress(false, for: request.id)
    if pendingDeviceJoin?.id == request.id {
      pendingDeviceJoin = nil
    }
  }

  public func openDeviceJoin(id: String) {
    deferredDeviceJoinIDs.remove(id)
    if pendingDeviceJoin?.id == id {
      return
    }
    if let current = pendingDeviceJoin, inProgressDeviceJoinID == current.id {
      queuedDeviceJoinID = id
      return
    }
    if let match = pendingDeviceJoins.first(where: { $0.id == id }) {
      if queuedDeviceJoinID == id { queuedDeviceJoinID = nil }
      pendingDeviceJoin = match
      return
    }
    Task { [weak self] in
      guard let self else { return }
      await self.refreshDeviceJoins()
      self.deferredDeviceJoinIDs.remove(id)
      if self.pendingDeviceJoin?.id == id {
        return
      }
      if let current = self.pendingDeviceJoin, self.inProgressDeviceJoinID == current.id {
        self.queuedDeviceJoinID = id
        return
      }
      if let match = self.pendingDeviceJoins.first(where: { $0.id == id }) {
        if self.queuedDeviceJoinID == id { self.queuedDeviceJoinID = nil }
        self.pendingDeviceJoin = match
      }
    }
  }

  public func openQueuedDeviceJoinIfNeeded() {
    guard pendingDeviceJoin == nil, let queued = queuedDeviceJoinID else { return }
    queuedDeviceJoinID = nil
    openDeviceJoin(id: queued)
  }

  private static func orderedDeviceJoins(_ requests: [PendingDeviceJoin]) -> [PendingDeviceJoin] {
    requests.enumerated().sorted { lhs, rhs in
      switch (lhs.element.expiresAt, rhs.element.expiresAt) {
      case let (a?, b?) where a != b:
        return a < b
      case (_?, nil):
        return true
      case (nil, _?):
        return false
      default:
        return lhs.offset < rhs.offset
      }
    }.map(\.element)
  }

  /// Closes what the previous backend opened: its session and chat, its organization or machine
  /// pick, and any filter, whose facets may name what only that backend has.
  func leaveBackend() {
    selectedSessionID = nil
    selectedChatID = nil
    savedViewID = nil
    viewDisplayEdits = [:]
    viewOrderEdit = nil
    foldedFamilies = []
    showOwnFilter(view.filter)
  }

  func adopt(_ p: AccountPreferences) {
    isAdopting = true
    defer { isAdopting = false }
    theme = p.theme
    opensOnReviewPage = p.opensOnReviewPage
    layout = p.layout
    pinnedActions = p.pinnedActions
    notifyAllOrganizations = p.isNotifyAllOrgs
    // A value this build cannot read leaves this Mac's choice, and stays stored.
    if let g = p.grouping { grouping = g }
    if let s = p.subSessions { subSessions = s }
  }

  /// Whether a session needing the person should notify, given the organization setting.
  public func notifies(about s: Session) -> Bool {
    guard notifyWhenNeeded else { return false }
    guard !notifyAllOrganizations, let org = quick.organization else { return true }
    return s.organizationID == org
  }

  /// Saves a change with the account when the backend keeps preferences; a backend that cannot,
  /// such as this Mac's bossd, leaves it on this Mac.
  func push(_ patch: PreferencesPatch, if changed: Bool = true) {
    guard changed, !isAdopting else { return }
    let backend = router.current
    displayWrites.enqueue { [self] in
      do {
        try await backend.updateAccountPreferences(patch)
      } catch let e as BackendError where e.kind == .unsupported {
      } catch {
        banner = Banner(text: "Your preference could not be saved to your account. Try again.", isError: true)
      }
    }
  }

  func applyTheme() { Platform.apply(theme) }

  public func setPin(_ action: SessionAction, _ on: Bool) {
    pinnedActions = SessionAction.toggle(pinnedActions, action, on: on)
    push(PreferencesPatch(pinnedActions: pinnedActions))
  }

  /// Whether `action` does anything for `s` here, with `chat` on screen.
  public func applies(_ action: SessionAction, to s: Session, chat: Chat?) -> Bool {
    action == .stopchat ? chat.map(canStop) ?? false : applies(action, to: s)
  }

  /// Whether `chat` has an agent to stop: one between replies can still be at work in the background.
  public func canStop(_ chat: Chat) -> Bool { capabilities.contains(.stopChats) && chat.status.isRunning }

  /// Whether `action` does anything for `s` here, with no chat on screen.
  public func applies(_ action: SessionAction, to s: Session) -> Bool {
    switch action {
    case .details:
      return true
    case .stopchat:
      return false
    case .github, .copy:
      return s.prLink != nil
    case .linear:
      return s.trackerLink != nil
    case .rename, .orchestrator, .archive, .labels, .resume:
      return capabilities.contains(.sessionActions)
    case .pauserepair:
      return capabilities.contains(.sessionActions) && s.archivedAt == nil
    case .move:
      return capabilities.contains([.sessionActions, .machineContent, .multipleMachines]) && s.archivedAt == nil
        && machines.contains { $0.id != s.daemonID }
    case .merge:
      return capabilities.contains(.sessionActions) && (s.need == .merge || s.need == .review) && s.prNumber != nil
    case .snooze:
      return capabilities.contains(.sessionActions) && capabilities.contains(.snooze)
    case .proof:
      return showsReviewPages && s.reviewPageApplies
    case .chat, .terminal, .chattrash, .history:
      return capabilities.contains(.machineContent)
    case .serve:
      return capabilities.contains(.machineContent)
        && (s.hasServeCommand || s.isServeRunning || !s.safeServiceLinks.isEmpty || !s.serveError.isEmpty)
    case .sendback:
      return capabilities.contains(.machineContent) && (s.need == .merge || s.need == .review) && s.prNumber != nil
        && sendingBack[s.id] == nil
    }
  }

  /// Whether a row's ask action can run against this backend.
  public func canPerform(_ action: AskAction, on s: Session) -> Bool {
    switch action {
    case .merge: return applies(.merge, to: s)
    case .sendToRepair: return capabilities.contains(.machineContent) && s.prNumber != nil && sendingBack[s.id] == nil
    case .resolve: return capabilities.contains(.machineContent) && s.prNumber != nil && !resolving.contains(s.id)
    case .markReady: return capabilities.contains(.machineContent) && s.prNumber != nil && !markingReady.contains(s.id)
    case .resume: return applies(.resume, to: s)
    case .openChecks, .github: return s.page(for: action) != nil
    case .answer, .reply, .openChat, .openProof, .open: return true
    }
  }

  /// Runs a row's ask action; the GitHub pages are opened by the view.
  public func perform(_ action: AskAction, on s: Session) {
    switch action {
    case .answer, .reply, .openChat: open(sessionID: s.id, tab: .chats, chatID: s.attention.targetChatID)
    case .openProof: open(sessionID: s.id, tab: .proof)
    // What is wrong is known already, so nothing is asked, as on the web.
    case .sendToRepair: sendBack(s, note: "")
    case .resolve: resolveConflict(s)
    case .markReady: markReady(s)
    case .resume: askResume(s)
    case .merge: askMerge(s)
    case .open: open(sessionID: s.id)
    case .openChecks, .github: break
    }
  }

  public func perform(_ action: SessionAction, on s: Session, chat: Chat? = nil) {
    switch action {
    case .stopchat: if let chat { askStopChat(s, chat) }
    case .proof: detailTab = .proof
    case .chat: detailTab = .chats
    case .terminal: detailTab = .terminal
    case .details: toggleDetails()
    case .serve: servicesSessionID = s.id
    case .sendback: sendBackSession = s
    case .merge: askMerge(s)
    case .resume: askResume(s)
    case .pauserepair:
      if s.isRepairPaused {
        change("Automatic repair resumed") { try await $0.resumeSession(id: s.id) }
      } else {
        change("Automatic repair paused") { try await $0.pauseSession(id: s.id) }
      }
    case .github: if let url = s.prLink { openExternal(url) }
    case .linear: if let url = s.trackerLink { openExternal(url) }
    case .copy: if let url = s.prLink { copy(url.absoluteString) }
    case .labels: labelPickerSessionID = s.id
    case .orchestrator: setOrchestrator(s, !s.isOrchestrator)
    case .rename:
      selectedSessionID = s.id
      renamingSessionID = s.id
    case .move: movingSession = s
    case .history: historySession = s
    case .chattrash: chatTrashSession = s
    case .snooze: snooze(s)
    case .archive: askArchive(s)
    }
  }

  /// Opens `s`'s review page in the browser, through the view link minted for this viewer that the
  /// review page itself shows, as the web's round link opens it in a new tab. A page this app has
  /// no key for opens in the web app's review view, which asks the session's machine for the key.
  public func openReviewPage(_ s: Session) async {
    do {
      guard let url = try await router.current.proofViewURL(s) else {
        banner = Banner(text: "There is no review page for this head yet.", isError: true)
        return
      }
      openExternal(url)
    } catch is ProofKeyMissing {
      openExternal(webReviewURL(s))
    } catch is SealedAttachCustodyError {
      openExternal(webReviewURL(s))
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
    }
  }

  /// `path` on the web app this app's account signs in to.
  public func webURL(_ path: String) -> URL {
    (account?.environment?.webURL ?? CloudEnvironment.production.webURL).appendingPathComponent(path)
  }

  /// `s`'s review view in the web app.
  public func webReviewURL(_ s: Session) -> URL { webURL("sessions/\(s.id)/proof") }

  /// How the app opens a link outside itself: in the default browser.
  @ObservationIgnored public var openExternal: @MainActor (URL) -> Void = { Platform.open($0) }

  /// How the app copies words: onto the general pasteboard.
  @ObservationIgnored public var copy: @MainActor (String) -> Void = { Platform.copy($0) }

  /// The review page's replies pane is beside the view, so Details opens over it (the web's
  /// useDetailsPanel) rather than beside it.
  public var isDetailsOverReview: Bool {
    showsReviewPages && detailTab == .proof && openSessionHasProofPage
  }

  public var isDetailsShown: Bool { isDetailsOverReview ? isDetailsOverReviewShown : isInspectorShown }

  public func toggleDetails() {
    if isDetailsOverReview { isDetailsOverReviewShown.toggle() } else { isInspectorShown.toggle() }
  }

  /// Where the open session is, as the web's address would name it.
  public var sessionPlace: SessionPlace {
    if let onePanePage { return onePanePage }
    switch detailTab {
    case .proof: return .proof
    case .terminal: return .terminal(chatID: selectedChatID)
    case .chats: return selectedChatID.map { .chat($0) } ?? .chats
    }
  }

  /// What a one-pane window shows of the open session `s`, whose chats are `chats`.
  public func onePaneScreen(_ s: Session, chats: [Chat]) -> OnePaneScreen {
    var place = sessionPlace
    if coordinatorSessionID == s.id, place == .chats, let chat = ChatList(chats: chats).coordinatorChat {
      place = .chat(chat.id)
    }
    return OnePaneScreen(place, proofApplies: applies(.proof, to: s), chats: chats)
  }

  /// Goes to a place in the open session, or back to the sessions for nil, as a one-pane window's
  /// back arrow and round buttons do.
  public func go(_ place: SessionPlace?) {
    switch place {
    case nil: selectedSessionID = nil
    case .details, .chatList: onePanePage = place
    case .proof: detailTab = .proof
    case .chats: (detailTab, selectedChatID) = (.chats, nil)
    case .chat(let id): (detailTab, selectedChatID) = (.chats, id)
    case .terminal(let id): (detailTab, selectedChatID) = (.terminal, id)
    }
  }

  /// Opens the session working on a PR, as a click on its row would, and says whether there was one.
  public func openPullRequest(_ pr: PullRequestRef, in sessions: [Session]) -> Bool {
    guard let s = pr.session(in: SessionGrouping.listed(sessions)) else { return false }
    sidebarSelection = .view(.all)
    selectedSessionID = s.id
    return true
  }

  /// A tab or chat a caller opened a session on, which the opening defaults leave alone.
  struct NamedOpening: Equatable {
    var sessionID: String
    var tab: DetailTab?
    var chatID: String?
  }
  var namedOpening: NamedOpening?
  /// The session of the pull request the shown chat was opened for, which it shows first. As the web's
  /// `?pr=`, it lasts until the session, tab or chat is next chosen.
  public private(set) var openedPullRequestID: String?

  /// The chat a session's views show: the one picked, else the coordinator where the sidebar
  /// opened it, else the list's own default.
  public func shownChat(in list: ChatList, of sessionID: String) -> Chat? {
    list.chats.first { $0.id == selectedChatID }
      ?? (coordinatorSessionID == sessionID ? list.coordinatorChat : nil)
      ?? list.defaultChat
  }

  /// Opens a session found by ⌘K, leaving Trash if it is up.
  public func openFound(_ s: Session) {
    isTrashShown = false
    coordinatorSessionID = nil
    open(sessionID: s.id)
  }

  /// Opens an orchestrator on its coordinator chat.
  public func openCoordinator(of s: Session) {
    isTrashShown = false
    isSidebarPopoverShown = false
    coordinatorSessionID = s.id
    selectedChatID = nil
    open(sessionID: s.id, tab: .chats)
  }

  /// Opens a session on `tab` and `chat` where the caller names them; what it leaves out opens
  /// where the session opens by default, once its row is known.
  public func open(sessionID: String, tab: DetailTab? = nil, chatID: String? = nil) {
    namedOpening = NamedOpening(sessionID: sessionID, tab: tab, chatID: chatID)
    selectedSessionID = sessionID
    if let tab { detailTab = tab }
    if let chatID { selectedChatID = chatID }
  }

  /// Opens a session from its row or card: on the chat that asks something, if one does, else one
  /// whose pull request a chat of another session builds on that chat, which has the work.
  public func openRow(_ s: Session) {
    @SharedReader(.sessions) var list
    let isAsking = s.need == .answer && !s.attention.targetChatID.isEmpty
    guard !isAsking, let builder = list.sessions.builder(of: s) else { return selectedSessionID = s.id }
    openBuilder(builder, of: s)
  }

  public func openBuilder(_ builder: PRBuilder, of s: Session) {
    open(sessionID: builder.sessionID, tab: .chats, chatID: builder.chatID)
    // After, as choosing the chat forgets the last one.
    openedPullRequestID = s.id
  }

  /// Opens a session on the chat that asks something, for a notification about it. The list here is
  /// older than the notification, so when that names no chat the list is read again to find it.
  public func openQuestion(in sessionID: String, chatID: String) {
    guard chatID.isEmpty else { return open(sessionID: sessionID, tab: .chats, chatID: chatID) }
    selectedChatID = nil
    open(sessionID: sessionID, tab: .chats)
    Task {
      @SharedReader(.sessions) var list
      try? await $list.load()
      // The person may have gone elsewhere, or picked a chat, in the meantime.
      guard selectedSessionID == sessionID, detailTab == .chats, selectedChatID == nil else { return }
      let asked = list.sessions.first { $0.id == sessionID }?.attention.targetChatID ?? ""
      if !asked.isEmpty { selectedChatID = asked }
    }
  }

  /// Where a newly selected session opens (the web's sessionOpenTarget): a session asking a
  /// question on the chat that asked it, and on its review page per the setting, except for what
  /// `open` named.
  public func sessionSelected(_ s: Session?) {
    // Back on the list, the keys carry on from the session that was open.
    if let id = selectedSessionID { highlightedSessionID = id }
    placedSessionID = selectedSessionID
    let named = namedOpening?.sessionID == selectedSessionID ? namedOpening : nil
    namedOpening = nil
    isDetailsOverReviewShown = false
    onePanePage = nil
    if coordinatorSessionID != selectedSessionID { coordinatorSessionID = nil }
    if coordinatorSessionID != nil {
      selectedChatID = nil
    } else if named?.chatID == nil {
      selectedChatID = s?.need == .answer && s?.attention.targetChatID.isEmpty == false ? s?.attention.targetChatID : nil
    }
    if named?.tab == nil { detailTab = openingTab(for: s) }
  }

  /// The tab a session opens on: its review page where that applies, unless this Mac opens
  /// sessions on their chats.
  public func openingTab(for s: Session?) -> DetailTab {
    guard opensOnReviewPage, showsReviewPages, let s, s.opensOnReviewPage else { return .chats }
    return .proof
  }

  public var capabilities: BackendCapabilities { router.current.capabilities }

  public var showsReviewPages: Bool { capabilities.isSuperset(of: [.machineContent, .proofLinks]) }

  // MARK: Display

  private func openViewDisplay(_ saved: some Sequence<SavedView>) -> ViewDisplayOptions? {
    guard let id = savedViewID else { return nil }
    return viewDisplayEdits[id] ?? saved.first { $0.id == id }?.display
  }

  /// How the list groups: the open saved view's own, else the person's.
  public func shownGrouping(_ saved: some Sequence<SavedView>) -> ListGrouping { openViewDisplay(saved)?.grouping ?? grouping }

  public func shownSubSessions(_ saved: some Sequence<SavedView>) -> SubSessions { openViewDisplay(saved)?.subSessions ?? subSessions }

  /// Display options' grouping or sub-sessions: saved to the open saved view, which then keeps
  /// both, else to the person's own, as on the web.
  public func choose(_ change: ViewDisplayOptions, saved: some Sequence<SavedView>) {
    guard let id = savedViewID, let view = saved.first(where: { $0.id == id }) else {
      if let g = change.grouping { grouping = g }
      if let s = change.subSessions { subSessions = s }
      return
    }
    let fallback = ViewDisplayOptions(grouping: grouping, subSessions: subSessions)
    let edit = (viewDisplayEdits[id] ?? view.display ?? ViewDisplayOptions()).applying(change, fallback: fallback)
    viewDisplayEdits[id] = edit
    let backend = router.current
    displayWrites.enqueue { [self] in
      @SharedReader(.savedViews) var stored
      do {
        _ = try await backend.updateSavedViewDisplay(id: id, change: change, fallback: fallback)
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
      try? await $stored.load()
      // A later choice still on its way keeps the list as chosen.
      if viewDisplayEdits[id] == edit { viewDisplayEdits[id] = nil }
    }
  }

  // MARK: View tabs

  /// The views' tabs in the order they show, as the person put them.
  public func viewTabs(_ saved: SavedViews) -> [SidebarItem] {
    (viewOrderEdit.map { SavedViews(saved.views, tabs: $0) } ?? saved).tabTargets.compactMap { target in
      BuiltinView(target: target).map(SidebarItem.view) ?? SavedView.id(fromTarget: target).map(SidebarItem.saved)
    }
  }

  /// Puts every view's tab in this order, here at once and then on every device. An order that
  /// cannot be saved goes back, with the reason.
  public func reorderViewTabs(_ targets: [String]) {
    viewOrderEdit = targets
    let backend = router.current
    displayWrites.enqueue { [self] in
      @SharedReader(.savedViews) var stored
      do {
        try await backend.reorderViewTabs(targets)
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
      try? await $stored.load()
      // A later drag still on its way keeps the tabs as dragged.
      if viewOrderEdit == targets { viewOrderEdit = nil }
    }
  }

  /// Moves a view's tab one place, for the keyboard and VoiceOver; false at the row's end.
  @discardableResult public func moveViewTab(_ target: String, by step: Int, saved: SavedViews) -> Bool {
    var targets = viewTabs(saved).compactMap(\.viewTarget)
    guard let from = targets.firstIndex(of: target), targets.indices.contains(from + step) else { return false }
    targets.swapAt(from, from + step)
    reorderViewTabs(targets)
    return true
  }

  // MARK: Parent rows

  public func isFamilyOpen(_ key: String) -> Bool { !foldedFamilies.contains(key) }

  /// Folds or unfolds a parent. Folding a row away under the highlight leaves it on the parent.
  public func setFamily(_ item: FamilyItem, open: Bool) {
    if open {
      foldedFamilies.remove(item.family.key)
    } else {
      foldedFamilies.insert(item.family.key)
      if item.rows.contains(where: { $0.session.id == highlightedSessionID && !$0.session.needsPerson }) {
        highlightedSessionID = item.rowID
      }
    }
  }

  private func highlightedParent(in items: [ListItem]) -> FamilyItem? {
    for case .family(let item) in items where item.canFold && item.rowID == highlightedSessionID { return item }
    return nil
  }

  /// ← folds and → unfolds the highlighted parent; false when the highlight is not on a parent
  /// that can, leaving the key to what it does otherwise.
  public func foldHighlighted(open: Bool, in items: [ListItem]) -> Bool {
    guard let item = highlightedParent(in: items), isFamilyOpen(item.family.key) != open else { return false }
    setFamily(item, open: open)
    return true
  }

  /// Enter on a parent with no session of its own opens or folds it, as there is nothing else to
  /// open.
  public func toggleHighlightedParentName(in items: [ListItem]) -> Bool {
    guard let item = highlightedParent(in: items), item.header == nil else { return false }
    setFamily(item, open: !isFamilyOpen(item.family.key))
    return true
  }

  // MARK: Filtering

  /// Shows a view's own filter, unedited.
  private func showOwnFilter(_ own: FacetFilter) {
    viewFilter = own
    filter = own
    showsSavedFilter = false
  }

  /// The filter differs from the open view's own (the web's `dirty`).
  public var isFilterEdited: Bool { filter != viewFilter }

  /// Something beyond the view's own filter narrows the list, or any filter or Find does (the
  /// web's `filtersActive`): the board folds emptied columns away and the foot counts what is hidden.
  public var isFiltered: Bool {
    isFilterEdited || !filter.isEmpty || !search.trimmingCharacters(in: .whitespaces).isEmpty
  }

  /// The filter bar shows while there are chips or a view is being named; a saved view's own chips
  /// only once edited or the Filter menu was opened on it.
  public var isFilterBarShown: Bool {
    (!filter.isEmpty || isNamingView) && (savedViewID == nil || isFilterEdited || isNamingView || showsSavedFilter)
  }

  /// The bar's Clear (Reset on a saved view) and Save, while the filter is edited and no view is
  /// being named; nil hides them.
  public var filterResetLabel: String? {
    guard isFilterEdited, !isNamingView else { return nil }
    return savedViewID == nil ? "Clear" : "Reset"
  }

  /// Back to the view's own filter, emptying Find if it is open.
  public func resetFilter() {
    filter = viewFilter
    search = ""
  }

  /// The foot's Clear filters: All sessions with nothing filtered, Find closed.
  public func clearFilters() {
    isNamingView = false
    view = .all
    search = ""
    isFindShown = false
  }

  /// The sessions the list shows for the view, quick filters, filter and search, before grouping.
  public func visible(_ sessions: [Session], repositories: [Repository]) -> [Session] {
    var out = SessionGrouping.listed(sessions).filter(filter.matches)
    let q = search.trimmingCharacters(in: .whitespaces).lowercased()
    if !q.isEmpty { out = out.filter { $0.matchesFind(q) } }
    return out
  }

  /// Names for the facet values that are ids: repositories, organizations and machines.
  public func facetNames(repositories: [Repository], machines: [Machine], organizations: [Organization]) -> [String: String] {
    var n: [String: String] = [:]
    for r in repositories { n[r.id] = r.displayName }
    for m in machines { n[m.id] = m.hostname }
    for o in organizations { n[o.id] = o.name }
    return n
  }

  public func title(repositories: [Repository], machines: [Machine], organizations: [Organization]) -> String {
    if let name = savedViewName, quick.isEmpty { return name }
    return quick.isEmpty ? view.label : quickName(names: facetNames(repositories: repositories, machines: machines, organizations: organizations))
  }

  /// "Acme · studio · web": the picks' names, organization first.
  public func quickName(_ q: QuickSelection? = nil, names: [String: String]) -> String {
    let q = q ?? quick
    return [q.organization, q.machine, q.repository].compactMap { $0.map { names[$0] ?? $0 } }.joined(separator: " · ")
  }

  // MARK: Sidebar

  /// The favorite target for what the list shows now; nil on plain All sessions.
  public var currentTarget: String? {
    if let id = savedViewID, quick.isEmpty { return "view:\(id)" }
    return quick.isEmpty ? (view == .all ? nil : view.target) : quick.target
  }

  /// The view whose tab is lit, or nil while picks or a favorite show.
  public var currentViewTab: String? { quick.isEmpty ? savedViewID.map { "view:\($0)" } ?? view.target : nil }

  /// Goes to a sidebar item, closing the open session, as following a sidebar link does on the web.
  /// Code that opens a session itself sets `sidebarSelection` and then the session.
  public func show(_ item: SidebarItem) {
    selectedSessionID = nil
    sidebarSelection = item
  }

  public var sidebarSelection: SidebarItem? {
    get {
      if isTrashShown { return .trash }
      if let id = savedViewID, quick.isEmpty { return .saved(id) }
      return quick.isEmpty ? .view(view) : currentTarget.map(SidebarItem.favorite)
    }
    set {
      isTrashShown = newValue == .trash
      switch newValue {
      case .view(let v):
        view = v
      case .saved(let id):
        savedViewID = id
      case .favorite(let t):
        open(target: t)
      case .trash, nil:
        break
      }
    }
  }

  /// Opens a saved view: All sessions through its filter.
  public func open(_ saved: SavedView) {
    view = .all
    savedViewID = saved.id
    savedViewName = saved.name
    showOwnFilter(saved.filter)
  }

  public func open(target: String) {
    if let v = BuiltinView(target: target) {
      view = v
    } else if let q = QuickSelection(target: target) {
      quick = q
    }
  }

  /// Closes the open session onto the list of its repository's sessions alone, as the web's
  /// breadcrumb reference leads there.
  public func showRepository(of s: Session) {
    selectedSessionID = nil
    quick = QuickSelection(repository: Repository.key(originURL: s.repoOriginURL))
  }

  public enum QuickKey: Sendable { case organization, machine, repository }

  /// Picks or clears one quick filter. A pick that would leave nothing to show drops the other
  /// picks, narrowest first: repository, then machine, then organization.
  public func toggleQuick(_ key: QuickKey, _ value: String, sessions: [Session]) {
    var q = quick
    switch key {
    case .organization: q.organization = q.organization == value ? nil : value
    case .machine: q.machine = q.machine == value ? nil : value
    case .repository: q.repository = q.repository == value ? nil : value
    }
    let listed = SessionGrouping.listed(sessions)
    for drop in [QuickKey.repository, .machine, .organization] where drop != key {
      if listed.contains(where: q.matches) { break }
      switch drop {
      case .organization: q.organization = nil
      case .machine: q.machine = nil
      case .repository: q.repository = nil
      }
    }
    quick = q
  }

  /// How many sessions a quick row would show alongside the other picks.
  public func quickCount(_ key: QuickKey, _ value: String, sessions: [Session]) -> Int {
    var q = quick
    switch key {
    case .organization: q.organization = value
    case .machine: q.machine = value
    case .repository: q.repository = value
    }
    return SessionGrouping.listed(sessions).filter(q.matches).count
  }

  /// Stars or unstars what the list shows now, returning once the backend has stored it.
  public func toggleFavorite(isFavorite: Bool) async {
    guard let target = currentTarget else { return }
    do {
      if isFavorite { try await router.current.removeFavorite(target) } else { try await router.current.setFavorite(target) }
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
    }
  }

  // MARK: Actions

  public func run(_ success: String? = nil, _ body: @escaping @Sendable (any BossBackend) async throws -> Void) {
    let backend = router.current
    Task {
      do {
        try await body(backend)
        if let success { banner = Banner(text: success, isError: false) }
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    }
  }

  /// `run`, for a change the sessions list shows.
  func change(_ success: String? = nil, _ body: @escaping @Sendable (any BossBackend) async throws -> Void) {
    run(success) { [weak self] in
      try await body($0)
      await self?.refreshSessions()
    }
  }

  /// Reads the list again now, so a change made here shows at once and not at the next poll.
  func refreshSessions() async { try? await SharedReader(.sessions).load() }

  /// Renames the session, with Undo to its old title while the banner shows.
  public func rename(_ s: Session, to title: String) {
    let t = title.trimmingCharacters(in: .whitespaces)
    guard !t.isEmpty, t != s.title else { return }
    change { [weak self] in
      try await $0.renameSession(id: s.id, title: t)
      await self?.sayRenamed(from: s, to: t)
    }
  }

  private func sayRenamed(from old: Session, to new: String) {
    var said = Banner(text: "Session renamed", isError: false)
    let (id, title) = (old.id, old.title)
    if !title.isEmpty {
      said.undo = { [weak self] in self?.change { try await $0.renameSession(id: id, title: title) } }
      said.undoName = "Rename"
      said.redo = { [weak self] in self?.rename(old, to: new) }
    }
    banner = said
  }

  public func setOrchestrator(_ s: Session, _ on: Bool) {
    change { try await $0.setOrchestrator(id: s.id, on: on) }
  }

  /// Escape on a confirmation whose cancel button holds Return: closes it, doing nothing else.
  /// False for any other confirmation, whose own cancel button takes Escape.
  public func keepOnEscape() -> Bool {
    guard confirm?.isCancelDefault == true else { return false }
    confirm = nil
    return true
  }

  public func askMerge(_ s: Session) {
    confirm = Confirmation(
      title: s.prNumber.map { "Merge PR #\($0)?" } ?? "Merge?",
      message: "This merges the pull request for this session.", actionTitle: "Merge", isDestructive: false
    ) { [weak self] in
      self?.merge(MergeRequest(s))
    }
  }

  public func askArchive(_ s: Session) {
    confirm = Confirmation(
      title: "Archive “\(s.title)”?", message: "The branch stays, and the session’s copy of the files is removed.",
      actionTitle: "Archive", isDestructive: true
    ) { [weak self] in await self?.archive(s, discardFiles: false) }
  }

  /// Archives, asking once more when the daemon refuses because files would be deleted.
  func archive(_ s: Session, discardFiles: Bool, isAnnounced: Bool = true) async {
    let backend = router.current
    let wasSelected = selectedSessionID == s.id
    if wasSelected { selectedSessionID = nil }
    do {
      let isDone = try await backend.archiveSession(id: s.id, discardFiles: discardFiles)
      if !isDone {
        banner = Banner(text: "“\(s.title)” archives once its agents finish", isError: false)
      } else if isAnnounced {
        banner = Banner(text: "Archived", isError: false)
      }
      await refreshSessions()
    } catch let e as BackendError where e.kind == .losesFiles {
      if wasSelected, selectedSessionID == nil { selectedSessionID = s.id }
      confirm = Confirmation(
        title: "Delete files with this session?", message: e.message, actionTitle: "Archive anyway",
        isDestructive: true, cancelTitle: "Keep session", isCancelDefault: true
      ) { [weak self] in await self?.archive(s, discardFiles: true) }
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
    }
  }

  public func askResume(_ s: Session) {
    confirm = Confirmation(
      title: "Resume the run on “\(s.title)”?", message: "This restarts the run for this session.",
      actionTitle: "Resume", isDestructive: false
    ) { [weak self] in self?.resume(s) }
  }

  /// Restarts the session's run, once the person has said to.
  public func resume(_ s: Session) {
    change("Resumed") { [weak self] in
      try await $0.resumeSessionRun(id: s.id)
      await self?.finishInCatchUp(s.id, .resumed)
    }
  }

  private func finishInCatchUp(_ id: String, _ outcome: CatchUp.Outcome) { catchUp?.finish(id, outcome) }

  /// "Not now": until it changes, or with a preset at most for its term.
  public func snooze(_ s: Session, for preset: SnoozePreset? = nil) {
    let backend = router.current
    let term = preset?.term(now: Date()) ?? SnoozeTerm()
    catchUp?.putAside(s.id)
    Task {
      do {
        // What the server stored, which an older one may not have limited as asked.
        let stored = try await backend.snoozeSession(id: s.id, term: term)
        var said = Banner(text: "Snoozed \(stored.returnWords(now: Date()))", isError: false) { [weak self] in
          self?.change { try await $0.unsnoozeSession(id: s.id) }
          self?.catchUp?.undoPutAside(s.id)
        }
        said.undoName = "Not Now"
        said.redo = { [weak self] in self?.snooze(s, for: preset) }
        banner = said
        await refreshSessions()
      } catch {
        catchUp?.undoPutAside(s.id)
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    }
  }

  /// The foot's Show them: brings every snoozed session back at once, and says so if any stays.
  public func unsnooze(_ sessions: [Session]) async {
    let backend = router.current
    let failed = await withTaskGroup(of: Bool.self) { group in
      for s in sessions {
        group.addTask { (try? await backend.unsnoozeSession(id: s.id)) == nil }
      }
      var failed = false
      for await f in group { failed = failed || f }
      return failed
    }
    await refreshSessions()
    if failed { banner = Banner(text: "Could not bring every snoozed session back", isError: true) }
  }

  /// The sessions an agent was just put on the conflict of.
  public private(set) var resolving: Set<String> = []
  /// The sessions whose draft was just marked ready.
  public private(set) var markingReady: Set<String> = []
  /// How long Resolve stays off once its agent has started, and Mark ready once the draft is ready.
  @ObservationIgnored public var resolveHold: Duration = .seconds(30)

  /// The sessions whose send-back is held for Undo or on its way, each with that send's banner. A
  /// second one would post a second comment, and only its own banner could call it off.
  public private(set) var sendingBack: [String: UUID] = [:]
  /// How long a send-back waits for Undo; the web holds it about five seconds.
  @ObservationIgnored public var sendBackHold: Duration = .seconds(5)

  /// What a send-back without the person's own words asks of the agent; the daemon refuses an empty
  /// note (sendBackNote in the web's sendBackWithUndo.ts).
  static func sendBackNote(_ pr: Int?) -> String {
    "Sent back from review: address what verify flagged on \(pr.map { "#\($0)" } ?? "the pull request"), push, and rerun the gates."
  }

  /// Sends the session back to repair after `sendBackHold`, so Undo can stop it.
  public func sendBack(_ s: Session, note: String) {
    guard sendingBack[s.id] == nil else { return }
    let backend = router.current
    let hold = sendBackHold
    var sent = Banner(
      text: "An agent is fixing \(s.prNumber.map { "#\($0)" } ?? "the pull request")", isError: false)
    let sentID = sent.id
    let isBlank = note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    sendingBack[s.id] = sentID
    let task = Task {
      try await Task.sleep(for: hold)
      // A banner held back can show after this, when there is nothing left to undo.
      if banner?.id == sentID { banner?.undo = nil }
      try await backend.sendBack(s, note: isBlank ? Self.sendBackNote(s.prNumber) : note)
      // A draft the person did not send is kept.
      if !isBlank { self[draft: .sendBack(s.id)] = "" }
    }
    sent.undo = { [weak self] in
      task.cancel()
      // Freed here rather than when the task ends, so Redo can send again at once.
      self?.endSendBack(s.id, sentID)
      self?.catchUp?.undo(s.id)
    }
    sent.undoName = "Send Back"
    sent.redo = { [weak self] in self?.sendBack(s, note: note) }
    banner = sent
    catchUp?.finish(s.id, .sentBack)
    Task {
      do { try await task.value } catch is CancellationError {} catch {
        catchUp?.undo(s.id)
        banner = Banner(text: error.localizedDescription, isError: true)
      }
      endSendBack(s.id, sentID)
    }
  }

  /// Lets `sessionID` be sent back again, unless a newer send holds it by now.
  private func endSendBack(_ sessionID: String, _ sentID: UUID) {
    if sendingBack[sessionID] == sentID { sendingBack[sessionID] = nil }
  }

  /// Starts a chat that runs `/boss-repair`, which resolves the PR's conflict and pushes, and stays
  /// where the person is.
  public func resolveConflict(_ s: Session) {
    guard capabilities.contains(.machineContent), let pr = s.prNumber, resolving.insert(s.id).inserted else { return }
    let backend = router.current
    catchUp?.finish(s.id, .resolving)
    Task {
      do {
        let id = try await backend.newChat(sessionID: s.id, title: "resolve conflict", firstMessage: "/boss-repair")
        var started = Banner(text: "Resolving the conflict on #\(pr) · Working in a new chat", isError: false)
        started.link = Banner.Link("Open chat") { [weak self] in self?.open(sessionID: s.id, tab: .chats, chatID: id) }
        banner = started
        await refreshSessions()
        // The row asks until its machine sees the agent at work, and a second press would start a second one.
        try? await Task.sleep(for: resolveHold)
      } catch {
        catchUp?.undo(s.id)
        banner = Banner(text: error.localizedDescription, isError: true)
      }
      resolving.remove(s.id)
    }
  }

  /// Takes the session's draft out of draft, so its review starts.
  public func markReady(_ s: Session) {
    guard capabilities.contains(.machineContent), let pr = s.prNumber, markingReady.insert(s.id).inserted else { return }
    let backend = router.current
    catchUp?.finish(s.id, .markedReady)
    Task {
      do {
        try await backend.markPullRequestReady(sessionID: s.id)
        banner = Banner(text: "#\(pr) is ready for review", isError: false)
        await refreshSessions()
        // The row asks until its machine reads the change.
        try? await Task.sleep(for: resolveHold)
      } catch {
        catchUp?.undo(s.id)
        banner = Banner(text: error.localizedDescription, isError: true)
      }
      markingReady.remove(s.id)
    }
  }

  /// Starts a `verify` chat that runs `/boss-verify` on the session's PR.
  public func verifyAgain(_ s: Session) {
    guard capabilities.contains(.machineContent), let pr = s.prNumber else { return }
    let backend = router.current
    Task {
      do {
        let id = try await backend.newChat(sessionID: s.id, title: "verify", firstMessage: "/boss-verify \(pr)")
        open(sessionID: s.id, tab: .chats, chatID: id)
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    }
  }

  public func merge(_ request: MergeRequest) {
    let backend = router.current
    let id = request.sessionID
    merges[id] = .merging
    Task {
      do {
        let outcome = try await backend.merge(request)
        merges[id] = outcome.isMerged ? .merged : nil
        banner = Banner(text: outcome.text, isError: !outcome.isMerged)
        if outcome.isMerged { Task { await leaveMerged(id) } }
        await refreshSessions()
      } catch {
        merges[id] = nil
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    }
  }

  /// Leaves the button on Merged long enough to be seen. Catch up moves on a little sooner.
  private func leaveMerged(_ id: String) async {
    try? await Task.sleep(for: mergedShown * 0.6)
    catchUp?.finish(id, .merged)
    try? await Task.sleep(for: mergedShown * 0.4)
    merges[id] = nil
  }

  /// Sends a message and says what happened to it, as the web's reply box does: a notice when the
  /// agent is not known to have it, an error when it failed. Returns false when the words should
  /// go back in the composer, which is only on a failure: an unconfirmed send may have gone in.
  @discardableResult
  public func send(_ text: String, session: Session, chatID: String, uploadIDs: [String] = []) async -> Bool {
    do {
      try await post(text, sessionID: session.id, chatID: chatID, uploadIDs: uploadIDs)
      return true
    } catch {
      sayNotSent(error)
      return false
    }
  }

  func sayNotSent(_ error: any Error) {
    banner = Banner(text: UndeliveredReason.text(error.localizedDescription), isError: true)
  }

  func say(_ outcome: SendOutcome) {
    if let notice = outcome.notice { banner = Banner(text: notice, isError: false) }
  }

  /// Records the review page's chat on `agent`, before its first message: recording is idempotent
  /// by id, so a chat another device started is kept. False when it could not, which the banner
  /// says.
  public func recordProofChat(_ s: Session, chatID: String, agent: AgentChoice = AgentChoice()) async -> Bool {
    do {
      try await router.current.recordChat(
        sessionID: s.id, chatID: chatID, title: ProofReply.chatTitle(headSHA: s.prProofHeadSHA, prNumber: s.prNumber),
        agent: agent)
      return true
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
      return false
    }
  }

  /// Answers the agent's question; false when it could not, which the banner says.
  @discardableResult
  public func submit(_ answer: QuestionAnswer, to q: ChatQuestion, session: Session, chatID: String) async -> Bool {
    do {
      try await router.current.answer(q, answer, sessionID: session.id, chatID: chatID)
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
      return false
    }
    self[draft: .answer(chatID: chatID, questionID: q.id)] = ""
    catchUp?.finish(session.id, .answered)
    Task { await refreshSessions() }
    return true
  }

  /// Answers a task, or with no words dismisses it; false when it could not, which the banner says.
  /// `chat` names the chat that asked, for an answer given from another one.
  @discardableResult
  public func closeTask(_ task: HumanTask, of session: Session, answer: String?, askedBy chat: String? = nil) async -> Bool {
    var answer = answer
    if let long = answer, !HumanTask.fits(long) {
      // The task stays, with the words in its box, until the agent is known to have them.
      if sentAnswers[task.id] != long {
        do {
          let outcome = try await post(long, sessionID: session.id, chatID: task.chatID)
          guard outcome == .delivered else { return false }
        } catch {
          sayNotSent(error)
          return false
        }
        sentAnswers[task.id] = long
      }
      answer = HumanTask.sentAsMessage
    }
    let isOurs: Bool
    do {
      isOurs = try await router.current.closeTask(task, sessionID: session.id, answer: answer)
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
      return false
    }
    sentAnswers[task.id] = nil
    self[draft: .task(task.id)] = ""
    catchUp?.finish(Need.id(session.id, task: task.id), !isOurs ? .settled : answer == nil ? .dismissed : .answered)
    if !isOurs, catchUp == nil {
      banner = Banner(text: "That was already answered or dismissed.", isError: false)
    } else if let chat {
      banner = Banner(text: answer == nil ? "Dismissed" : "Sent to \(chat)", isError: false)
    }
    Task { await refreshSessions() }
    return true
  }

  /// Gives a task the words of a chat's own reply. False when somebody had closed it already, so
  /// the words still have to go as a message; nil when it could not, which the banner says.
  public func answerTask(_ task: HumanTask, of session: Session, reply words: String) async -> Bool? {
    do {
      guard try await router.current.closeTask(task, sessionID: session.id, answer: words) else { return false }
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
      return nil
    }
    self[draft: .task(task.id)] = ""
    Task { await refreshSessions() }
    return true
  }

  /// Who tasks can be handed to in an organization: its members by name, and nobody
  /// where they cannot open each other's sessions.
  public func taskTakers(in organization: Organization?) async -> [OrganizationMember] {
    guard let organization, organization.isMemberSessionSharingEnabled else { return [] }
    let members = try? await router.current.members(organizationID: organization.id)
    return (members ?? []).filter { !$0.userID.isEmpty && !$0.isInvitePending }.sortedByName(\.displayName)
  }

  /// Hands a task to another member; false when it could not, which the banner says. Picking who
  /// it waits for already changes nothing.
  @discardableResult
  public func assignTask(_ task: HumanTask, of session: Session, to member: OrganizationMember) async -> Bool {
    guard member.userID != session.holderID(task) else { return true }
    do {
      try await router.current.assignTask(task, sessionID: session.id, to: member)
    } catch {
      banner = Banner(text: error.localizedDescription, isError: true)
      return false
    }
    catchUp?.finish(Need.id(session.id, task: task.id), .assigned)
    banner = Banner(text: "Assigned to \(member.displayName)", isError: false)
    Task { await refreshSessions() }
    return true
  }

  /// Starts Catch up with these needs, over the list.
  public func beginCatchUp(_ ids: [String]) {
    (selectedSessionID, isTrashShown) = (nil, false)
    catchUp = CatchUp(ids: ids)
    readRuleSuggestion()
  }

  /// Opens what a session asks over the list, to be answered there. One this device cannot read
  /// opens its chat instead.
  public func beginAnswer(_ s: Session) {
    let ids = s.needs.map(\.id)
    guard !ids.isEmpty, capabilities.contains(.machineContent) || !s.humanTasks.isEmpty else { return perform(.answer, on: s) }
    (selectedSessionID, isTrashShown) = (nil, false)
    catchUp = CatchUp(ids: ids, isAnswer: true)
  }

  /// Closes one session's answer once it is over, with a line rather than a page of its own.
  public func closeAnswered() {
    guard let pass = catchUp, pass.isAnswer, pass.isDone else { return }
    if let note = pass.answerNote { banner = Banner(text: note, isError: false) }
    catchUp = nil
  }

  /// Replies to a question asked only in words, as Catch up and the answer sheet do.
  public func reply(_ text: String, session: Session, chatID: String) async -> Bool {
    guard await send(text, session: session, chatID: chatID) else { return false }
    catchUp?.finish(session.id, .answered)
    Task { await refreshSessions() }
    return true
  }

  public func newChat(_ s: Session, message: String, agent: AgentChoice = AgentChoice()) {
    let backend = router.current
    Task {
      do {
        let id = try await backend.newChat(sessionID: s.id, title: "chat", firstMessage: message, agent: agent)
        self[draft: .newChat(s.id)] = ""
        selectedChatID = id
        detailTab = .chats
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
    }
  }

  public func askStopChat(_ s: Session, _ chat: Chat) {
    confirm = Confirmation(
      title: "Stop this chat’s agent?",
      message: "This stops this chat’s agent. The session’s other chats keep running, the chat and the session’s files stay, and a message to this chat starts its agent again.",
      actionTitle: "Stop agent", isDestructive: true
    ) { [weak self] in self?.run { try await $0.stopChat(sessionID: s.id, chatID: chat.id) } }
  }

  public func askDeleteChat(_ s: Session, _ chat: Chat) {
    confirm = Confirmation(
      title: "Delete this chat?", message: "Its transcript is removed from the session.",
      actionTitle: "Delete", isDestructive: true
    ) { [weak self] in
      if self?.selectedChatID == chat.id { self?.selectedChatID = nil }
      self?.run { try await $0.deleteChat(sessionID: s.id, chatID: chat.id) }
    }
  }

  public func renameChat(_ s: Session, _ chat: Chat, to title: String) {
    run { try await $0.renameChat(sessionID: s.id, chatID: chat.id, title: title) }
  }

  /// Opens the highlighted session, as Enter and → do on the web's list.
  @discardableResult
  public func openHighlighted(in ordered: [Session]) -> Bool {
    guard let id = highlightedSessionID, let s = ordered.first(where: { $0.id == id }) else { return false }
    openRow(s)
    return true
  }

  /// Highlights the first session `columns` draws; false when nothing is drawn.
  @discardableResult
  public func highlightFirst(in columns: [[String]]) -> Bool {
    guard let id = columns.lazy.flatMap({ $0 }).first else { return false }
    highlightedSessionID = id
    return true
  }

  /// Moves the highlight through `columns`, the drawn sessions' ids column by column.
  /// A highlighted session a folded parent hides moves on from `standIns`' row for it.
  public func moveSelection(_ move: GridMove, in columns: [[String]], standIns: [String: String] = [:]) {
    let from = (highlightedSessionID ?? selectedSessionID).map { standIns[$0] ?? $0 }
    guard let id = BoardNavigation.step(columns, from: from, move) else { return }
    highlightedSessionID = id
  }
}
