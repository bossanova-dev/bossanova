import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// An open session, one screen at a time as the web's phone shows it (SessionPhone.tsx): its name
/// over where it is, the round Review page, Chats and Details buttons with Merge at the right, then
/// the screen itself. BossCore's `OnePaneScreen` decides which screen shows and where back goes.
struct SessionScreen: View {
  let sessionID: String
  @Bindable var model: AppModel
  @SharedReader(.sessions) var list
  /// The list is polled, so a session just created, or outside the list, is only here at first.
  @SharedReader var alone: Session?

  init(sessionID: String, model: AppModel) {
    self.sessionID = sessionID
    self.model = model
    _alone = SharedReader(.session(sessionID))
  }

  var body: some View {
    if let s = list.sessions.first(where: { $0.id == sessionID }) ?? alone {
      if model.capabilities.contains(.machineContent) {
        SessionWithChats(session: s, model: model)
      } else {
        SessionBody(session: s, model: model, list: ChatList(), isLoading: false)
      }
    } else if $alone.loadError == nil {
      ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity).background(Palette.content.ignoresSafeArea())
    } else {
      EmptyNote(title: "Session not found", message: "It may have been archived or moved.", icon: .sessions)
        .background(Palette.content.ignoresSafeArea())
    }
  }
}

private struct SessionWithChats: View {
  let session: Session
  let model: AppModel
  @SharedReader var list: ChatList

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _list = SharedReader(.chats(session.id))
  }

  var body: some View { SessionBody(session: session, model: model, list: list, isLoading: $list.isLoading) }
}

private struct SessionBody: View {
  let session: Session
  @Bindable var model: AppModel
  let list: ChatList
  let isLoading: Bool
  @Dependency(\.date.now) var now
  @State private var title = ""

  var canReadChats: Bool { model.capabilities.contains(.machineContent) }
  var labels: [String: String] { list.labels(sessionTitle: session.title) }

  /// Without the machine's content only Details has anything to show, so Chats says why it doesn't.
  var screen: OnePaneScreen {
    if canReadChats { return model.onePaneScreen(session, chats: list.chats) }
    return model.sessionPlace == .details ? .details : .chatList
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
    let back = screen.back(chatCount: list.chats.count)
    content(screen)
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .background(Palette.content.ignoresSafeArea())
      .safeAreaBar(edge: .top, spacing: 0) {
        // The terminal keeps the room, as the web's phone gives it.
        if screen.tab != nil { SessionButtons(session: session, model: model, screen: screen, chatCount: list.chats.count) }
      }
      .navigationBarBackButtonHidden(back != nil || isTerminal)
      .toolbarTitleDisplayMode(.inline)
      .toolbar {
        if back != nil || isTerminal {
          ToolbarItem(placement: .topBarLeading) {
            Button { withAnimation(.snappy) { model.go(isTerminal ? screen.chatsButton : back) } } label: { Image(systemName: "chevron.backward") }
              .accessibilityLabel("Back")
          }
        }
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
        Button("Save") { model.rename(session, to: title) }
        Button("Cancel", role: .cancel) {}
      }
      .onChange(of: model.renamingSessionID) { if model.renamingSessionID == session.id { title = session.title } }
      .alert("Rename chat", isPresented: Binding(get: { renamingChat != nil }, set: { if !$0 { model.renamingChatID = nil } }), presenting: renamingChat) { chat in
        TextField("Chat title", text: $title)
        Button("Save") {
          let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
          if !name.isEmpty, name != chat.title { model.renameChat(session, chat, to: name) }
        }
        Button("Cancel", role: .cancel) {}
      }
      .onChange(of: model.renamingChatID) { if let c = renamingChat { title = c.title } }
  }

  var isTerminal: Bool { if case .terminal = screen { true } else { false } }
  var renamingChat: Chat? { model.renamingChatID.flatMap { id in list.chats.first { $0.id == id } } }

  func renaming(_ id: Binding<String?>, _ mine: String) -> Binding<Bool> {
    Binding(get: { id.wrappedValue == mine }, set: { if !$0 { id.wrappedValue = nil } })
  }

  @ViewBuilder func content(_ screen: OnePaneScreen) -> some View {
    switch screen {
    case .details: DetailsScreen(session: session, model: model, chats: list)
    case .chatList where !canReadChats: NotVerifiedNote(model: model, session: session)
    case .chatList: ChatListScreen(session: session, model: model, list: list, labels: labels, isLoading: isLoading)
    case .proof: ReviewScreen(session: session, model: model)
    case .terminal: TerminalScreen(session: session, model: model, chat: shownChat ?? model.shownChat(in: list, of: session.id))
    case .chat(let id):
      if let chat = list.chats.first(where: { $0.id == id }) {
        ChatScreen(session: session, chat: chat, model: model).id(chat.id)
      } else {
        ChatListScreen(session: session, model: model, list: list, labels: labels, isLoading: isLoading)
      }
    }
  }
}

/// The row of round buttons: Review page where it applies, Chats with how many, Details, Serve and
/// the page in the browser where the session has them; Merge at the right.
struct SessionButtons: View {
  let session: Session
  let model: AppModel
  let screen: OnePaneScreen
  let chatCount: Int
  @State private var isOpeningPage = false

  var body: some View {
    HStack(spacing: Scale.sp6) {
        if model.applies(.proof, to: session) {
          GlassIconButton(icon: .proof, label: "Review page", isOn: screen.tab == .proof, dot: session.lacksProofPage) { model.go(.proof) }
        }
        GlassIconButton(icon: .chat, label: "Chats", isOn: screen.tab == .chats, badge: chatCount > 1 ? chatCount : nil) {
          model.go(screen.chatsButton)
        }
        GlassIconButton(icon: .info, label: "Details", isOn: screen.tab == .details) { model.go(.details) }
        if model.applies(.serve, to: session) {
          GlassIconButton(icon: SessionAction.serve.webIcon(for: session), label: SessionAction.serve.label(for: session)) {
            model.perform(.serve, on: session)
          }
        }
        if screen.tab == .proof, model.applies(.proof, to: session), ProofLink.href(session) != nil {
          GlassIconButton(icon: .ext, label: "Open the review page in your browser") {
            isOpeningPage = true
            Task {
              await model.openReviewPage(session)
              isOpeningPage = false
            }
          }
          .disabled(isOpeningPage)
        }
        Spacer(minLength: 0)
        if model.applies(.merge, to: session) {
          // Its words give way when every other button is up.
          ViewThatFits(in: .horizontal) {
            merge(isShort: false)
            merge(isShort: true)
          }
        }
    }
    .padding(.horizontal, Phone.gutter)
    .padding(.vertical, Scale.sp6)
    .animation(.snappy, value: screen.tab)
  }

  func merge(isShort: Bool) -> some View {
    Button { model.askMerge(session) } label: {
      HStack(spacing: Scale.sp6) {
        if session.isMerging { Spinner(size: Scale.fs18, color: Token.onAccent) } else { Image(web: .merge, size: Scale.fs18) }
        if !isShort { Text(session.isMerging ? "Merging" : "Merge").font(Face.body.weight(.semibold)).fixedSize() }
      }
      .foregroundStyle(Token.onAccent)
      .padding(.horizontal, isShort ? 0 : Scale.sp16)
      .frame(width: isShort ? Phone.target : nil, height: Phone.target)
      .contentShape(Capsule())
    }
    .buttonStyle(.plain)
    .glassEffect(.regular.tint(Token.accent).interactive(), in: .capsule)
    .disabled(session.isMerging)
    .accessibilityLabel(session.isMerging ? "Merging" : "Merge")
  }
}

/// ⋯ on the open session: the views, the actions, the shown chat's own, then Archive.
struct SessionMoreMenu: View {
  let session: Session
  let model: AppModel
  let screen: OnePaneScreen
  let list: ChatList
  let chat: Chat?

  var body: some View {
    let actions = SessionAction.allCases.filter { model.applies($0, to: session) }
    Menu {
      Section { ForEach(actions.filter { $0.kind != .act }) { row($0) } }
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
        Section("Chat “\(list.labels(sessionTitle: session.title)[chat.id] ?? chat.title)”") { ChatMenu(session: session, chat: chat, model: model) }
      }
      if actions.contains(.archive) { Section { row(.archive) } }
    } label: { Image(web: .more, size: Scale.iconXl) }
      .accessibilityLabel("More actions")
  }

  func row(_ a: SessionAction) -> some View {
    Button(role: a == .archive ? .destructive : nil) {
      switch a {
      case .chat: model.go(screen.chats(list.chats))
      case .details: model.go(.details)
      default: model.perform(a, on: session)
      }
    } label: { Label(menu: a.label(for: session), a.webIcon(for: session)) }
  }
}

/// A chat's own actions, held down on its row or in ⋯.
struct ChatMenu: View {
  let session: Session
  let chat: Chat
  let model: AppModel

  var body: some View {
    Button { model.renamingChatID = chat.id } label: { Label(menu: "Rename chat…", .pencil) }
    if model.capabilities.contains(.stopChats), chat.status == .working {
      Button { model.askStopChat(session, chat) } label: { Label(menu: "Stop agent…", .stop) }
    }
    Button(role: .destructive) { model.askDeleteChat(session, chat) } label: { Label(menu: "Delete chat…", .trash) }
  }
}

/// Every chat as a full-width row, then New chat (`.session-phone-chats`).
struct ChatListScreen: View {
  let session: Session
  let model: AppModel
  let list: ChatList
  let labels: [String: String]
  let isLoading: Bool

  var body: some View {
    ScrollView {
      LazyVStack(spacing: Scale.sp8) {
        if list.isDaemonOffline {
          Text("The daemon is offline. Waiting for it to come back…").font(Face.small).foregroundStyle(Color.bossWarning)
            .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, Scale.sp4)
        }
        // With its machine offline the chats are not known, so none is not said.
        if list.chats.isEmpty, !list.isDaemonOffline {
          Text(isLoading ? "Loading chats…" : "No chats yet").font(Face.body).foregroundStyle(Palette.secondary).padding(.vertical, Scale.sp32)
        }
        ForEach(list.newestFirst) { chat in
          Button { withAnimation(.snappy) { model.go(.chat(chat.id)) } } label: { ChatRow(chat: chat, title: labels[chat.id] ?? chat.title) }
            .buttonStyle(.plain)
            .contextMenu { ChatMenu(session: session, chat: chat, model: model) }
        }
        Button { model.newChatSessionID = session.id } label: {
          HStack(spacing: Scale.sp10) {
            Image(web: .plus, size: Scale.fs18)
            Text("New chat").font(Face.bodyMedium)
            Spacer()
          }
          .foregroundStyle(Palette.secondary)
          .padding(.horizontal, Scale.sp16)
          .frame(minHeight: 56)
          .overlay(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).strokeBorder(Token.border3, style: StrokeStyle(lineWidth: 1, dash: [4, 4])))
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
      }
      .padding(.horizontal, Phone.gutter)
      .padding(.vertical, Scale.sp8)
    }
  }
}

/// A chat in the list: its name and status over the last thing said.
struct ChatRow: View {
  let chat: Chat
  let title: String

  var pill: StatusPill {
    switch chat.status {
    case .question: StatusPill(text: "? question", intent: .warning)
    case .working: StatusPill(text: "working", intent: .success, spinner: true)
    case .limited: StatusPill(text: "limited", intent: .warning)
    case .waiting: StatusPill(text: "waiting", intent: .info, spinner: true)
    case .idle: StatusPill(text: "idle", intent: .muted)
    case .stopped, .unknown: StatusPill(text: "stopped", intent: .muted)
    }
  }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp4) {
      HStack(spacing: Scale.sp8) {
        Text(title).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title).lineLimit(1)
        Spacer(minLength: Scale.sp8)
        pill
      }
      if !chat.preview.isEmpty { Text(chat.preview).font(Face.small).foregroundStyle(Palette.secondary).lineLimit(2).multilineTextAlignment(.leading) }
    }
    .padding(Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
    .card()
    .contentShape(Rectangle())
    .accessibilityElement(children: .combine)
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
