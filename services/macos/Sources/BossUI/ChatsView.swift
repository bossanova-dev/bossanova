import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// A session's chats: a narrow list beside the selected chat's transcript and reply box.
struct ChatsView: View {
  let session: Session
  @Bindable var model: AppModel
  @SharedReader var stored: ChatList
  @Environment(\.openWindow) var openWindow
  @AppStorage("chatListWidth") var chatListWidth = ColumnRange.chatList.initial
  /// The chat list has the keyboard, where Escape in the reply box puts it so ↑ and ↓ move at once.
  @FocusState var isChatListFocused: Bool

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _stored = SharedReader(.chats(session.id))
  }

  var selected: Chat? {
    model.shownChat(in: list, of: session.id)
  }

  /// Each chat's name as the web's lists give it: a run's chats by stage, numbered.
  /// The chats, but for one deleted that Undo can still bring back.
  var list: ChatList { model.staying(stored) }
  var labels: [String: String] { list.labels(sessionTitle: session.title) }

  /// The narrowest transcript beside the chat list; with less room the list folds into a menu
  /// above the transcript.
  static let transcriptMinWidth: CGFloat = 240

  /// With room, a fixed-width chat list beside the transcript; with less, the list folds into a
  /// menu above it. One tree serves both, so the transcript keeps its place across the width, and
  /// with it an unsent reply and its uploads. Not an HSplitView: inside the inspector's split view
  /// its constraints never settled, and the window crashed laying them out.
  var body: some View {
    GeometryReader { g in
      let isSplit = g.size.width >= ColumnRange.chatList.clamp(chatListWidth) + Self.transcriptMinWidth
      HStack(spacing: 0) {
        if isSplit {
          chatListColumn
          ResizeHandle(width: $chatListWidth, range: .chatList, column: .leading, label: "Resize the chat list")
        }
        VStack(spacing: 0) {
          if !isSplit { compactHeader }
          transcript(hasList: isSplit).frame(maxWidth: .infinity, maxHeight: .infinity)
        }
      }
    }
    .modifier(NoticesSwap(model: model, picked: [session.id, model.selectedChatID, model.coordinatorSessionID], chatID: selected?.id, isShown: model.detailTab == .chats))
  }

  var chatListColumn: some View {
    VStack(spacing: 0) {
      // The web's chat list head: its title, and New chat as a plus beside it.
      HStack {
        Text("Chats").font(Typography.tab).foregroundStyle(Palette.secondary)
        Spacer()
        Button { openWindow(id: NewChatWindow.id, value: session.id) } label: { Label("New chat", web: .plus) }
          .roundItem()
          .help("New chat")
      }
      .padding(.leading, Scale.sp18)
      .padding(.trailing, Scale.sp10)
      .frame(height: Scale.hBar)
      // With its machine offline the chats are not known, so none is not said.
      if list.chats.isEmpty, !list.isDaemonOffline {
        Text(noChat.line)
          .multilineTextAlignment(.center)
          .padding(.horizontal, Scale.sp12)
          .font(Typography.rowSecondary)
          .foregroundStyle(Palette.secondary)
          .frame(maxWidth: .infinity, maxHeight: .infinity)
      } else {
        // Things' lists: no separators, and a grey pill on the chosen row.
        ScrollView {
          VStack(spacing: 0) {
            let names = labels
            ForEach(list.newestFirst) { chat in
              let isOn = chat.id == selected?.id
              if model.renamingChatID == chat.id {
                // Renamed in place, as the web's chat row is: Return saves, Escape or an empty
                // name leaves it.
                RenameField(initial: chat.title, placeholder: "Chat title", isBoxed: false) { title in
                  let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
                  if !name.isEmpty, name != chat.title { model.renameChat(session, chat, to: name) }
                  model.renamingChatID = nil
                }
                .font(Typography.row.weight(.medium))
                .padding(.vertical, Scale.sp8)
                .padding(.horizontal, Scale.sp10)
                .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.active))
                .padding(.bottom, Scale.sp2)
              } else {
              Button {
                model.selectedChatID = chat.id
              } label: {
                ChatListRow(chat: chat, title: names[chat.id] ?? chat.title, isAsking: session.isAsking(chat), asks: session.question(of: chat), isSelected: isOn)
              }
              .buttonStyle(.plain)
              .accessibilityAddTraits(isOn ? .isSelected : [])
              .contextMenu { chatMenu(chat) }
              }
            }
          }
          .padding(.horizontal, Scale.sp8)
        }
        // The web's chat keys: ↑ and ↓ move through the chats, Enter and → open one's reply box.
        .focusable()
        .focused($isChatListFocused)
        .focusEffectDisabled()
        // Esc leads back to the sessions from here too, as it does wherever no field holds the keys.
        .onExitCommand { model.selectedSessionID = nil }
        .onKeyPress(.upArrow) { moveChat(-1) }
        .onKeyPress(.downArrow) { moveChat(1) }
        .onKeyPress(keys: [.return, .rightArrow]) { _ in
          guard selected != nil else { return .ignored }
          model.replyFocusRequest += 1
          return .handled
        }
        .scrollIndicators(.never)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
      }
      offlineNotice
    }
    .frame(width: ColumnRange.chatList.clamp(chatListWidth))
  }

  /// The chat picker the list folds into above the transcript.
  @ViewBuilder var compactHeader: some View {
      HStack {
        if let chat = selected, model.renamingChatID == chat.id {
          RenameField(initial: chat.title, placeholder: "Chat title") { title in
            let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
            if !name.isEmpty, name != chat.title { model.renameChat(session, chat, to: name) }
            model.renamingChatID = nil
          }
        } else {
        DropdownMenu(minWidth: 240) {
          ForEach(list.newestFirst) { chat in
            MenuCheckRow(labels[chat.id] ?? chat.title, isOn: chat.id == selected?.id) { model.selectedChatID = chat.id }
          }
          if let chat = selected {
            MenuSeparator()
            chatMenu(chat)
          }
        } label: {
          HStack(spacing: Scale.sp6) {
            if let chat = selected { ChatRow(chat: chat, title: labels[chat.id] ?? chat.title) } else { Text(noChat.picker) }
            Image(web: .down, size: Scale.icon2xs).foregroundStyle(Palette.secondary)
          }
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Chat")
        .fixedSize(horizontal: false, vertical: true)
        }
        Spacer()
        if let asking = list.newestFirst.first(where: { $0.id != selected?.id && session.isAsking($0) }) {
          Button { model.selectedChatID = asking.id } label: { StatusPill(text: "? question", intent: .warning, spinner: false) }
            .buttonStyle(.plain)
            .help("Open the chat that asks")
            .accessibilityLabel("Open the chat that asks")
        }
        newChatButton.labelStyle(.iconOnly).help("New chat")
      }
      .padding(.horizontal, 12)
      .padding(.vertical, 6)
      offlineNotice
      Divider()
  }

  func moveChat(_ step: Int) -> KeyPress.Result {
    let chats = list.newestFirst
    guard !chats.isEmpty else { return .ignored }
    let at = chats.firstIndex { $0.id == selected?.id } ?? -1
    model.keepsKeyboardOnChatList = true
    // Unlike a pick, moving along the list leaves the shortcuts as they were, as on the web.
    let hasLeftReply = model.hasLeftReply
    model.selectedChatID = chats[min(max(at + step, 0), chats.count - 1)].id
    model.hasLeftReply = hasLeftReply
    return .handled
  }

  @ViewBuilder func chatMenu(_ chat: Chat) -> some View {
    Button("Rename chat…") { model.renamingChatID = chat.id }
    if model.canStop(chat) {
      Button("Stop agent…") { model.askStopChat(session, chat) }
    }
    Button(model.deleteChatTitle(chat), role: .destructive) { model.deleteChat(session, chat) }
  }

  @ViewBuilder var offlineNotice: some View {
    if list.isDaemonOffline {
      Label("The computer is offline. Waiting for it to come back.", web: .info)
        .font(Typography.rowSecondary)
        .foregroundStyle(Color.bossWarning)
        .padding(8)
    }
  }

  var newChatButton: some View {
    Button {
      openWindow(id: NewChatWindow.id, value: session.id)
    } label: {
      Label("New chat", web: .plus)
    }
    .buttonStyle(.borderless)
  }

  /// The chosen chat's conversation, or on the Terminal tab its terminal: both sit beside the same
  /// list, as on the web, so moving between chats works the same either way.
  @ViewBuilder func transcript(hasList: Bool) -> some View {
    if model.detailTab == .terminal {
      TerminalPane(session: session, model: model)
    } else if let chat = selected {
      VStack(spacing: 0) {
        PRStrip(chatID: chat.id, model: model).id(chat.id)
        // Escape hands the keyboard to the chat list only where one is drawn.
        TranscriptView(
          session: session, chat: chat, model: model, isFirstChat: list.firstChat?.id == chat.id,
          leave: hasList ? { isChatListFocused = true } : nil
        ).id(chat.id)
      }
    } else if noChat == .none, let builder = session.prBuilder {
      BuiltElsewhere(session: session, builder: builder, model: model)
    } else {
      NoChatState(why: noChat, model: model)
    }
  }

  var noChat: NoChat { NoChat(list, isLoading: $stored.isLoading, error: $stored.loadError) }
}

/// Why no chat is shown. Only a list that was read says that there are none.
enum NoChat: Equatable {
  case offline, loading, none
  case unread(String)
  /// There are chats, but not the one that was opened.
  case missing

  init(_ list: ChatList, isLoading: Bool, error: (any Error)?) {
    if list.isDaemonOffline {
      self = .offline
    } else if !list.chats.isEmpty {
      self = .missing
    } else if let error {
      self = .unread(error.localizedDescription)
    } else {
      self = isLoading ? .loading : .none
    }
  }

  var line: String {
    switch self {
    case .offline: "The computer is offline"
    case .loading: "Loading chats…"
    case .none: "No chats yet"
    case .unread: "The chats couldn’t be loaded"
    case .missing: "Chat not found"
    }
  }

  /// The chat picker's words while no chat is shown under it: only a list that was read is empty.
  var picker: String { self == .none ? line : "Chats" }
}

/// The chat pane with no chat chosen.
struct NoChatState: View {
  let why: NoChat
  let model: AppModel
  var start = "Start a chat to talk to an agent in this session."

  var body: some View {
    switch why {
    case .offline: EmptyState(title: why.line, message: "Its chats appear here when it reconnects.")
    case .loading: ProgressView(why.line).controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
    case .none: EmptyState(title: why.line, message: start)
    case .unread(let reason):
      EmptyState(title: why.line, message: reason) {
        Button("Try Again") { model.router.readAgain() }.pillButton(small: true)
      }
    case .missing:
      EmptyState(title: why.line, message: "If it was deleted, Chat trash in the ⋯ menu can bring it back.")
    }
  }
}

struct ChatRow: View {
  let chat: Chat
  let title: String
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  var body: some View {
    HStack(spacing: 8) {
      Image(web: icon, size: 14)
        .foregroundStyle(color)
        .symbolEffect(.pulse, options: .repeating, isActive: chat.status == .working && !reduceMotion)
        .frame(width: 14)
      VStack(alignment: .leading, spacing: 0) {
        Text(title).font(Typography.row).lineLimit(1)
        if !chat.preview.isEmpty {
          Text(chat.preview).font(.system(size: 11)).foregroundStyle(Palette.secondary).lineLimit(1)
        }
      }
    }
    .padding(.vertical, 2)
    .accessibilityElement(children: .combine)
    .accessibilityValue(chat.status.label)
  }

  var icon: WebIconName {
    switch chat.status {
    case .question: .chat
    case .working: .spin
    case .stopped: .stop
    case .limited, .waiting: .clock
    case .idle, .unknown: .chat
    }
  }

  var color: Color {
    switch chat.status {
    case .question: .bossWarning
    case .working: .bossAccent
    case .limited: .bossDanger
    default: Palette.secondary
    }
  }
}

/// A chat in the list, as the web lists one: its name, and its status as a pill.
/// A chat in the list (SessionChats.css `.session-crow`): its title and status pill over the last
/// message, 8 points in from the column and 2 apart, on the hover fill under the pointer and the
/// active fill while chosen.
struct ChatListRow: View {
  let chat: Chat
  let title: String
  /// It waits for the person, whatever its agent does.
  var isAsking = false
  /// What it asks, in place of its last message.
  var asks = ""
  var isSelected = false
  /// A one-pane window's full-width row (`.session-phone-crow`) pads all round and stands taller.
  var inset: CGFloat?
  var minHeight: CGFloat?
  @State var isHovered = false

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      HStack(spacing: Scale.sp8) {
        if chat.isNameLoading {
          LoadingName(seed: chat.id)
        } else {
          Text(title)
            .font(Typography.row.weight(.medium))
            .foregroundStyle(Token.text)
            .lineLimit(1)
        }
        Spacer(minLength: Scale.sp8)
        StatusPill(text: pill.text, intent: pill.intent, spinner: pill.spinner)
      }
      if !asks.isEmpty {
        Text(asks)
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.body)
          .lineLimit(2)
          .multilineTextAlignment(.leading)
          .help(asks)
      } else if !chat.preview.isEmpty {
        Text(chat.preview)
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
      }
    }
    .padding(.vertical, inset ?? Scale.sp8)
    .padding(.horizontal, inset ?? Scale.sp10)
    .frame(maxWidth: .infinity, minHeight: minHeight, alignment: .leading)
    .background(
      RoundedRectangle(cornerRadius: Scale.rControl).fill(isSelected ? Token.active : isHovered ? Token.hover : .clear))
    .environment(\.isOnHighlight, isSelected || isHovered)
    .contentShape(Rectangle())
    .onHover { isHovered = $0 }
    .padding(.bottom, Scale.sp2)
    .accessibilityElement(children: .combine)
  }

  /// The pill (SessionChats.tsx `CHAT_PILL`): a question warns, work spins green, a chat waiting
  /// on its reset spins blue. A chat with no live status has stopped, as the web's pill says.
  var pill: (text: String, intent: DisplayIntent, spinner: Bool) {
    if isAsking { return ("? question", .warning, false) }
    return switch chat.status {
    case .question: ("? question", .warning, false)
    case .working: ("working", .success, true)
    case .limited: ("limited", .warning, false)
    case .waiting: ("waiting", .info, true)
    case .idle: ("idle", .muted, false)
    case .stopped, .unknown: ("stopped", .muted, false)
    }
  }
}

/// The conversation: messages, tool steps folded to one line each, any open question as
/// buttons, and the reply box. With `compose` it is the review page's chat beside the page, as
/// the web's ChatTranscript with its compose override.
struct TranscriptView: View {
  let session: Session
  let chat: Chat
  let model: AppModel
  /// The session's work began in this chat, which so says what its pull request builds on.
  let isFirstChat: Bool
  var compose: ReplyCompose?
  /// Before the transcript, whose reads begin with it.
  @State private var openedAt = Date()
  @SharedReader var transcript: Transcript
  /// The app's clock, so a fixed design time reaches "Working for" in previews and snapshots.
  @Dependency(\.date.now) var now
  /// The chat's unsent reply, kept on the model per chat.
  var draft: String {
    get { model.replyDrafts[chat.id, default: ""] }
    nonmutating set { model.replyDrafts[chat.id] = newValue.isEmpty ? nil : newValue }
  }
  /// The files beside the draft, kept on the model with it.
  let files: ReplyFiles
  @State var isSending = false
  @State var isAnswering = false
  /// The task the person said the message they are writing is not about.
  @State var setAside: String?
  /// What is later than this came while the person was away.
  @State var newSince: Date?
  /// The first block drawn: the newest page of a conversation, and what the reader scrolled up to.
  @State private var firstDrawn: (chatID: String, block: String)?
  @State private var isAddingEarlier = false
  @State private var isNearTop = false
  /// The reader has scrolled up from the end.
  @State private var isAway = false
  @State private var kept = KeptEarlier()
  @State private var page = ConversationPage()
  @State private var resizing = RowResizing()
  /// The message a jump just went to.
  @State private var found: TranscriptBlock.ID?
  @FocusState var isInputFocused: Bool
  /// Where Escape in the reply box sends the keyboard: the chat list, where there is one.
  let leave: (() -> Void)?

  init(
    session: Session, chat: Chat, model: AppModel, isFirstChat: Bool = false, compose: ReplyCompose? = nil, leave: (() -> Void)? = nil
  ) {
    self.isFirstChat = isFirstChat
    self.session = session
    self.chat = chat
    self.model = model
    self.compose = compose
    self.leave = leave
    // A chat with no row yet has no transcript to read.
    _transcript =
      compose?.start == nil
      ? SharedReader(.transcript(session.id, chat.id)) : SharedReader(value: Transcript(messages: [], exists: false))
    files = model.replyFiles(for: session, chatID: chat.id)
  }

  var isOnePane: Bool { model.windowLayout == .compact }
  /// The agent, where another one can go on with the chat, then what the page adds.
  var bar: AnyView? {
    let options = transcript.agentOptions
    guard compose?.start == nil, !options.isEmpty, model.canContinueChats else { return compose?.bar }
    return AnyView(HStack(spacing: Scale.sp6) {
      ContinueChip(agentName: agentName, options: options, chat: chat, session: session, model: model)
      compose?.bar
    })
  }
  var agentName: String { transcript.agentName(orOf: chat) }
  var agent: String { AgentChoice.agentLabel(agentName) }

  static let loadingCopy = "Loading the conversation…"
  static let emptyChatCopy = "The agent hasn't said anything yet. Type a message below to start."
  /// Over a transcript cut to its newest messages, as the web's `.chat-tx-note`.
  static let earlierTurnsNote = "Earlier turns are not shown here. Open the terminal for all of them."

  /// Its first read has not answered, and there is nothing to show meanwhile: the conversation's
  /// shape stands in, under a line that says so.
  var isLoadingConversation: Bool {
    compose?.start == nil && pending.isEmpty && Self.isLoading(transcript, loadError: $transcript.loadError)
  }

  static func isLoading(_ transcript: Transcript, loadError: (any Error)?) -> Bool {
    transcript.isAwaitingAnswer && transcript.messages.isEmpty && loadError == nil
  }

  /// What an empty conversation says: why its last read failed, why the read has no transcript (a
  /// miss, or one this Mac cannot open), that the transcript is on its way, or that nothing has
  /// been said yet.
  var emptyTranscriptCopy: String { Self.emptyCopy(transcript, loadError: $transcript.loadError) }

  static func emptyCopy(_ transcript: Transcript, loadError: (any Error)?) -> String {
    if let loadError { return loadError.localizedDescription }
    if !transcript.reason.isEmpty { return transcript.reason }
    return transcript.exists ? "Catching up…" : emptyChatCopy
  }

  var isCutToNewest: Bool { transcript.messages.count >= Transcript.readLimit }

  /// Replies the transcript has not shown yet: those sent from here, from the moment each is sent,
  /// and those the daemon holds.
  var pending: [OutboxEntry] { model.shownReplies(chat.id) }

  /// The chat shows the prompt held replies wait behind, with answers that work from here.
  var isAnswerableHere: Bool {
    openQuestion?.isAnswerable == true && model.capabilities.contains(.answerQuestions)
  }

  /// The columns' padding: a pane's own, else the web's, narrower in a one-pane window.
  var inset: (top: CGFloat, side: CGFloat, bottom: CGFloat, reply: CGFloat) {
    if let pad = compose?.inset { return (pad, pad, pad, pad) }
    return isOnePane ? (Scale.sp18, Scale.sp16, Scale.sp10, Scale.sp12) : (Scale.sp24, Scale.sp32, Scale.sp16, Scale.sp32)
  }

  /// "Answer" only where the typed words are the answer.
  var placeholder: String {
    // A question waiting asks for an answer, as the web's box does.
    chat.status == .question && !transcript.queuesReply(behind: openQuestion, agentName: agentName, replies: pending)
      || answering != nil
      ? "Answer \(agent)…" : compose?.placeholder ?? "Reply…"
  }

  var openQuestion: ChatQuestion? {
    chat.status == .question ? transcript.messages.last(where: { $0.question != nil })?.question : nil
  }

  var body: some View {
    transcriptBody
      .modifier(FindsNew(transcript: transcript, chat: chat, sessionID: session.id, router: model.router, openedAt: openedAt, since: $newSince))
      // Agent text is untrusted: its links open only when they are http, https or mailto.
      .environment(\.openURL, OpenURLAction { url in isSafeProseLink(url) ? .systemAction : .discarded })
      // Opening a chat puts the cursor in its message box, so the reader can type at once. Beside
      // a review page the page keeps the keyboard, for highlighting.
      .onChange(of: model.replyFocusRequest) { if compose == nil { isInputFocused = true } }
      .onChange(of: isInputFocused) { if isInputFocused { model.hasLeftReply = false } }
      .task(id: chat.id) {
        if compose != nil { return }
        if model.swappedChatID == chat.id {
          model.swappedChatID = nil
        } else if model.keepsKeyboardOnChatList {
          model.keepsKeyboardOnChatList = false
        } else {
          model.hasLeftReply = false
          isInputFocused = true
        }
      }
  }

  /// Escape in the reply box: the keyboard goes to the chat list, and letters are shortcuts.
  func leaveReply() {
    model.hasLeftReply = true
    if let leave { leave() } else { isInputFocused = false }
  }

  func pendingRow(_ entry: OutboxEntry, isAgentWorking: Bool) -> some View {
    PendingReplyRow(entry: entry, files: model.sentFiles.files(of: entry), isAnswerableHere: isAnswerableHere, isAgentWorking: isAgentWorking) { action in
      Task {
        await model.perform(action, on: entry.id, session: session, chatID: chat.id)
        isInputFocused = true
      }
    }
  }

  /// How many blocks a conversation opens with, and how many more come as the reader nears the first.
  static let page = 40
  static let earlier = 10

  /// The blocks to draw: from the first one drawn so far, or the newest page.
  func drawn(_ blocks: [TranscriptBlock]) -> ArraySlice<TranscriptBlock> {
    guard let firstDrawn, firstDrawn.chatID == chat.id else { return blocks.suffix(Self.page) }
    // Gone as only the newest messages are read: every block left came after it.
    return blocks[(blocks.firstIndex { $0.id == firstDrawn.block } ?? 0)...]
  }

  @ViewBuilder var transcriptBody: some View {
    let running = chat.status == .working
    let messages = kept.messages(transcript.messages, in: chat.id, isAway: isAway)
    let shown = TranscriptFolding.blocks(messages, role: chat.role)
    let drawn = drawn(shown)
    let own = TranscriptFolding.turns(shown).map(\.key)
    VStack(spacing: 0) {
      ScrollViewReader { proxy in
        ScrollView {
          // The blocks carry their own spacing, as the web's do. Never lazy: a lazy stack guesses the
          // heights of the rows out of sight, and with a row that opens and closes, as the folded work
          // does, SwiftUI can go on correcting its guesses without end, which hangs the app.
          VStack(alignment: .leading, spacing: 0) {
            PlaceKeeper(isAddingOver: isAddingEarlier, page: page).frame(height: 0)
            if isFirstChat, drawn.count == shown.count, !isLoadingConversation { StackCard(session: session, model: model) }
            if let start = compose?.start {
              start.empty
            } else if transcript.messages.isEmpty, pending.isEmpty, !isLoadingConversation {
              Text(emptyTranscriptCopy)
                .foregroundStyle(Palette.secondary)
                .padding(.top, 40)
                .frame(maxWidth: .infinity)
            }
            if isCutToNewest, drawn.count == shown.count {
              Text(Self.earlierTurnsNote)
                .font(.system(size: Scale.fsMini))
                .foregroundStyle(Palette.tertiary)
                .frame(maxWidth: .infinity)
                .padding(.bottom, Scale.sp18)
            }
            // `.chat-tx-stamp`: when the conversation began, over its first message.
            if drawn.count == shown.count, let stamp = TranscriptFolding.stamp(messages, now: now) {
              Text(stamp)
                .font(.system(size: Scale.fsMini, weight: .medium))
                .foregroundStyle(Palette.tertiary)
                .frame(maxWidth: .infinity)
                .padding(.bottom, Scale.sp18)
            }
            let liveWork = running ? shown.last.flatMap { if case .work = $0 { $0.id } else { nil } } : nil
            let firstNew = TranscriptFolding.firstNew(shown, since: newSince)
            let replies = ChatOutbox.placed(pending, among: shown)
            ForEach(drawn) { block in
              if block.id == firstNew, let newSince { NewPill(since: newSince, now: now) }
              ForEach(replies.above[block.id] ?? []) { pendingRow($0, isAgentWorking: running) }
              TranscriptBlockView(
                block: spoken(block), isLive: block.id == liveWork, now: now, files: sentFiles(block), isFound: block.id == found
              ) { quoteInReply($0) }
              .keepsPlace(of: block, in: page.own)
              .id(block.id)
            }
            let unanswered = replies.atEnd.isEmpty ? SignedOutAgent.unanswered(shown) : nil
            if let unanswered { SignedOutRow(model: model, session: session, chatID: chat.id, message: unanswered) }
            // At work before its next step shows, where that step will show.
            if running, unanswered == nil, liveWork == nil, !isLoadingConversation { WorkingRow(since: transcript.messages.last.flatMap(\.writtenAt)) }
            ForEach(replies.atEnd) { pendingRow($0, isAgentWorking: running) }
            if let compose { compose.trailing(send) }
            Color.clear.frame(height: own.count > 1 ? JumpButtons.room : 1).id("end")
          }
          .font(Typography.chat)
          // The web's reading column: long lines lose the eye on its way back to the next one.
          .frame(maxWidth: Metrics.chatColumnWidth, alignment: .leading)
          .frame(maxWidth: .infinity)
          // A one-pane window takes the web's phone padding (ChatTranscript.css, under 560px).
          .padding(.top, inset.top)
          .padding(.horizontal, inset.side)
          .padding(.bottom, inset.bottom)
          .coordinateSpace(.named(OwnMessagePlaces.space))
        }
        .overlay(alignment: .bottomTrailing) {
          if own.count > 1 { JumpButtons { jump(isNext: $0, own: own, among: shown, drawn: drawn, proxy: proxy) } }
        }
        .environment(\.readAgentTurns, AgentTurnsReader(model: model, sessionID: session.id, chatID: chat.id))
        .environment(\.rowResizing, resizing)
        .onAppear { resizing.watch(isAway: $isAway) { [page] in !page.isAtEnd } }
        .onDisappear { resizing.stop() }
        .overlay(alignment: .top) {
          if isLoadingConversation { ChatSkeleton().padding(.top, inset.top).padding(.horizontal, inset.side) }
        }
        .environment(\.bringFile) { bring($0, isAsked: $1) }
        // A chat opens at its newest turn and follows the turns that arrive, as the web's does.
        .defaultScrollAnchor(.top, for: .alignment)
        .defaultScrollAnchor(.bottom, for: .initialOffset)
        // The end stays in view as the conversation grows, unless the reader has left it.
        .defaultScrollAnchor(isAddingEarlier || isAway ? .top : .bottom, for: .sizeChanges)
        .modifier(StaysAtEnd(proxy: proxy, chatID: chat.id, arrivals: model.sentFiles.arrivals, page: page, isAway: $isAway))
        .onChange(of: drawn.first?.id, initial: true) { _, id in firstDrawn = id.map { (chat.id, $0) } }
        .onScrollGeometryChange(for: Bool.self, of: { $0.contentOffset.y < $0.containerSize.height * 1.5 }) { isNearTop = $1 }
        .task(id: isNearTop ? drawn.first?.id : nil) {
          guard isNearTop, drawn.startIndex > 0 else { return }
          isAddingEarlier = true
          firstDrawn = (chat.id, shown[max(0, drawn.startIndex - Self.earlier)].id)
          try? await Task.sleep(for: .milliseconds(100))
          isAddingEarlier = false
        }
        .onChange(of: transcript.messages, initial: true) {
          model.sentFiles.settle(TranscriptFolding.turns(TranscriptFolding.blocks(transcript.messages, role: chat.role)), in: chat.id)
        }
        // Not their number, which stays the same once the read has as many as it asks for.
        .onChange(of: transcript.messages) { if !isAway { proxy.scrollTo("end", anchor: .bottom) } }
        .onChange(of: pending.count) {
          isAway = false
          page.own.last = nil
          proxy.scrollTo("end", anchor: .bottom)
        }
        .tracksReplies(
          transcript, sessionID: session.id, chatID: chat.id, status: chat.status, model: model)
        .task(id: chat.id) {
          proxy.scrollTo("end", anchor: .bottom)
          // Once more after the first layout, which can come later than this.
          await Task.yield()
          proxy.scrollTo("end", anchor: .bottom)
        }
      }
      // The reply column: what the chat is doing, a docked question, then the reply box.
      VStack(alignment: .leading, spacing: Scale.sp10) {
        if compose == nil { SessionNotices(session: session, model: model) }
        if compose?.start == nil, let offer = ContinueOffer(transcript, agent: agent, now: now) {
          ContinueOfferView(offer: offer, agentName: agentName, chat: chat, session: session, model: model)
        }
        // The conversation's own last line says that the agent is working.
        if isLoadingConversation, !isSending {
          ActivityLine(text: Self.loadingCopy, isSpinning: true)
        } else if let activity = ChatActivity.of(status: chat.status, isSending: isSending, isRecorded: isRecorded), activity != .working {
          ActivityLine(text: activity.text(agent: agent), isSpinning: activity != .asleep)
        }
        if let q = openQuestion {
          QuestionDock(
            question: q, armed: armedAnswer, agent: agent, canAnswer: model.capabilities.contains(.answerQuestions),
            openTerminal: { model.detailTab = .terminal }, onType: { model.hasLeftReply = false }
          ) { answer in give(answer, to: q) }
          .id(q.asked)
          .disabled(isAnswering)
        }
        if let task = session.openTask(in: chat.id), compose == nil {
          // Its own field only where the reply box under it does not answer it.
          TaskDock(task: task, session: session, model: model, head: Text("Question"), isRepliedBelow: askedTask?.id == task.id).id(task.id)
        } else if compose == nil, openQuestion == nil, !isPromptHidden {
          OtherChatAsk(session: session, shownChatID: chat.id, model: model).id(chat.id)
        }
        compose?.above
        VStack(spacing: Scale.sp8) {
          ReplyBox(
            text: Binding(get: { draft }, set: { draft = $0 }), placeholder: placeholder, files: files, isSending: isSending,
            focus: $isInputFocused, bar: bar, barEnd: answersSwitch, showsSend: compose == nil, allowsFiles: compose?.start == nil,
            minHeight: compose == nil ? 128 : Scale.hComposeDesc, leave: compose == nil ? leaveReply : leave, takesStrayTyping: compose == nil, send: send)
          if let compose { composeSend(compose) }
        }
      }
      .frame(maxWidth: Scale.panelWChat)
      .frame(maxWidth: .infinity)
      .padding(.horizontal, inset.reply)
      .padding(.bottom, Scale.sp12)
    }
    .onDisappear { files.leave() }
  }

  /// To the person's message before what is on screen, or to the next, over all that agents wrote.
  func jump(isNext: Bool, own: [String], among shown: [TranscriptBlock], drawn: ArraySlice<TranscriptBlock>, proxy: ScrollViewProxy) {
    guard let step = page.own.step(own, pageTop: page.top, isAtEnd: page.isAtEnd, isNext: isNext) else { return }
    guard case .message(let id) = step else {
      page.own.last = nil
      isAway = false
      proxy.scrollTo("end", anchor: .bottom)
      return
    }
    page.own.last = id
    isAway = true
    found = id
    Task {
      if let at = shown.firstIndex(where: { $0.id == id }), at < drawn.startIndex {
        isAddingEarlier = true
        firstDrawn = (chat.id, shown[max(0, at - 1)].id)
        _ = await page.own.top(of: id)
        // The rows over it can still change their height.
        try? await Task.sleep(for: .milliseconds(50))
        isAddingEarlier = false
      }
      if let top = await page.own.top(of: id) { page.scroll(to: top - Scale.sp20) }
      isAway = !page.isAtEnd
      try? await Task.sleep(for: .seconds(1.2))
      if found == id { found = nil }
    }
  }

  /// A message without the paths and marks its files show as.
  func spoken(_ block: TranscriptBlock) -> TranscriptBlock {
    guard case .user(let key, let text) = block else { return block }
    return .user(key: key, text: model.sentFiles.words(ofTurn: key, text: text, in: chat.id))
  }

  func bring(_ file: ShownFile, isAsked: Bool) {
    model.sentFiles.bring(file, in: chat.id, sessionID: session.id, from: model.router.current, isAsked: isAsked)
  }

  func sentFiles(_ block: TranscriptBlock) -> [ShownFile] {
    guard case .user(let key, let text) = block else { return [] }
    return model.sentFiles.files(ofTurn: key, recorded: RecordedFiles(text).files, in: chat.id)
  }

  /// Recorded as the activity line counts it: the review page's chat once it has a row, a chat in
  /// the list once its transcript does.
  var isRecorded: Bool { compose.map { $0.start == nil } ?? transcript.exists }

  var readyFiles: Int { files.items.filter { if case .ready = $0.phase { true } else { false } }.count }

  /// The full-width Send under the box (ProofReplies.tsx `ProofSend`): what it will send, or
  /// that there is nothing yet.
  func composeSend(_ compose: ReplyCompose) -> some View {
    let label = compose.sendLabel(draft, readyFiles)
    let uploading = files.items.filter {
      switch $0.phase {
      case .queued, .uploading: true
      default: false
      }
    }.count
    let text =
      isSending ? "Sending…" : uploading > 0 ? "Uploading \(uploading == 1 ? "1 file" : "\(uploading) files")…" : label ?? "Nothing to send"
    return Button(text, action: send)
      .primaryButton(.large, isFullWidth: true)
      .disabled(label == nil || isSending || uploading > 0)
  }

  /// Quote in reply, as the web's: the reply's lines as a quote at the end of the draft, then the
  /// keyboard in the box.
  func quoteInReply(_ text: String) {
    let quoted = text.split(separator: "\n").filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }.map { "> \($0)" }
      .joined(separator: "\n")
    draft = (draft.isEmpty ? "" : draft + "\n") + quoted + "\n\n"
    isInputFocused = true
  }

  /// The answer a lone digit in the box names, which Return sends.
  var armedAnswer: Int? {
    guard compose == nil, model.capabilities.contains(.answerQuestions), files.items.isEmpty, let q = openQuestion else { return nil }
    return q.option(forDigit: draft)
  }

  func give(_ answer: QuestionAnswer, to q: ChatQuestion) {
    guard !isAnswering else { return }
    isAnswering = true
    Task {
      await model.submit(answer, to: q, session: session, chatID: chat.id)
      isAnswering = false
    }
  }

  /// Sends the words with the finished files: paths typed ahead of the words for an agent on this
  /// Mac, upload ids for one elsewhere. With `compose`, the message is what it composes from the
  /// words, and a chat with no row yet is recorded first.
  func send() {
    if let q = openQuestion, let picked = armedAnswer {
      draft = ""
      return give(.option(picked), to: q)
    }
    if sendAnswer() { return }
    // An answer that had to go as a message, for its files or its length, closes the task after it.
    let task = answering
    guard !isSending,
      let sending = model.sendReply(
        session: session, chatID: chat.id, transcript: transcript,
        compose: compose.map { compose in { compose.take($0) } }, record: compose?.start?.record,
        delivered: task.map { task in { _ = await model.answerTask(task, of: session, reply: HumanTask.sentAsMessage) } })
    else { return }
    // Only for the one message: left off, the next would leave the task open unnoticed.
    setAside = nil
    isSending = true
    Task {
      await sending.value
      isSending = false
    }
  }
}

/// The scroll view of a conversation, for what SwiftUI cannot ask it or tell it.
@MainActor final class ConversationPage {
  fileprivate(set) weak var scroll: NSScrollView?
  let own = OwnMessagePlaces()

  var top: CGFloat { scroll?.contentView.bounds.minY ?? 0 }
  var isAtEnd: Bool {
    guard let scroll, let page = scroll.documentView else { return true }
    return page.frame.height - scroll.contentView.bounds.maxY <= 96
  }

  func scroll(to top: CGFloat) {
    guard let scroll, let page = scroll.documentView else { return }
    let clip = scroll.contentView
    clip.scroll(to: NSPoint(x: clip.bounds.minX, y: min(max(0, top), max(0, page.frame.height - clip.bounds.height))))
    scroll.reflectScrolledClipView(clip)
  }
}

/// Keeps what is on screen where it is while blocks are added over it, which SwiftUI's own anchors do
/// not.
private struct PlaceKeeper: NSViewRepresentable {
  let isAddingOver: Bool
  let page: ConversationPage

  final class Marker: NSView {
    var isAddingOver = false
    var conversation: ConversationPage?
    private var height: CGFloat = 0
    private var sizes: NSObjectProtocol?

    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      if let sizes { NotificationCenter.default.removeObserver(sizes) }
      sizes = nil
      guard window != nil, let page = enclosingScrollView?.documentView else { return }
      conversation?.scroll = enclosingScrollView
      height = page.frame.height
      page.postsFrameChangedNotifications = true
      sizes = NotificationCenter.default.addObserver(forName: NSView.frameDidChangeNotification, object: page, queue: nil) { [weak self] _ in
        MainActor.assumeIsolated { self?.keep() }
      }
    }

    private func keep() {
      guard let scroll = enclosingScrollView, let page = scroll.documentView else { return }
      let grown = page.frame.height - height
      height = page.frame.height
      guard isAddingOver, grown > 0 else { return }
      let now = scroll.contentView.bounds.origin
      scroll.contentView.scroll(to: NSPoint(x: now.x, y: now.y + grown))
      scroll.reflectScrolledClipView(scroll.contentView)
    }
  }

  func makeNSView(context: Context) -> Marker {
    let marker = Marker()
    marker.conversation = page
    return marker
  }
  func updateNSView(_ marker: Marker, context: Context) { marker.isAddingOver = isAddingOver }
}

/// Keeps the end of the conversation above the reply column as that grows and shrinks, as with a
/// quote put in the box, for a reader who is at the end. One who has scrolled up stays there.
private struct StaysAtEnd: ViewModifier {
  let proxy: ScrollViewProxy
  /// Another chat opens at its end.
  let chatID: String
  /// Changes as files from other devices come, whose rows then grow or shrink.
  let arrivals: Int
  let page: ConversationPage
  @Binding var isAway: Bool
  @State private var isScrolling = false

  func body(content: Content) -> some View {
    content
      // Read from the person's own scroll, and not from every change of the page, which grows by itself.
      .onScrollPhaseChange { before, now, context in
        isScrolling = now == .tracking || now == .interacting || now == .decelerating
        if isScrolling { page.own.last = nil }
        if isScrolling, Self.isAway(context.geometry) { isAway = true }
        guard now == .idle, before != .animating else { return }
        isAway = Self.isAway(context.geometry)
      }
      // Before it ends too: a message that came meanwhile would take them back to the end.
      .onScrollGeometryChange(for: Bool.self, of: Self.isAway) { if isScrolling, $1 { isAway = true } }
      .onChange(of: chatID) {
        isAway = false
        page.own.last = nil
      }
      .onChange(of: arrivals) { stay() }
      .onScrollGeometryChange(for: CGFloat.self, of: \.containerSize.height) { _, _ in stay() }
  }

  nonisolated private static func isAway(_ page: ScrollGeometry) -> Bool {
    page.contentSize.height - page.visibleRect.maxY > 96
  }

  private func stay() {
    guard !isAway else { return }
    proxy.scrollTo("end", anchor: .bottom)
    // Once more when the page has its new length.
    Task { proxy.scrollTo("end", anchor: .bottom) }
  }
}

/// `.chat-live`: the line over the reply box, with the sparkle turning while something happens.
struct ActivityLine: View {
  let text: String
  let isSpinning: Bool

  var body: some View {
    HStack(spacing: Scale.sp6) {
      if isSpinning { SpinningIcon(name: .sparkle, size: Scale.iconLg, color: Palette.secondary) }
      Text(text)
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.secondary)
    .accessibilityElement(children: .combine)
    .accessibilityLabel("Chat activity: \(text)")
  }
}

/// "Working for 12s", counting, before the agent's next step shows.
struct WorkingRow: View {
  let since: Date?
  @Dependency(\.date) var date

  var body: some View {
    HStack(spacing: Scale.sp3) {
      SpinningIcon(name: .sparkle, size: Scale.iconSm, color: Token.chatText3).padding(Scale.sp3)
      CountingText(size: Scale.fsRegular, color: Token.chatText3) { TranscriptFolding.workingLabel(since: since, now: date.now) }
    }
    .padding(.vertical, Scale.sp2)
    .padding(.bottom, Scale.sp16)
  }
}

/// A question the agent waits on, docked over the reply box (QuestionDock.tsx `.chat-qbox`): who is
/// waiting and why, the question, then its answers, one to a line.
struct QuestionDock: View {
  let question: ChatQuestion
  /// The answer the digit in the reply box names, which Return sends.
  var armed: Int?
  /// The agent's name, as the dock's first line gives it.
  var agent = "The agent"
  let canAnswer: Bool
  /// Opens the chat's terminal, where a menu the app cannot answer is picked.
  var openTerminal: (() -> Void)?
  /// Its own field took the keyboard.
  var onType: () -> Void = {}
  let answer: (QuestionAnswer) -> Void
  @FocusState var isTypingWords: Bool
  @Environment(\.isAnswerBoxed) var isBoxed
  @State var ticked: Set<Int>
  @State var words = ""
  /// When the agent refuses its own request, from what the prompt last showed.
  @State var deadline: Date?

  init(
    question: ChatQuestion, armed: Int? = nil, agent: String = "The agent", canAnswer: Bool, openTerminal: (() -> Void)? = nil,
    onType: @escaping () -> Void = {}, answer: @escaping (QuestionAnswer) -> Void
  ) {
    self.question = question
    self.armed = armed
    self.agent = agent
    self.canAnswer = canAnswer
    self.openTerminal = openTerminal
    self.onType = onType
    self.answer = answer
    _ticked = State(initialValue: Set(question.selectedOptionIndexes))
  }

  var pickable: Bool { canAnswer && question.isAnswerable }

  /// What is asked about: a plan reads as the agent's prose, a command or a change as it is.
  @ViewBuilder var detail: some View {
    if question.isPlan {
      MarkdownText(text: question.detail)
    } else {
      Text(question.detail)
        .font(.system(size: Scale.fsMini, design: .monospaced))
        .foregroundStyle(Palette.body)
        .textSelection(.enabled)
    }
  }

  /// dockLabel: the line over a permission, whose answers are Allow and Deny; a plain question
  /// speaks for itself, so it has none.
  var label: String? {
    guard question.isPermission else { return nil }
    return question.isPlan ? "\(agent) has a plan ready" : "\(agent) needs your permission"
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      if let label {
        HStack(spacing: Scale.sp6) {
          // A Catch up card's own line has the mark.
          if isBoxed { StatusGlyph(kind: .answer) }
          Text(label)
        }
        .font(.system(size: Scale.fsMini, weight: .medium))
        .foregroundStyle(Token.link)
        .padding(.bottom, Scale.sp6)
      }
      if !question.title.isEmpty, !question.isPlan {
        Text(question.title)
          .font(
            question.isTitleALabel ? .system(size: Scale.fsSmall, weight: .medium) : .system(size: isBoxed ? Scale.fsRegular : Scale.fs18, weight: .semibold))
          .foregroundStyle(question.isTitleALabel ? Palette.secondary : Token.text)
          .padding(.bottom, question.isTitleALabel ? Scale.sp4 : Scale.sp8)
      }
      if !question.caution.text.isEmpty { caution(question.caution.text) }
      if question.isDetailTruncated {
        hint(question.isPlan ? "Only a part is shown." : "Only the end is shown.", opens: "Read it all in the terminal").padding(.bottom, Scale.sp6)
      }
      if question.isPlan, question.detail.isEmpty {
        // Grok writes its plan as a message, and its prompt holds none of it.
        Text("The plan is in the chat.")
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.tertiary)
          .padding(.bottom, Scale.sp6)
      }
      if !question.detail.isEmpty {
        ScrollView {
          detail
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.vertical, Scale.sp10)
            .padding(.horizontal, Scale.sp12)
        }
        .frame(maxHeight: Scale.sp48 * (question.isPlan ? 7 : 5))
        .fixedSize(horizontal: false, vertical: true)
        .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.codeBg))
        .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.codeRing, lineWidth: 0.5))
        .padding(.bottom, Scale.sp10)
      }
      if !question.text.isEmpty {
        Text(LocalizedStringKey(question.text))
          .font(.system(size: isBoxed || question.isPermission ? Scale.fsRegular : Scale.fs18, weight: question.isPermission ? .regular : .semibold))
          .foregroundStyle(Token.text)
          .fixedSize(horizontal: false, vertical: true)
          .padding(.bottom, Scale.sp10)
      }
      if question.isMultiSelect {
        choices
      } else {
        AnswerOptions(options: question.options, digits: pickable ? ChatQuestion.maxDigit : 0, armed: armed) { answer(.option($0)) }
          .disabled(!pickable)
        if question.hasFreeText { freeText { answer(.text($0)) }.padding(.top, Scale.sp6) }
      }
      if let deadline { TimeLeft(deadline: deadline, agent: agent).padding(.top, Scale.sp10) }
      if canAnswer && !question.isAnswerable {
        hint("\(agent) asked in its terminal menu, so pick the answer there.", opens: "Open the terminal").padding(.top, Scale.sp10)
      }
      if !canAnswer {
        hint("Sign in to answer from the app, or answer in the terminal.").padding(.top, Scale.sp10)
      }
    }
    .answerBox()
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Question")
    .onChange(of: question.caution.secondsLeft, initial: true) { _, left in
      deadline = left.map { Date(timeIntervalSinceNow: Double($0)) }
    }
  }

  /// `.chat-qbox-caution`: something to weigh before answering, which is not an error.
  func caution(_ text: String) -> some View {
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp6) {
      Image(web: .info, size: Scale.iconMd).foregroundStyle(Token.orange)
        .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + Scale.fsSmall * 0.35 }
      Text(text).foregroundStyle(Palette.body).fixedSize(horizontal: false, vertical: true)
    }
    .font(.system(size: Scale.fsSmall))
    .accessibilityElement(children: .combine)
    .padding(.bottom, Scale.sp10)
  }

  /// `.chat-qbox-hint`, ending in a link to the terminal where `opens` names one.
  func hint(_ text: String, opens: String? = nil) -> some View {
    FlowLayout(spacing: Scale.sp4) {
      Text(text).foregroundStyle(Palette.secondary)
      if let opens, let openTerminal {
        Button(opens, action: openTerminal).buttonStyle(.plain).foregroundStyle(Token.link).linkCursor()
      }
    }
    .font(.system(size: Scale.fsMini))
  }

  /// A box per option, the menu's free-text row, and one action that sends them together.
  var choices: some View {
    VStack(alignment: .leading, spacing: Scale.sp6) {
      ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
        Toggle(option, isOn: Binding(
          get: { ticked.contains(i) },
          set: { on in if on { ticked.insert(i) } else { ticked.remove(i) } }))
          .toggleStyle(.checkbox)
          .font(.system(size: Scale.fsSmall))
          .foregroundStyle(Token.text)
          .disabled(!pickable)
      }
      HStack(spacing: Scale.sp6) {
        if question.hasFreeText { wordsField }
        Button("Submit") {
          answer(.choices(ticked.sorted(), text: typed))
        }
        .primaryButton()
        .disabled(!pickable || (ticked.isEmpty && typed.isEmpty))
      }
    }
  }

  /// Words someone typed in the terminal are theirs: shown, never replaced.
  var typedElsewhere: Bool { !question.freeText.isEmpty }
  var typed: String { typedElsewhere ? "" : words.trimmingCharacters(in: .whitespacesAndNewlines) }

  /// The web's `.chat-qbox-text`: a 32pt field on the chip border, the accent's while it has focus.
  var wordsField: some View {
    TextField(question.isPlan ? "Say what to change" : "Type something", text: typedElsewhere ? .constant(question.freeText) : $words)
      .textFieldStyle(.plain)
      .font(.system(size: Scale.fsSmall))
      .foregroundStyle(typedElsewhere ? Palette.secondary : Token.text)
      .padding(.horizontal, Scale.sp12)
      .frame(height: Scale.hCtlLg)
      .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.chipBorder, lineWidth: 1))
      .disabled(!pickable || typedElsewhere)
      .focused($isTypingWords)
      .onChange(of: isTypingWords) { if isTypingWords { onType() } }
  }

  func freeText(_ send: @escaping (String) -> Void) -> some View {
    HStack(spacing: Scale.sp6) {
      wordsField.onSubmit { if !typed.isEmpty { send(typed) } }
      if !typed.isEmpty { Button("Send answer") { send(typed) }.primaryButton(.large).disabled(!pickable) }
    }
  }
}

/// Counts down to the moment the agent refuses its own request.
private struct TimeLeft: View {
  let deadline: Date
  let agent: String

  var body: some View {
    TimelineView(.periodic(from: .now, by: 1)) { at in
      let left = Int(deadline.timeIntervalSince(at.date).rounded(.up))
      Text(left > 0 ? "\(agent) refuses this by itself in \(QuestionCaution.clock(left))" : "\(agent) is refusing this now")
        .monospacedDigit()
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.secondary)
  }
}

/// The New chat card: the first message for a new agent in this session.
/// A new chat, as the web's composer lays it out: the session it joins and "New chat" above, the
/// first message to the agent, the agent, model and effort as pills, then where it runs and Start
/// chat.
struct NewChatView: View {
  let session: Session
  @Binding var message: String
  let start: (String, AgentChoice) -> Void
  /// In its own window the title bar names it and closes it, so the dialog's heading goes.
  var isInWindow = false
  @Dependency(\.backend) var router
  @SharedReader(.machines) var machines
  @State var agent = AgentChoice()
  @State var agents: [String] = []
  @State var models: [AgentModel] = []
  @Environment(\.dismiss) var dismiss

  var machineID: String { session.daemonID.isEmpty ? "local" : session.daemonID }
  var machineName: String { machines.first { $0.id == session.daemonID }?.hostname ?? "this computer" }
  var agentName: String {
    AgentChoice.agentLabel(agent.agent.isEmpty ? (session.agentName.isEmpty ? (agents.first ?? "") : session.agentName) : agent.agent)
  }

  /// The dialog's heading: the session it starts in, then New chat, and its close button.
  var heading: some View {
    HStack(spacing: 8) {
      Text(session.displayTitle)
        .font(Typography.tab)
        .foregroundStyle(Palette.body)
        .lineLimit(1)
        .truncationMode(.tail)
        .padding(.horizontal, 10)
        .frame(height: 26)
        .background(RoundedRectangle(cornerRadius: 12).fill(Palette.chipFill))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Palette.chipBorder, lineWidth: 1))
        // The session's name gives way first when the row is short of room.
        .layoutPriority(-1)
      Image(web: .caretR, size: 12).foregroundStyle(Palette.tertiary)
      Text("New chat").font(Typography.crumb).foregroundStyle(Palette.title)
      Spacer()
      Button { dismiss() } label: { Label("Close", web: .x) }
        .roundItem()
        .keyboardShortcut(.cancelAction)
        .help("Close")
    }
    .padding(.leading, 16)
    .padding(.trailing, 10)
    .padding(.top, 12)
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      if isInWindow { CloseOnEscape { dismiss() } } else { heading }
      GrowingField(
        label: "First message to the agent", text: $message, prompt: "Ask \(agentName) to…", promptColor: Palette.tertiary, size: 18,
        color: Palette.title, lines: 4...12
      )
      .startsLineOnShiftReturn()
      .frame(minHeight: 110, alignment: .topLeading)
      .padding(.horizontal, 20)
      .padding(.top, 18)
      AgentPills(choice: $agent, agents: agents, models: models, fallbackAgent: session.agentName)
        .padding(.horizontal, 16)
        .padding(.top, 8)
      HStack(spacing: 12) {
        Text("Works in this session’s copy of the project, on \(machineName).")
          .font(Typography.row)
          .foregroundStyle(Palette.secondary)
          .lineLimit(2)
        Spacer()
        Button("Start chat") {
          start(message.trimmingCharacters(in: .whitespacesAndNewlines), agent)
          dismiss()
        }
        .keyboardShortcut(.defaultAction)
        .primaryButton()
      }
      .padding(16)
    }
    .frame(width: 640)
    .background(Palette.content)
    .task {
      // Unread agents still leave the session's own, which the chat starts on.
      agents = (try? await router.current.agents(machineID: machineID)) ?? [session.agentName].filter { !$0.isEmpty }
      // A chat starts on the session's agent unless another is chosen.
      if agent.agent.isEmpty, agents.contains(session.agentName) { agent.agent = session.agentName }
    }
    .task(id: agent.agent) {
      let name = agent.agent.isEmpty ? (session.agentName.isEmpty ? "claude" : session.agentName) : agent.agent
      models = (try? await router.current.agentModels(machineID: machineID, agent: name)) ?? []
    }
  }
}

/// An agent's message: paragraphs and list items with inline markdown, headings, quotes, tables,
/// and code in monospaced, horizontally scrolling blocks.
struct MarkdownText: View {
  let text: String

  var body: some View {
    let blocks = MarkdownBlock.parse(text)
    VStack(alignment: .leading, spacing: 0) {
      ForEach(Array(blocks.enumerated()), id: \.offset) { at, block in
        self.block(block).padding(.top, at == 0 ? 0 : Self.gap(after: blocks[at - 1], before: block))
      }
    }
    // The web's prose: relaxed leading and `--text-2`, so a long reply parses line by line.
    .lineSpacing(Metrics.chatLineSpacing)
    .tracking(-0.1)
    .foregroundStyle(Palette.body)
    .textSelection(.enabled)
  }

  /// The web's margins between blocks: list items 4 apart, 12 after a list, else a paragraph's 16.
  static func gap(after previous: MarkdownBlock, before next: MarkdownBlock) -> CGFloat {
    switch (previous, next) {
    case (.listItem, .listItem): Scale.sp4
    case (.listItem, _), (.code, _), (.quote, _), (.table, _): Scale.sp12
    default: Metrics.chatBlockGap
    }
  }

  @ViewBuilder func block(_ block: MarkdownBlock) -> some View {
    switch block {
    case .paragraph(let p):
      inline(p)
    case .heading(let level, let h):
      inline(h).font(level <= 2 ? Typography.chatHeading : Typography.chat.weight(.semibold))
    case .listItem(let marker, let item):
      // The web's list indent: the marker ends 6pt before the text, 24pt in.
      HStack(alignment: .firstTextBaseline, spacing: Scale.sp6) {
        Text(marker).monospacedDigit().frame(width: Scale.sp18, alignment: .trailing)
        inline(item)
      }
    case .quote(let q):
      inline(q)
        .foregroundStyle(Palette.secondary)
        .padding(.leading, 10)
        .overlay(alignment: .leading) { Rectangle().fill(Palette.tertiary).frame(width: 3) }
    case .code(_, let code):
      CodeBlock(code: code)
    case .table(let header, let alignments, let rows):
      table(header: header, alignments: alignments, rows: rows)
    }
  }

  /// The web's `.chat-prose table`: small text in ruled cells, its long cells wrapping to fit the column.
  func table(header: [String], alignments: [MarkdownBlock.TableAlignment], rows: [[String]]) -> some View {
    Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
      tableRule(columns: header.count)
      tableRow(header, alignments: alignments).fontWeight(.semibold)
      tableRule(columns: header.count)
      ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
        tableRow(row, alignments: alignments)
        tableRule(columns: header.count)
      }
    }
    .font(.system(size: Scale.fsSmall))
    .lineSpacing(0)
    .fixedSize(horizontal: false, vertical: true)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  /// A row of cells between vertical rules, which the grid stretches to the row's height.
  func tableRow(_ cells: [String], alignments: [MarkdownBlock.TableAlignment]) -> some View {
    GridRow {
      ForEach(Array(cells.enumerated()), id: \.offset) { column, cell in
        let alignment = Self.alignment(alignments[column])
        Rectangle().fill(Token.border2).frame(width: 1).gridCellUnsizedAxes(.vertical)
        inline(cell)
          .multilineTextAlignment(alignment.text)
          .padding(.vertical, Scale.sp4)
          .padding(.horizontal, Scale.sp10)
          .gridColumnAlignment(alignment.column)
      }
      Rectangle().fill(Token.border2).frame(width: 1).gridCellUnsizedAxes(.vertical)
    }
  }

  /// A horizontal rule across every cell and the rules between them.
  func tableRule(columns: Int) -> some View {
    GridRow {
      Rectangle().fill(Token.border2).frame(height: 1).gridCellUnsizedAxes(.horizontal).gridCellColumns(columns * 2 + 1)
    }
  }

  static func alignment(_ a: MarkdownBlock.TableAlignment) -> (text: TextAlignment, column: HorizontalAlignment) {
    switch a {
    case .leading: (.leading, .leading)
    case .center: (.center, .center)
    case .trailing: (.trailing, .trailing)
    }
  }

  /// Inline markdown, its code as the web's chip: monospaced a little smaller, on the code fill.
  func inline(_ s: String) -> Text {
    var attributed = (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)))
      ?? AttributedString(s)
    for run in attributed.runs where run.inlinePresentationIntent?.contains(.code) == true {
      attributed[run.range].font = .system(size: Scale.fsRegular * 0.9375, design: .monospaced)
      attributed[run.range].backgroundColor = Token.codeBg
    }
    return Text(attributed)
  }
}
