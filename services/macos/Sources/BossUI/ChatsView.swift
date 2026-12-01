import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// A session's chats: a narrow list beside the selected chat's transcript and reply box.
struct ChatsView: View {
  let session: Session
  @Bindable var model: AppModel
  @SharedReader var list: ChatList
  @Environment(\.openWindow) var openWindow
  @AppStorage("chatListWidth") var chatListWidth = ColumnRange.chatList.initial

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _list = SharedReader(.chats(session.id))
  }

  var selected: Chat? {
    list.chats.first { $0.id == model.selectedChatID } ?? list.defaultChat
  }

  /// Each chat's name as the web's lists give it: a run's chats by stage, numbered.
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
          transcript.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
      }
    }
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
      if list.chats.isEmpty {
        Text($list.isLoading ? "Loading chats…" : "No chats yet")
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
                RenameField(initial: chat.title, placeholder: "Chat title") { title in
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
                ChatListRow(chat: chat, title: names[chat.id] ?? chat.title, isSelected: isOn)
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
        .focusEffectDisabled()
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
        Menu {
          Picker("Chat", selection: Binding(get: { selected?.id }, set: { model.selectedChatID = $0 })) {
            ForEach(list.newestFirst) { chat in Text(labels[chat.id] ?? chat.title).tag(Optional(chat.id)) }
          }
          .pickerStyle(.inline)
          if let chat = selected {
            Divider()
            chatMenu(chat)
          }
        } label: {
          if let chat = selected { ChatRow(chat: chat, title: labels[chat.id] ?? chat.title) } else { Text("No chats yet") }
        }
        .menuStyle(.borderlessButton)
        .fixedSize(horizontal: false, vertical: true)
        }
        Spacer()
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
    model.selectedChatID = chats[min(max(at + step, 0), chats.count - 1)].id
    return .handled
  }

  @ViewBuilder func chatMenu(_ chat: Chat) -> some View {
    Button("Rename chat…") { model.renamingChatID = chat.id }
    if model.capabilities.contains(.stopChats) {
      Button("Stop agent…") { model.askStopChat(session, chat) }
    }
    Button("Delete chat…", role: .destructive) { model.askDeleteChat(session, chat) }
  }

  @ViewBuilder var offlineNotice: some View {
    if list.isDaemonOffline {
      Label("Daemon offline — waiting to reconnect", web: .info)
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
  @ViewBuilder var transcript: some View {
    if model.detailTab == .terminal {
      TerminalPane(session: session, model: model)
    } else if let chat = selected {
      TranscriptView(session: session, chat: chat, model: model).id(chat.id)
    } else {
      EmptyState(title: "No chats yet", message: "Start a chat to talk to an agent in this session.")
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
  var isSelected = false
  @State var isHovered = false

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      HStack(spacing: Scale.sp8) {
        Text(title)
          .font(Typography.row.weight(.medium))
          .foregroundStyle(Token.text)
          .lineLimit(1)
        Spacer(minLength: Scale.sp8)
        HStack(spacing: Scale.sp4) {
          if chat.status == .working { ProgressView().controlSize(.mini) }
          // A chat with no live status has stopped, as the web's pill says.
          Text(chat.status == .unknown ? "Stopped" : chat.status.label)
        }
        .font(Typography.rowSecondary.weight(.medium))
        .foregroundStyle(tone)
        .padding(.horizontal, Scale.sp8)
        .frame(height: 20)
        .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(Palette.chipFill))
        .fixedSize()
      }
      if !chat.preview.isEmpty {
        Text(chat.preview)
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
      }
    }
    .padding(.vertical, Scale.sp8)
    .padding(.horizontal, Scale.sp10)
    .frame(maxWidth: .infinity, alignment: .leading)
    .background(
      RoundedRectangle(cornerRadius: Scale.rControl).fill(isSelected ? Token.active : isHovered ? Token.hover : .clear))
    .contentShape(Rectangle())
    .onHover { isHovered = $0 }
    .padding(.bottom, Scale.sp2)
    .accessibilityElement(children: .combine)
  }

  /// The pill's text colour by what the status asks of the reader.
  var tone: Color {
    switch chat.status {
    case .question: .bossWarning
    case .working: .bossInfo
    case .limited: .bossDanger
    default: Palette.secondary
    }
  }
}

/// The conversation: messages, tool steps folded to one line each, any open question as
/// buttons, and the reply box.
struct TranscriptView: View {
  let session: Session
  let chat: Chat
  let model: AppModel
  @SharedReader var transcript: Transcript
  /// The app's clock, so a fixed design time reaches "Working for" in previews and snapshots.
  @Dependency(\.date.now) var now
  /// The chat's unsent reply, kept on the model per chat.
  var draft: String {
    get { model.replyDrafts[chat.id, default: ""] }
    nonmutating set { model.replyDrafts[chat.id] = newValue.isEmpty ? nil : newValue }
  }
  @State var files: ReplyFiles
  @State var isSending = false
  @FocusState var isInputFocused: Bool

  init(session: Session, chat: Chat, model: AppModel) {
    self.session = session
    self.chat = chat
    self.model = model
    _transcript = SharedReader(.transcript(session.id, chat.id))
    _files = State(initialValue: ReplyFiles(model: model, sessionID: session.id, chatID: chat.id))
  }

  var openQuestion: ChatQuestion? {
    chat.status == .question ? transcript.messages.last(where: { $0.question != nil })?.question : nil
  }

  var body: some View {
    transcriptBody
      // Agent text is untrusted: its links open only when they are http, https or mailto.
      .environment(\.openURL, OpenURLAction { url in isSafeProseLink(url) ? .systemAction : .discarded })
      // Opening a chat puts the cursor in its message box, so the reader can type at once.
      .onChange(of: model.replyFocusRequest) { isInputFocused = true }
      .task(id: chat.id) {
        if model.keepsKeyboardOnChatList {
          model.keepsKeyboardOnChatList = false
        } else {
          isInputFocused = true
        }
      }
  }

  @ViewBuilder var transcriptBody: some View {
    VStack(spacing: 0) {
      ScrollViewReader { proxy in
        ScrollView {
          // The blocks carry their own spacing, as the web's do.
          LazyVStack(alignment: .leading, spacing: 0) {
            if transcript.messages.isEmpty {
              Text(transcript.exists ? "Catching up…" : "The agent hasn't said anything yet. Type a message below to start.")
                .foregroundStyle(Palette.secondary)
                .padding(.top, 40)
                .frame(maxWidth: .infinity)
            }
            let running = chat.status == .working
            let shown = TranscriptFolding.blocks(transcript.messages, role: chat.role, running: running)
            let liveWork = running ? shown.last { if case .work = $0 { true } else { false } }?.id : nil
            ForEach(shown) { block in
              TranscriptBlockView(block: block, isLive: block.id == liveWork, now: now) { quoteInReply($0) }.id(block.id)
            }
            Color.clear.frame(height: 1).id("end")
          }
          // The chat list's size, so a conversation reads at the size of the chats beside it.
          .font(Typography.chat)
          // The web's reading column: long lines lose the eye on its way back to the next one.
          .frame(maxWidth: Metrics.chatColumnWidth, alignment: .leading)
          .frame(maxWidth: .infinity)
          .padding(Metrics.listInset)
        }
        .onChange(of: transcript.messages.count) { proxy.scrollTo("end", anchor: .bottom) }
      }
      // The reply column: what the chat is doing, a docked question, then the reply box.
      VStack(alignment: .leading, spacing: Scale.sp10) {
        if let activity = ChatActivity.of(status: chat.status, isSending: isSending, isRecorded: transcript.exists) {
          ActivityLine(text: activity.text(agent: AgentChoice.agentLabel(chat.agentName)), isSpinning: activity != .asleep)
        }
        if let q = openQuestion {
          QuestionDock(question: q, agent: AgentChoice.agentLabel(chat.agentName), canAnswer: model.capabilities.contains(.answerQuestions)) {
            answer in model.answer(q, answer, session: session, chatID: chat.id)
          }
          .id(q.id)
        }
        ReplyBox(text: Binding(get: { draft }, set: { draft = $0 }), files: files, isSending: isSending, focus: $isInputFocused, send: send)
      }
      .frame(maxWidth: Scale.panelWChat)
      .frame(maxWidth: .infinity)
      .padding(.horizontal, Scale.sp32)
      .padding(.bottom, Scale.sp12)
    }
    .onDisappear { files.close() }
  }

  /// Quote in reply, as the web's: the reply's lines as a quote at the end of the draft, then the
  /// keyboard in the box.
  func quoteInReply(_ text: String) {
    let quoted = text.split(separator: "\n").filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }.map { "> \($0)" }
      .joined(separator: "\n")
    draft = (draft.isEmpty ? "" : draft + "\n") + quoted + "\n\n"
    isInputFocused = true
  }

  /// Sends the words with the finished files: paths typed ahead of the words for an agent on this
  /// Mac, upload ids for one elsewhere.
  func send() {
    let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !files.isUploading, !isSending else { return }
    let taken = files.take()
    let ready = taken.compactMap { if case .ready(let v) = $0.phase { v } else { nil } }
    guard !text.isEmpty || !ready.isEmpty else { return }
    draft = ""
    isSending = true
    let message = files.sendsPaths ? LocalAttachments.message(paths: ready, text: text) : text
    let uploads = files.sendsPaths ? [] : ready
    Task {
      // A failed send gives the words and files back, unless new words were typed meanwhile.
      if await !model.send(message, session: session, chatID: chat.id, uploadIDs: uploads) {
        if draft.isEmpty { draft = text }
        files.putBack(taken)
      }
      isSending = false
    }
  }
}

/// `.chat-live`: the line over the reply box, with the sparkle turning while something happens.
struct ActivityLine: View {
  let text: String
  let isSpinning: Bool
  @State var angle = 0.0
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  var body: some View {
    HStack(spacing: Scale.sp6) {
      if isSpinning {
        Image(web: .sparkle, size: Scale.iconLg)
          .rotationEffect(.degrees(angle))
          .onAppear {
            guard !reduceMotion else { return }
            withAnimation(.linear(duration: 1.2).repeatForever(autoreverses: false)) { angle = 360 }
          }
      }
      Text(text)
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.secondary)
    .accessibilityElement(children: .combine)
    .accessibilityLabel("Chat activity: \(text)")
  }
}

/// A question the agent waits on, docked over the reply box (QuestionDock.tsx `.chat-qbox`): the
/// accent's soft fill under a border mixed from it, who is waiting and why, the question, then its
/// answers as outlined buttons.
struct QuestionDock: View {
  let question: ChatQuestion
  /// The agent's name, as the dock's first line gives it.
  var agent = "The agent"
  let canAnswer: Bool
  let answer: (QuestionAnswer) -> Void
  @State var ticked: Set<Int>
  @State var words = ""

  init(question: ChatQuestion, agent: String = "The agent", canAnswer: Bool, answer: @escaping (QuestionAnswer) -> Void) {
    self.question = question
    self.agent = agent
    self.canAnswer = canAnswer
    self.answer = answer
    _ticked = State(initialValue: Set(question.selectedOptionIndexes))
  }

  var pickable: Bool { canAnswer && question.isAnswerable }

  /// dockLabel: who is waiting, and on what.
  var label: String { question.isPermission ? "\(agent) needs your permission" : "\(agent) is waiting for your answer" }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      HStack(spacing: Scale.sp6) {
        StatusGlyph(kind: .answer)
        Text(label)
      }
      .font(.system(size: Scale.fsMini, weight: .medium))
      .foregroundStyle(Token.link)
      .padding(.bottom, Scale.sp6)
      if !question.title.isEmpty {
        Text(question.title)
          .font(.system(size: Scale.fsRegular, weight: .semibold))
          .foregroundStyle(Token.text)
          .padding(.bottom, Scale.sp8)
      }
      if question.isDetailTruncated {
        warn("The top of this command was cut off in the terminal capture. Read it in full in the terminal before approving.")
      }
      if !question.detail.isEmpty {
        ScrollView {
          Text(question.detail)
            .font(.system(size: Scale.fsMini, design: .monospaced))
            .foregroundStyle(Palette.body)
            .textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.vertical, Scale.sp10)
            .padding(.horizontal, Scale.sp12)
        }
        .frame(maxHeight: Scale.sp48 * 5)
        .fixedSize(horizontal: false, vertical: true)
        .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.codeBg))
        .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.codeRing, lineWidth: 0.5))
        .padding(.bottom, Scale.sp10)
      }
      if !question.warning.isEmpty { warn(question.warning) }
      if !question.text.isEmpty {
        Text(LocalizedStringKey(question.text))
          .font(.system(size: Scale.fsRegular))
          .foregroundStyle(Token.text)
          .padding(.bottom, Scale.sp10)
      }
      if question.isMultiSelect {
        choices
      } else {
        FlowLayout(spacing: Scale.sp6) { optionButtons }
        if question.hasFreeText { freeText { answer(.text($0)) }.padding(.top, Scale.sp6) }
      }
      if canAnswer && !question.isAnswerable {
        hint("\(agent) asked in its terminal menu, so pick the answer there.")
      }
      if !canAnswer {
        hint("Sign in to answer from the app, or answer in the terminal.")
      }
    }
    .padding(.vertical, Scale.sp12)
    .padding(.horizontal, Scale.sp14)
    .frame(maxWidth: .infinity, alignment: .leading)
    .background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(Palette.accentSoft))
    .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.accent.opacity(0.45), lineWidth: 1))
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Question")
  }

  func warn(_ text: String) -> some View {
    Text(text).font(.system(size: Scale.fsMini)).foregroundStyle(Token.red).padding(.bottom, Scale.sp10)
  }

  func hint(_ text: String) -> some View {
    Text(text).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).padding(.top, Scale.sp10)
  }

  var optionButtons: some View {
    ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
      Button(option) { answer(.option(i)) }.secondaryButton().disabled(!pickable)
    }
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
    TextField("Type something", text: typedElsewhere ? .constant(question.freeText) : $words)
      .textFieldStyle(.plain)
      .font(.system(size: Scale.fsSmall))
      .foregroundStyle(typedElsewhere ? Palette.secondary : Token.text)
      .padding(.horizontal, Scale.sp12)
      .frame(height: Scale.hCtlLg)
      .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.chipBorder, lineWidth: 1))
      .disabled(!pickable || typedElsewhere)
  }

  func freeText(_ send: @escaping (String) -> Void) -> some View {
    HStack(spacing: Scale.sp6) {
      wordsField.onSubmit { if !typed.isEmpty { send(typed) } }
      Button("Answer") { send(typed) }.primaryButton().disabled(!pickable || typed.isEmpty)
    }
  }
}

/// The New chat card: the first message for a new agent in this session.
/// A new chat, as the web's composer lays it out: the session it joins and "New chat" above, the
/// first message to the agent, the agent, model and effort as pills, then where it runs and Start
/// chat.
struct NewChatView: View {
  let session: Session
  let start: (String, AgentChoice) -> Void
  /// In its own window the title bar names it and closes it, so the dialog's heading goes.
  var isInWindow = false
  @Dependency(\.backend) var router
  @SharedReader(.machines) var machines
  @State var message = ""
  @State var agent = AgentChoice()
  @State var agents: [String] = []
  @State var models: [AgentModel] = []
  @Environment(\.dismiss) var dismiss

  var machineID: String { session.daemonID.isEmpty ? "local" : session.daemonID }
  var machineName: String { machines.first { $0.id == session.daemonID }?.hostname ?? "this machine" }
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
      TextField(
        "First message to the agent", text: $message,
        prompt: Text("Ask \(agentName) to…").foregroundStyle(Palette.tertiary), axis: .vertical
      )
      .textFieldStyle(.plain)
      .font(Typography.composeMessage)
      .foregroundStyle(Palette.title)
      .lineLimit(4...12)
      .frame(minHeight: 110, alignment: .topLeading)
      .padding(.horizontal, 20)
      .padding(.top, 18)
      AgentPills(choice: $agent, agents: agents, models: models, fallbackAgent: session.agentName)
        .padding(.horizontal, 16)
        .padding(.top, 8)
      HStack(spacing: 12) {
        Text("Runs in this session’s worktree on \(machineName), on its branch.")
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
      agents = (try? await router.current.agents(machineID: machineID)) ?? []
      // A chat starts on the session's agent unless another is chosen.
      if agent.agent.isEmpty, agents.contains(session.agentName) { agent.agent = session.agentName }
    }
    .task(id: agent.agent) {
      let name = agent.agent.isEmpty ? (session.agentName.isEmpty ? "claude" : session.agentName) : agent.agent
      models = (try? await router.current.agentModels(machineID: machineID, agent: name)) ?? []
    }
  }
}

/// An agent's message: paragraphs and list items with inline markdown, headings, quotes, and code
/// in monospaced, horizontally scrolling blocks.
struct MarkdownText: View {
  let text: String

  var body: some View {
    VStack(alignment: .leading, spacing: Metrics.chatBlockGap) {
      ForEach(Array(MarkdownBlock.parse(text).enumerated()), id: \.offset) { _, block in
        switch block {
        case .paragraph(let p):
          inline(p)
        case .heading(let level, let h):
          inline(h).font(level <= 2 ? Typography.chatHeading : Typography.chat.weight(.semibold))
        case .listItem(let marker, let item):
          HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text(marker).foregroundStyle(Palette.secondary).monospacedDigit()
            inline(item)
          }
        case .quote(let q):
          inline(q)
            .foregroundStyle(Palette.secondary)
            .padding(.leading, 10)
            .overlay(alignment: .leading) { Rectangle().fill(Palette.tertiary).frame(width: 3) }
        case .code(_, let code):
          ScrollView(.horizontal) {
            Text(verbatim: code)
              .font(Typography.chatMono)
              .textSelection(.enabled)
              .padding(10)
          }
          .frame(maxWidth: .infinity, alignment: .leading)
          .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(Palette.title.opacity(0.05)))
        }
      }
    }
    // The web's prose: relaxed leading and `--text-2`, so a long reply parses line by line.
    .lineSpacing(Metrics.chatLineSpacing)
    .foregroundStyle(Palette.body)
    .textSelection(.enabled)
  }

  func inline(_ s: String) -> Text {
    let attributed = (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)))
      ?? AttributedString(s)
    return Text(attributed)
  }
}
