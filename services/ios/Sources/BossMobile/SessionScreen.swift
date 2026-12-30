import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// An open session, one screen at a time as the web's phone shows it (SessionPhone.tsx): its name
/// over where it is, the round Review page, Chats and Details buttons with Merge at the right, then
/// the screen itself. BossCore's `OnePaneScreen` decides which screen shows and the steps back.
struct SessionScreen: View {
  let step: OnePaneStep
  let sessionID: String
  @Bindable var model: AppModel
  @SharedReader(.sessions) var list
  /// The list is polled, so a session just created, or outside the list, is only here at first.
  @SharedReader var alone: Session?

  init(step: OnePaneStep, model: AppModel) {
    let sessionID = step.sessionID
    self.step = step
    self.sessionID = sessionID
    self.model = model
    _alone = SharedReader(.session(sessionID))
  }

  var body: some View {
    if let s = list.sessions.first(where: { $0.id == sessionID }) ?? alone {
      if model.capabilities.contains(.machineContent) {
        SessionWithChats(step: step, session: s, model: model)
      } else {
        SessionBody(step: step, session: s, model: model, list: ChatList(), isLoading: false, error: nil) {}
      }
    } else if let error = $alone.loadError {
      SessionMissing(error: error, model: model)
    } else {
      PageLoading()
    }
  }
}

/// In place of a session that does not exist, or that its computer or the cloud did not answer for,
/// which is not the same.
struct SessionMissing: View {
  let error: any Error
  let model: AppModel

  var isGone: Bool { (error as? BackendError)?.kind == .notFound }

  var body: some View {
    Group {
      if isGone {
        EmptyNote(title: "Session not found", message: "It may have been archived or moved.", icon: .sessions)
      } else {
        LoadFailure(title: "The session couldn’t be loaded", error: error, model: model)
      }
    }
    .background(Palette.content.ignoresSafeArea())
  }
}

private struct SessionWithChats: View {
  let step: OnePaneStep
  let session: Session
  let model: AppModel
  @SharedReader var list: ChatList

  init(step: OnePaneStep, session: Session, model: AppModel) {
    self.step = step
    self.session = session
    self.model = model
    _list = SharedReader(.chats(session.id))
  }

  var body: some View { 
    SessionBody(step: step, session: session, model: model, list: list, isLoading: $list.isLoading, error: $list.loadError) { try? await $list.load() }
      .onChange(of: list.chats, initial: true) { note() }
      .onChange(of: session, initial: true) { note() }
      .onChange(of: $list.isLoading) { note() }
      .onChange(of: model.selectedSessionID) { note() }
  }

  /// An empty list still on its way says nothing about how many chats there are.
  func note() { if !list.chats.isEmpty || !$list.isLoading { model.note(list.chats, of: session) } }
}

private struct SessionBody: View {
  let step: OnePaneStep
  let session: Session
  @Bindable var model: AppModel
  let list: ChatList
  let isLoading: Bool
  let error: (any Error)?
  let reload: () async -> Void
  @Dependency(\.date.now) var now
  @State private var title = ""
  /// The page as it was while its session was open: it slides away showing that, not the place the
  /// next session starts from.
  @State private var last: OnePaneScreen?

  var canReadChats: Bool { model.capabilities.contains(.machineContent) }
  var labels: [String: String] { list.labels(sessionTitle: session.title) }

  var steps: [OnePaneStep] { model.steps(of: session) }
  /// Whether this is the step on top, which alone shows the alerts.
  var isTop: Bool { model.selectedSessionID == session.id && steps.last == step }
  var isOpen: Bool { model.placedSessionID == session.id && model.selectedSessionID == session.id }
  var screen: OnePaneScreen {
    let now = model.screen(of: session).shown(at: step, of: steps)
    return isOpen ? now : last ?? now
  }

  var shownChat: Chat? {
    switch screen {
    case .chat(let id?), .terminal(let id?): list.chats.first { $0.id == id }
    default: nil
    }
  }

  /// The two lines: the chat's or list's name over the session's, else the session's over its
  /// snooze and reference.
  var titles: (title: String, sub: String) {
    switch screen {
    case .chatList: ("Chats", session.displayTitle)
    case .chat(let id): (id.flatMap { labels[$0] } ?? "Chat", session.displayTitle)
    case .terminal: ("Terminal", session.displayTitle)
    default:
      (session.displayTitle, [session.snoozeNote(now: now), session.reference].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
    }
  }

  var body: some View {
    let screen = screen
    content(screen)
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .background(Palette.content.ignoresSafeArea())
      .safeAreaBar(edge: .top, spacing: 0) {
        // The terminal keeps the room, as the web's phone gives it.
        VStack(spacing: 0) {
          if screen.tab != nil { SessionButtons(session: session, model: model, screen: screen, chat: shownChat, chatCount: list.chats.count { !model.leaving.contains($0.id) }) }
          if case .chat(let id?) = screen { PRStrip(chatID: id, model: model).id(id) }
        }
      }
      // Named for the back button's own menu; the two lines stand in its place.
      .navigationTitle(titles.title)
      .onChange(of: screen, initial: true) { if isOpen { last = screen } }
      .toolbarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .principal) {
          VStack(spacing: 0) {
            Text(titles.title).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title)
            Text(titles.sub).font(Face.micro).foregroundStyle(Palette.secondary)
          }
          .lineLimit(1)
          .accessibilityElement(children: .combine)
          .accessibilityAddTraits(.isHeader)
        }
        ToolbarItem(placement: .topBarTrailing) { SessionMoreMenu(session: session, model: model, screen: screen, list: list, chat: shownChat) }
      }
      .onChange(of: session.hasProofPage, initial: true) { _, has in model.openSessionHasProofPage = has }
      .alert("Rename session", isPresented: renaming($model.renamingSessionID, session.id)) {
        TextField("Session title", text: $title)
        Button("Save") { model.rename(session, to: title) }.keyboardShortcut(.defaultAction)
        Button("Cancel", role: .cancel) {}
      }
      .onChange(of: model.renamingSessionID) { if model.renamingSessionID == session.id { title = session.title } }
      .alert("Rename chat", isPresented: Binding(get: { isTop && renamingChat != nil }, set: { if !$0 { model.renamingChatID = nil } }), presenting: renamingChat) { chat in
        TextField("Chat title", text: $title)
        Button("Save") {
          let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
          if !name.isEmpty, name != chat.title { model.renameChat(session, chat, to: name) }
        }
        .keyboardShortcut(.defaultAction)
        Button("Cancel", role: .cancel) {}
      }
      .onChange(of: model.renamingChatID) { if let c = renamingChat { title = c.title } }
  }

  var renamingChat: Chat? { model.renamingChatID.flatMap { id in list.chats.first { $0.id == id } } }

  func renaming(_ id: Binding<String?>, _ mine: String) -> Binding<Bool> {
    Binding(get: { isTop && id.wrappedValue == mine }, set: { if !$0 { id.wrappedValue = nil } })
  }

  @ViewBuilder func content(_ screen: OnePaneScreen) -> some View {
    switch screen {
    case .details: DetailsScreen(session: session, model: model, chats: list)
    case .chatList where !canReadChats: NotVerifiedNote(model: model, session: session)
    case .chatList: ChatListScreen(session: session, model: model, list: list, labels: labels, isLoading: isLoading, error: error, reload: reload).closesKeyboard()
    case .proof: ReviewScreen(session: session, model: model)
    case .terminal: TerminalScreen(session: session, model: model, chat: shownChat ?? model.shownChat(in: list, of: session.id), error: error)
    case .chat(let id):
      if let chat = list.chats.first(where: { $0.id == id }) {
        ChatScreen(session: session, chat: chat, model: model, isFirstChat: list.firstChat?.id == chat.id).id(chat.id)
      } else {
        ChatListScreen(session: session, model: model, list: list, labels: labels, isLoading: isLoading, error: error, reload: reload).closesKeyboard()
      }
    }
  }
}

extension SessionAction {
  /// Merge is always shown where it applies, so pinning it changes nothing here.
  static let fixedOnPhone: Set<SessionAction> = [.merge]

  /// The web's details are a panel beside the chat; here they are a page, as its button shows.
  @MainActor func phoneLabel(for s: Session) -> some View {
    self == .details ? Label(menu: "Details", .info) : Label(menu: label(for: s), webIcon(for: s))
  }
}

/// The row of round buttons: the person's pinned pages, Chats with how many, then their other pinned
/// actions; Merge at the right, except in a chat, which has it over the
/// reply box. Without its button a page is still in ⋯.
struct SessionButtons: View {
  let session: Session
  let model: AppModel
  let screen: OnePaneScreen
  /// The chat on screen, which Stop agent is for.
  let chat: Chat?
  let chatCount: Int
  @State private var isOpeningPage = false

  static let pages: [SessionAction] = [.proof, .chat, .details]

  /// Running services keep their button whether or not it is pinned, as on the web.
  var pinned: [SessionAction] {
    SessionAction.allCases.filter {
      !SessionAction.fixedOnPhone.contains($0) && model.applies($0, to: session, chat: chat)
        && (model.pinnedActions.contains($0.id) || ($0 == .serve && model.serveStatus(session) != .stopped))
    }
  }
  var isMergeShown: Bool {
    if case .chat = screen { return false }
    return model.applies(.merge, to: session) || model.merges[session.id] != nil
  }

  var body: some View {
    let pinned = pinned
    let others = pinned.filter { !Self.pages.contains($0) }
    HStack(spacing: Scale.sp6) {
      // As many as are pinned: they scroll under Merge when they outgrow the row.
      ScrollView(.horizontal) {
        HStack(spacing: Scale.sp6) {
          if pinned.contains(.proof) {
            GlassIconButton(icon: .proof, label: "Review page", isOn: screen.tab == .proof, dot: session.lacksProofPage) { model.turn(to: .proof) }
              .onHold("Open in browser", isEnabled: ProofLink.href(session) != nil && !isOpeningPage) {
                isOpeningPage = true
                Task {
                  await model.openReviewPage(session)
                  isOpeningPage = false
                }
              }
          }
          if pinned.contains(.chat) {
            GlassIconButton(icon: .chat, label: "Chats", isOn: screen.tab == .chats, badge: chatCount > 1 ? chatCount : nil) {
              model.go(screen.chatsButton)
            }
          }
          if pinned.contains(.details) {
            GlassIconButton(icon: .info, label: "Details", isOn: screen.tab == .details) { model.turn(to: .details) }
          }
          ForEach(others) { a in
            if a == .serve {
              let status = model.serveStatus(session)
              GlassIconButton(icon: .play, label: status == .stopped ? "Services" : "Services, \(status.label.lowercased())", dotColor: status.dot) {
                model.performHere(a, on: session, chat: chat)
              }
            } else {
              GlassIconButton(icon: a.webIcon(for: session), label: a.label(for: session)) { model.performHere(a, on: session, chat: chat) }
            }
          }
        }
        .padding(.leading, Phone.gutter)
        .padding(.vertical, Scale.sp6)
      }
      .scrollIndicators(.hidden)
      .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
      .keepsShadows()
      .moves(value: pinned)
      if isMergeShown {
        // Its word gives way once other buttons need the room.
        MergeButton(session: session, model: model, isShort: others.count > 1)
      }
    }
    .padding(.trailing, Phone.gutter)
    .moves(value: screen.tab)
    .moves(value: isMergeShown)
  }
}

/// Merge, filled: at the top of a session's pages, and over a chat's reply box. It turns while the
/// merge runs, and is a green tick for a moment once it is through.
struct MergeButton: View {
  let session: Session
  let model: AppModel
  var isShort = false

  var body: some View {
    let stage = model.mergeStage(of: session)
    let word = stage.word
    Button { model.askMerge(session) } label: {
      HStack(spacing: Scale.sp6) {
        MergeIcon(stage: stage)
        if !isShort { Text(word).font(Face.body.weight(.semibold)).fixedSize() }
      }
      .foregroundStyle(Token.onAccent)
      .padding(.horizontal, isShort ? 0 : Scale.sp16)
      .frame(width: isShort ? Phone.target : nil, height: Phone.target)
      .contentShape(Capsule())
    }
    .buttonStyle(.plain)
    .glassEffect(.regular.tint(stage == .merged ? Token.green : Token.accent).interactive(), in: .capsule)
    .allowsHitTesting(stage == nil)
    .moves(value: stage)
    .accessibilityLabel(word)
  }
}

struct MergeIcon: View {
  let stage: MergeStage?

  var body: some View {
    switch stage {
    case nil: Image(web: .merge, size: Scale.fs18)
    case .merging: Spinner(size: Scale.fs18, color: Token.onAccent)
    case .merged: Image(web: .check, size: Scale.fs18).transition(.scale(scale: 0.4).combined(with: .opacity))
    }
  }
}

extension MergeStage? {
  var word: String {
    switch self {
    case nil: "Merge"
    case .merging: "Merging"
    case .merged: "Merged"
    }
  }
}

extension AppModel {
  /// How far `s`'s merge has come, started here or anywhere else.
  func mergeStage(of s: Session) -> MergeStage? { merges[s.id] ?? (s.isMerging ? .merging : nil) }
}

/// ⋯ on the open session: the views, the actions, the shown chat's own, then Archive.
struct SessionMoreMenu: View {
  let session: Session
  let model: AppModel
  let screen: OnePaneScreen
  let list: ChatList
  let chat: Chat?

  var body: some View {
    let actions = SessionAction.allCases.filter { model.applies($0, to: session, chat: chat) }
    Menu {
      Section { ForEach(actions.filter { $0.kind != .act }) { row($0) } }
      // High up: the menu is longer than the screen, and its end is out of sight.
      Section { PinMenu(actions: actions.filter { !SessionAction.fixedOnPhone.contains($0) }, session: session, model: model) }
      Section {
        ForEach(actions.filter { $0.kind == .act && $0 != .archive }) { a in
          row(a)
          if a == .snooze { SnoozeMenu(session: session, model: model) }
        }
        if model.capabilities.contains(.machineContent), session.prNumber != nil {
          Button { model.verifyAgain(session) } label: { Label(menu: "Verify again", .check) }
        }
      }
      if let chat {
        Section("Chat “\(list.labels(sessionTitle: session.title)[chat.id] ?? chat.title)”") { ChatMenu(session: session, chat: chat, model: model, hasStop: false) }
      }
      if actions.contains(.archive) { Section { row(.archive).tint(Token.red) } }
    } label: { Image(web: .more, size: Scale.iconXl) }
      .plainMenu()
      .accessibilityLabel("More actions")
  }

  func row(_ a: SessionAction) -> some View {
    Button(role: a == .archive ? .destructive : nil) {
      switch a {
      case .chat: model.go(screen.chats(list.chats))
      case .details: model.turn(to: .details)
      case .proof: model.turn(to: .proof)
      default: model.performHere(a, on: session, chat: chat)
      }
    } label: { a.phoneLabel(for: session) }
  }
}

/// ⋯'s list of what can sit beside the round buttons, ticked where pinned. A system menu's row
/// takes one tap, so the pins have a menu of their own rather than the web's pin on every row. It
/// stays open, for pinning several.
struct PinMenu: View {
  let actions: [SessionAction]
  let session: Session
  let model: AppModel

  var body: some View {
    Menu {
      ForEach(actions) { a in
        Toggle(isOn: Binding(get: { model.pinnedActions.contains(a.id) }, set: { model.setPin(a, $0) })) {
          a.phoneLabel(for: session)
        }
      }
      .menuActionDismissBehavior(.disabled)
    } label: { Label(menu: "Pin commands", .pin) }
  }
}

/// A chat's own actions, held down on its row or in ⋯, which has Stop agent among the ones to pin.
struct ChatMenu: View {
  let session: Session
  let chat: Chat
  let model: AppModel
  var hasStop = true

  var body: some View {
    Button { model.renamingChatID = chat.id } label: { Label(menu: "Rename chat…", .pencil) }
    if hasStop, model.canStop(chat) {
      Button { model.askStopChat(session, chat) } label: { Label(menu: "Stop agent…", .stop) }
    }
    Button(role: .destructive) { model.askDeleteChat(session, chat) } label: { Label(menu: "Delete chat…", .trash) }.tint(Token.red)
  }
}

/// Every chat as a line like a session's, then New chat.
struct ChatListScreen: View {
  let session: Session
  let model: AppModel
  let list: ChatList
  let labels: [String: String]
  let isLoading: Bool
  let error: (any Error)?
  let reload: () async -> Void

  var body: some View {
    let chats = list.newestFirst.filter { !model.leaving.contains($0.id) }
    List {
      Group {
        if list.isDaemonOffline {
          Text("The computer is offline. Waiting for it to come back…").font(Face.small).foregroundStyle(Color.bossWarning)
            .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, Scale.sp4)
        }
        // With its machine offline the chats are not known, so none is not said.
        if chats.isEmpty, !list.isDaemonOffline {
          Group {
            if let error {
              ErrorNote(error.localizedDescription) { model.router.readAgain() }
            } else if isLoading {
              LoadingNote("Loading chats…")
            } else if let builder = session.prBuilder {
              EmptyNote(title: "Another chat builds this", message: builder.name, icon: .chat) {
                Button("Open that chat") { model.openBuilder(builder, of: session) }.buttonStyle(.pill)
              }
            } else { ListNote(text: "No chats yet") }
          }
            .padding(.vertical, Scale.sp32).frame(maxWidth: .infinity)
        }
        ChatQuestions(session: session, model: model, chats: chats, labels: labels).padding(.bottom, Scale.sp8)
        ForEach(chats) { chat in
          Button { model.go(.chat(chat.id)) } label: {
            ChatRow(chat: chat, title: labels[chat.id] ?? chat.title, isAged: model.properties.contains(.updated), isAsking: session.isAsking(chat), asks: session.question(of: chat))
          }
            .buttonStyle(.row)
            .contentShape(.contextMenuPreview, .rect(cornerRadius: Phone.card, style: .continuous))
            .contextMenu { ChatMenu(session: session, chat: chat, model: model).plainMenu() }
            .swipeActions(edge: .trailing, allowsFullSwipe: true) {
              // One that asks first stays in its place, so it does not take the role that removes it.
              Button(role: chat.status == .working ? nil : .destructive) { model.deleteChatWithUndo(session, chat) } label: { Label(menu: "Delete", .trash) }
                .tint(Token.redFill)
            }
            .swipeActions(edge: .leading) {
              Button { model.renamingChatID = chat.id } label: { Label(menu: "Rename", .pencil) }.tint(Token.accent)
            }
        }
        Button { model.newChatSessionID = session.id } label: {
          HStack(spacing: Scale.sp10) {
            Image(web: .plus, size: Scale.fs18)
            Text("New chat").font(Face.bodyMedium)
            Spacer()
          }
          .foregroundStyle(Palette.secondary)
          .lineItem()
        }
        .buttonStyle(.row)
      }
      .listLine()
    }
    .listStyle(.plain)
    .environment(\.defaultMinListRowHeight, 0)
    .contentMargins(.vertical, Scale.sp8, for: .scrollContent)
    .tokenGround()
    .moves(value: chats.map(\.id) + session.humanTasks.map(\.id))
    .refreshable { await reload() }
  }
}

/// A chat in the list: its name and status over the last thing said.
struct ChatRow: View {
  let chat: Chat
  let title: String
  /// Whether to say how long ago it last did something, as the sessions list is set to.
  let isAged: Bool
  /// It waits for the person, though its agent may have stopped for the answer.
  var isAsking = false
  /// What it asks, in place of its last message.
  var asks = ""
  @Dependency(\.date.now) var now

  var pill: StatusPill {
    if isAsking { return StatusPill(text: "? question", intent: .warning) }
    return switch chat.status {
    case .question: StatusPill(text: "? question", intent: .warning)
    case .working: StatusPill(text: "working", intent: .success, spinner: true)
    case .limited: StatusPill(text: "limited", intent: .warning)
    case .waiting: StatusPill(text: "waiting", intent: .info, spinner: true)
    case .idle: StatusPill(text: "idle", intent: .muted)
    case .stopped, .unknown: StatusPill(text: "stopped", intent: .muted)
    }
  }

  var body: some View {
    LineItem(title: title, pill: pill, age: isAged ? RelativeTime.rowAge(chat.lastOutputAt ?? chat.updatedAt, now: now) : "") {
    } detail: {
      if !asks.isEmpty {
        Text(asks).font(Face.small).foregroundStyle(Palette.body).lineLimit(2)
      } else if !chat.preview.isEmpty { Text(chat.preview).font(Face.small).foregroundStyle(Palette.secondary).lineLimit(1) }
    }
  }
}

/// Why chats, terminals and transcripts are closed here, and the way to open them.
struct NotVerifiedNote: View {
  let model: AppModel
  var session: Session?

  var body: some View {
    if model.account?.enrolment != nil {
      EmptyNote(title: "Not available on this iPhone yet", message: "Open this in the web app for now.", icon: .key) {
        Button("Open in browser") { model.openExternal(session.map(model.webReviewURL) ?? model.webURL("")) }.buttonStyle(.pillPrimary)
      }
    } else {
      EmptyNote(
        title: "Approve this iPhone",
        message: "Chats, transcripts and terminals are end-to-end encrypted. Approve this iPhone from a device you already use to open them here.",
        icon: .key
      ) {
        Button("Approve this iPhone…") { model.requestedSettingsPage = .security }.buttonStyle(.pillPrimary)
      }
    }
  }
}
