import BossApp
import BossClient
import BossCore
import Dependencies
import PhotosUI
import Sharing
import SwiftUI
import UniformTypeIdentifiers

/// A conversation: the messages, the agent's work folded to a line, any question it waits on, and
/// the reply box on glass over the foot. With `compose` it is the review page's chat.
struct ChatScreen: View {
  let session: Session
  let chat: Chat
  let model: AppModel
  /// The session's work began in this chat, which so says what its pull request builds on.
  let isFirstChat: Bool
  var compose: ReplyCompose?
  @SharedReader var transcript: Transcript
  @Dependency(\.date.now) var now
  /// Kept by the model, so files picked here are there when the person comes back to the chat.
  let files: ReplyFiles
  @State private var isSending = false
  /// The reader has scrolled up, so nothing new may move the page under them.
  @State private var isAway = false
  @State private var kept = KeptEarlier()
  /// The first block drawn. Earlier ones are laid out as the reader nears them: a long chat's all at
  /// once would hold up its opening.
  @State private var firstDrawn: (chatID: String, block: String)?
  @State private var isAddingEarlier = false
  @State private var isNearTop = false
  static let page = 10
  @State private var pageEnd = PageEnd()
  @State private var resizing = RowResizing()
  /// The message a jump just went to.
  @State private var found: TranscriptBlock.ID?
  /// Counts the times the bars over the page's end changed height.
  @State private var roomChanges = 0
  @FocusState private var isFocused: Bool
  /// An answer is being typed on a card over the reply box: only that card stays over the keyboard.
  @State private var isAnsweringQuestion = false
  @State private var isAnsweringTask = false
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @Environment(\.scenePhase) private var phase
  @SharedReader(.machines) private var machines
  /// The files of messages held from this screen, for taking one back.
  @State private var heldFiles: [UUID: [ReplyFiles.Item]] = [:]
  /// The task the person said the message they are writing is not about.
  @State private var setAside: String?
  /// The message to send again once the person has signed in to the agent it found signed out.
  @State private var signingIn: UnansweredMessage?

  init(session: Session, chat: Chat, model: AppModel, isFirstChat: Bool = false, compose: ReplyCompose? = nil) {
    self.isFirstChat = isFirstChat
    self.session = session
    self.chat = chat
    self.model = model
    self.compose = compose
    // A chat with no row yet has no transcript to read.
    _transcript =
      compose?.record == nil
      ? SharedReader(.transcript(session.id, chat.id)) : SharedReader(value: Transcript(messages: [], exists: false))
    files = model.replyFiles(for: session, chatID: chat.id)
  }

  var isUnderTerminal: Bool {
    guard compose == nil, model.selectedSessionID == session.id, case .terminal = model.sessionPlace else { return false }
    return true
  }

  var draft: String {
    get { model.replyDrafts[chat.id, default: ""] }
    nonmutating set { model.replyDrafts[chat.id] = newValue.isEmpty ? nil : newValue }
  }
  var agentName: String { transcript.agentName(orOf: chat) }
  var agent: String { AgentChoice.agentLabel(agentName) }
  var pending: [OutboxEntry] { model.outbox[chat.id] ?? [] }
  var held: [HeldMessage] { model.held(in: chat.id) }
  var isRecorded: Bool { compose.map { $0.record == nil } ?? transcript.exists }
  var openQuestion: ChatQuestion? {
    chat.status == .question ? transcript.messages.last(where: { $0.question != nil })?.question : nil
  }

  /// Words sent while a permission waits go after it, so only other questions ask for an answer.
  var isAskingForWords: Bool { chat.status == .question && !isPromptHidden && openQuestion?.isPermission != true }

  /// The agent waits on something only its terminal shows: no question came with the chat, and
  /// either its last words ask nothing or a message is held behind a prompt. The chat has to say so.
  var isPromptHidden: Bool {
    guard openQuestion == nil, transcript.exists, !transcript.isAwaitingAnswer else { return false }
    return held.contains { $0.needsTerminal(asking: openQuestion) } || chat.status == .question && !transcript.asksInWords
  }
  /// The task the words in the reply box can answer, and whether they will.
  var askedTask: HumanTask? {
    guard compose == nil, model.capabilities.contains(.answerQuestions) else { return nil }
    return session.taskForReply(in: chat.id, isPrompted: openQuestion != nil || isPromptHidden)
  }
  var answering: HumanTask? { askedTask.flatMap { $0.id == setAside ? nil : $0 } }

  /// The session's computer, when its key changed since this iPhone confirmed it.
  var untrusted: DeviceList.Device? { model.devices?.untrusted(session.daemonID) }

  static func trustWords(_ d: DeviceList.Device, _ machines: [Machine]) -> (why: String, action: String) {
    let name = d.quotedName(machines)
    return d.trust == .changed
      ? ("\(name) has a different key than the one this iPhone confirmed, so files can’t go to it.", "Check \(name)…")
      : ("\(name) has a new key. Check it once before files go to it.", "Check \(name)…")
  }

  /// The way past what refused the files, when that is about trust between the two devices.
  var fileFix: ReplyFix? {
    let why = files.failures
    let trust = [SealedAttachCustodyError.daemonUnconfirmed, .daemonKeyChanged].map(\.localizedDescription)
    if let d = untrusted, why.contains(where: trust.contains) {
      let words = Self.trustWords(d, machines)
      return ReplyFix(why: words.why, action: words.action) {
        Keyboard.close()
        model.confirmingComputer = d
      }
    }
    if why.contains(AttachUploadChannel.approvalRequiredMessage) {
      return ReplyFix(why: AttachUploadChannel.approvalRequiredMessage, action: "Open Security & access") {
        Keyboard.close()
        model.requestedSettingsPage = .security
      }
    }
    return nil
  }

  var emptyCopy: String {
    if let error = $transcript.loadError { return error.localizedDescription }
    if transcript.isAwaitingAnswer { return "Loading the conversation…" }
    if !transcript.reason.isEmpty { return transcript.reason }
    return transcript.exists ? "Catching up…" : "The agent hasn’t said anything yet. Type a message below to start."
  }

  /// The blocks to draw: from the first one drawn so far, or the newest page.
  func drawn(_ blocks: [TranscriptBlock]) -> ArraySlice<TranscriptBlock> {
    guard let firstDrawn, firstDrawn.chatID == chat.id else { return blocks.suffix(Self.page) }
    // Gone as only the newest messages are read: every block left came after it.
    return blocks[(blocks.firstIndex { $0.id == firstDrawn.block } ?? 0)...]
  }

  var body: some View { page.closesKeyboard() }

  @ViewBuilder var page: some View {
    let running = chat.status == .working
    // None goes under a finger, nor on the way to the end, either.
    let shown = kept.messages(transcript.messages, in: chat.id, isAway: isAway || pageEnd.isMoving || pageEnd.isArriving)
    let blocks = TranscriptFolding.blocks(shown, role: chat.role)
    let drawn = drawn(blocks)
    let own = TranscriptFolding.turns(blocks).map(\.key)
    ScrollViewReader { proxy in
      addingEarlier(ScrollView { messages(blocks, drawn) }, blocks, drawn)
      .environment(\.bringFile, FileBringer(model: model, sessionID: session.id, chatID: chat.id))
      .environment(\.readAgentTurns, AgentTurnsReader(model: model, sessionID: session.id, chatID: chat.id))
      .environment(\.rowResizing, resizing)
      .onAppear { resizing.watch(isAway: $isAway) { [pageEnd] in pageEnd.isShort } }
      .onDisappear { resizing.stop() }
      .scrollDismissesKeyboard(.interactively)
      .defaultScrollAnchor(.top, for: .alignment)
      .defaultScrollAnchor(.bottom, for: .initialOffset)
      // At once too: a held message can go while its chat is closed.
      .onChange(of: transcript.messages, initial: true) {
        model.sentFiles.settle(TranscriptFolding.turns(blocks), in: chat.id)
        let kept = ChatOutbox.reconcile(pending, with: transcript.messages)
        if kept != pending { model.outbox[chat.id] = kept }
      }
      .onChange(of: transcript.messages.count) { old, _ in
        // The first messages open the page at its end by themselves.
        if !isAway, old > 0 { moving { proxy.scrollTo("end", anchor: .bottom) } }
      }
      // Read as a finger's scroll ends, and not from every change of the page.
      .onScrollPhaseChange { old, new, context in
        if new == .interacting { pageEnd.own.last = nil }
        guard new == .decelerating || new == .idle else { return }
        isAway = Self.isShort(context.geometry) && (isAway || old == .interacting || old == .decelerating)
      }
      // Under the finger too: a message that came meanwhile would take them back to the end.
      .onScrollGeometryChange(for: Bool.self, of: Self.isShort) { if pageEnd.isMoving, $1 { isAway = true } }
      .overlay(alignment: .bottomTrailing) {
        HStack(spacing: Scale.sp8) {
          if own.count > 1, !isFocused { JumpButtons { jump(isNext: $0, own: own, among: blocks, drawn: drawn) } }
          if isAway {
            GlassIconButton(icon: .down, label: "Jump to the latest", action: toLatest)
              .transition(reduceMotion ? .opacity : .scale(scale: 0.6).combined(with: .opacity))
          }
        }
        .padding(.horizontal, Scale.sp12)
        .padding(.bottom, Scale.sp8)
      }
      .animation(.snappy(duration: 0.25), value: isAway)
      .onChange(of: pending.count + held.count) {
        isAway = false
        pageEnd.own.last = nil
        moving { proxy.scrollTo("end", anchor: .bottom) }
      }
      // The keyboard, more lines or a question over the reply box took room from the end of the chat.
      .onScrollGeometryChange(for: CGFloat.self, of: { $0.contentInsets.bottom }) { old, new in
        guard new != old, old > 0, isFocused || !isAway else { return }
        if new > old { moving { proxy.scrollTo("end", anchor: .bottom) } }
        roomChanges += 1
      }
      // Once more when it has settled: the page can grow while the scroll above is on its way.
      .task(id: roomChanges) {
        guard roomChanges > 0 else { return }
        do { try await Task.sleep(for: .milliseconds(450)) } catch { return }
        if isFocused || !isAway { moving { proxy.scrollTo("end", anchor: .bottom) } }
      }
    }
    // Not a safeAreaBar: iOS moves the whole page out of place when the box in one takes focus and
    // words together, as Quote in reply does. So the page's fade behind the foot is drawn here.
    .scrollEdgeEffectHidden(true, for: .bottom)
    .safeAreaInset(edge: .bottom, spacing: 0) { foot.background { FootFade() } }
    .safeProseLinks()
    // Here and not on its row, which goes as soon as the chat moves on.
    .phoneSheet(item: $signingIn, detents: [.large]) { SignedOutSheet(model: model, session: session, chatID: chat.id, message: $0.text) }
    .findsUntrustedComputer(model, when: !files.failures.isEmpty)
    // The computer was confirmed, so the files it refused go now.
    .onChange(of: untrusted) { old, new in if old != nil, new == nil { files.retry() } }
    .onChange(of: model.replyFocusRequest) { isFocused = true }
    // Sent here from another app.
    .onChange(of: model.filesForChat[chat.id], initial: true) {
      guard files.canAttach, let sent = model.filesForChat.removeValue(forKey: chat.id) else { return }
      files.add(sent)
      $isFocused.takeOnceShown()
    }
    // The agent finished while the person had its chat open.
    .sensoryFeedback(trigger: chat.status) { old, new in
      old == .working && new == .idle && phase == .active && model.selectedSessionID == session.id && !isUnderTerminal ? .success : nil
    }
    .onDisappear { files.leave() }
  }

  func toLatest() {
    pageEnd.own.last = nil
    isAway = false
    pageEnd.scroll()
  }

  /// To the person's message before what is on screen, or to the next, over all that agents wrote.
  func jump(isNext: Bool, own: [String], among blocks: [TranscriptBlock], drawn: ArraySlice<TranscriptBlock>) {
    guard let step = pageEnd.own.step(own, pageTop: pageEnd.top, isAtEnd: !pageEnd.isShort, isNext: isNext) else { return }
    guard case .message(let id) = step else { return toLatest() }
    pageEnd.own.last = id
    isAway = true
    found = id
    Task {
      if let at = blocks.firstIndex(where: { $0.id == id }), at < drawn.startIndex {
        isAddingEarlier = true
        firstDrawn = (chat.id, blocks[max(0, at - 1)].id)
        _ = await pageEnd.own.top(of: id)
        // The rows over it can still change their height.
        try? await Task.sleep(for: .milliseconds(50))
        isAddingEarlier = false
      }
      if let top = await pageEnd.own.top(of: id) { pageEnd.scroll(to: top - Scale.sp12) }
      try? await Task.sleep(for: .milliseconds(450))
      // Once more when it should be there: near the top of the page, rows were added over it on the way.
      if pageEnd.own.last == id, !pageEnd.isMoving, let top = pageEnd.own.tops[id] { pageEnd.scroll(to: top - Scale.sp12, isAnimated: false) }
      isAway = pageEnd.isShort
      try? await Task.sleep(for: .milliseconds(750))
      if found == id { found = nil }
    }
  }

  /// The page shows less than its end. The container's height leaves out the bars over the page,
  /// which the offset counts.
  nonisolated private static func isShort(_ page: ScrollGeometry) -> Bool {
    page.contentOffset.y + page.contentInsets.top + page.containerSize.height < page.contentSize.height - 160
  }

  /// Adds the page before the first block drawn as the reader nears it.
  func addingEarlier(_ page: some View, _ blocks: [TranscriptBlock], _ drawn: ArraySlice<TranscriptBlock>) -> some View {
    page
      // The end stays in view as it grows, unless the reader has left it.
      .defaultScrollAnchor(isAddingEarlier || isAway ? .top : .bottom, for: .sizeChanges)
      .onChange(of: drawn.first?.id, initial: true) { _, id in firstDrawn = id.map { (chat.id, $0) } }
      .onScrollGeometryChange(for: Bool.self, of: { $0.contentOffset.y < $0.containerSize.height * 1.5 }) { isNearTop = $1 }
      .task(id: isNearTop ? drawn.first?.id : nil) {
        guard isNearTop, drawn.startIndex > 0 else { return }
        isAddingEarlier = true
        firstDrawn = (chat.id, blocks[max(0, drawn.startIndex - Self.page)].id)
        try? await Task.sleep(for: .milliseconds(100))
        isAddingEarlier = false
      }
      // The chat opens at its end: a page that starts empty would open at its top.
      .id(blocks.isEmpty)
  }

  /// Not lazy: a lazy stack guesses the heights over the screen, and the page jumps as it learns them.
  func messages(_ blocks: [TranscriptBlock], _ drawn: ArraySlice<TranscriptBlock>) -> some View {
    VStack(alignment: .leading, spacing: 0) {
      PlaceKeeper(isAddingOver: isAddingEarlier, end: pageEnd).frame(height: 0)
      if isFirstChat, drawn.count == blocks.count, !transcript.isAwaitingAnswer { StackCard(session: session, model: model) }
      if transcript.messages.isEmpty, pending.isEmpty, held.isEmpty {
        Text(compose?.empty ?? emptyCopy).font(Face.body).foregroundStyle(Palette.secondary).multilineTextAlignment(.center)
          .padding(.vertical, Scale.sp32).frame(maxWidth: .infinity)
      }
      if drawn.count == blocks.count, !transcript.isAwaitingAnswer {
        if transcript.messages.count >= Transcript.readLimit { stamp("Earlier turns are not shown here. Open the terminal for all of them.") }
        if let at = TranscriptFolding.stamp(kept.shown, now: now) { stamp(at) }
      }
      let live = chat.status == .working ? blocks.last.flatMap { if case .work = $0 { $0.id } else { nil } } : nil
      let replies = ChatOutbox.placed(pending, among: blocks)
      ForEach(drawn) { b in
        ForEach(replies.above[b.id] ?? []) { UserBubble(text: $0.text, files: model.sentFiles.files(of: $0.id)) }
        BlockView(block: b, isLive: b.id == live, now: now, files: files(of: b), isFound: b.id == found, copy: model.copy, quote: quote).equatable()
          .keepsPlace(of: b, in: pageEnd.own).id(b.id)
      }
      ForEach(replies.atEnd) { UserBubble(text: $0.text, files: model.sentFiles.files(of: $0.id)) }
      let unanswered = model.capabilities.contains(.machineContent) ? UnansweredMessage.text(in: blocks, hasUnsent: !replies.atEnd.isEmpty || !held.isEmpty) : nil
      if let unanswered { SignedOutRow { signingIn = UnansweredMessage(text: unanswered) } }
      if chat.status == .working, live == nil, unanswered == nil {
        WorkingLine(label: TranscriptFolding.workingLabel(since: askedAt, now: now))
      }
      waiting
      if let compose { compose.trailing(send) }
      Color.clear.frame(height: TranscriptFolding.turns(blocks).count > 1 ? JumpButtons.room : Scale.sp16).id("end")
    }
    .padding(.horizontal, Phone.gutter)
    .padding(.top, Scale.sp12)
    .frame(maxWidth: Scale.panelWChat)
    .frame(maxWidth: .infinity)
    .coordinateSpace(.named(OwnMessagePlaces.space))
  }

  /// When the person asked for the work that has no step to show yet. No time after the agent's own
  /// words: those can be from an earlier turn, until the new one is read.
  var askedAt: Date? {
    guard pending.isEmpty, let last = transcript.messages.last, last.role == .user else { return nil }
    return TranscriptFolding.time(last.timestamp)
  }

  /// What the person sent that has to wait to go.
  @ViewBuilder var waiting: some View {
    ForEach(held) { m in
      let reason = m.waitingFor(agent: agent, machine: machines.first { $0.id == session.daemonID }?.hostname ?? "")
      let takeBack: (() -> Void)? = m.isComposed ? nil : { edit(m) }
      HeldBubble(text: m.text, files: model.sentFiles.files(of: m.id), reason: reason, edit: takeBack) {
        model.dropHeld(m.id)
        model.sentFiles.forget(m.id)
      }
    }
  }

  func files(of block: TranscriptBlock) -> [ShownFile] {
    guard case .user(let key, let text) = block else { return [] }
    return model.sentFiles.files(ofTurn: key, recorded: RecordedFiles(text).files, in: chat.id)
  }

  func stamp(_ text: String) -> some View {
    Text(text).font(Face.miniMedium).foregroundStyle(Palette.tertiary).multilineTextAlignment(.center)
      .frame(maxWidth: .infinity).padding(.bottom, Scale.sp18)
  }

  var foot: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if compose == nil, !isFocused { SessionNotices(session: session, model: model) }
      if compose?.record == nil, !isAnsweringQuestion, !isAnsweringTask, let offer = ContinueOffer(transcript, agent: agent, now: now) {
        ContinueOfferCard(offer: offer, agentName: agentName, chat: chat, session: session, model: model)
      }
      // Work shows at the end of the chat, and in the Stop button.
      if let a = ChatActivity.of(status: chat.status, isSending: isSending, isRecorded: isRecorded), a != .working {
        HStack(spacing: Scale.sp6) {
          if a != .asleep { Spinner(name: .sparkle, size: Scale.iconLg) }
          Text(a.text(agent: agent))
        }
        .font(Face.mini)
        .foregroundStyle(Palette.secondary)
        .padding(.leading, Scale.sp10)
        .accessibilityElement(children: .combine)
      }
      if let q = openQuestion {
        QuestionCard(question: q, agent: agent, canAnswer: model.capabilities.contains(.answerQuestions),
          words: model.draft(.answer(chatID: chat.id, questionID: q.id)), isMakingRoom: isFocused || isAnsweringTask, isAnswering: $isAnsweringQuestion) {
          model.go(.terminal(chatID: chat.id))
        } answer: {
          Keyboard.close()
          return await model.submit($0, to: q, session: session, chatID: chat.id)
        }
        // Not its id, which moves on each second for a prompt that counts down.
        .id(q.asked)
      }
      if let task = session.openTask(in: chat.id), !isFocused, !isAnsweringQuestion {
        TaskCard(task: task, session: session, model: model, isUnderQuestion: openQuestion != nil, isRepliedBelow: askedTask?.id == task.id, isAnswering: $isAnsweringTask).id(task.id)
      } else if compose == nil, !isFocused, openQuestion == nil, !isPromptHidden, session.openTask(in: chat.id) == nil {
        OtherChatAsk(session: session, shownChatID: chat.id, model: model, isAnswering: $isAnsweringTask).id(chat.id)
      }
      if isPromptHidden {
        HiddenPromptCard(agent: agent, isHolding: held.contains { $0.reason == .prompt }) { model.go(.terminal(chatID: chat.id)) }
      }
      if let notice = compose?.notice { notice }
      if !isAnsweringQuestion, !isAnsweringTask { replying }
    }
    .padding(.horizontal, Scale.sp10)
    .padding(.top, Scale.sp8)
    .padding(.bottom, Scale.sp8)
  }

  @ViewBuilder var replying: some View {
    if compose == nil { NextSteps(session: session, model: model) }
    if let task = askedTask, isFocused || !draft.isEmpty || !files.items.isEmpty {
      AnswersLine(title: task.title, isOn: Binding(get: { setAside != task.id }, set: { setAside = $0 ? nil : task.id }))
    }
    if isFocused, compose?.record == nil, !transcript.agentOptions.isEmpty, model.canContinueChats {
      ContinueChip(agentName: agentName, options: transcript.agentOptions, chat: chat, session: session, model: model)
    }
    ReplyBar(
      text: Binding(get: { draft }, set: { draft = $0 }),
      placeholder: isAskingForWords || answering != nil ? "Answer \(agent)…" : compose?.placeholder ?? "Reply…",
      files: files, isSending: isSending, allowsFiles: compose?.record == nil,
      hasMore: compose?.hasReplies ?? false, fix: fileFix, focus: $isFocused, fail: { model.banner = AppModel.Banner(text: $0, isError: true) },
      stop: chat.status == .working && model.capabilities.contains(.stopChats) ? { model.askStopChat(session, chat) } : nil, send: send)
  }

  func quote(_ text: String) {
    let quoted = text.split(separator: "\n").filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }.map { "> \($0)" }.joined(separator: "\n")
    draft = (draft.isEmpty ? "" : draft + "\n") + quoted + "\n\n"
    isFocused = true
  }

  /// Takes a held message back into the reply box, with its files while they are still here.
  func edit(_ m: HeldMessage) {
    model.dropHeld(m.id)
    model.sentFiles.forget(m.id)
    draft = [m.text, draft].filter { !$0.isEmpty }.joined(separator: "\n\n")
    if let kept = heldFiles.removeValue(forKey: m.id) { files.putBack(kept) }
    isFocused = true
  }

  /// Sends the words with the finished uploads. One that cannot go yet waits in the chat, as does
  /// anything sent after it. A failed send gives both back, unless new words were typed meanwhile.
  func send() {
    let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !files.isUploading, !isSending else { return }
    let taken = files.take()
    let ready = taken.compactMap { if case .ready(let v) = $0.phase { v } else { nil } }
    // A marked photo's notes go under the words.
    let typed = ([text] + taken.compactMap { $0.marked?.words }).filter { !$0.isEmpty }.joined(separator: "\n\n")
    let composed = compose?.take(typed) ?? (message: typed, files: [], giveBack: {})
    guard !composed.message.isEmpty || !ready.isEmpty else { return }
    Keyboard.close()
    draft = ""
    isSending = true
    let task = answering
    // Only for the one message: left off, the next would leave the task open unnoticed.
    setAside = nil
    if let task, HumanTask.isAnswer(composed.message, hasFiles: !ready.isEmpty) {
      let words = composed.message
      Task {
        let isTaken = await model.answerTask(task, of: session, reply: words)
        isSending = false
        guard isTaken != true else { return }
        if draft.isEmpty { draft = text }
        // Somebody closed it first: the words go as an ordinary message.
        if isTaken == false, draft == text {
          setAside = task.id
          send()
        }
      }
      return
    }
    let message = files.sendsPaths ? LocalAttachments.message(paths: ready, text: composed.message) : composed.message
    let uploads = files.sendsPaths ? [] : ready
    let record = compose?.record
    let entry = OutboxEntry(text: message, hasFiles: !uploads.isEmpty || !composed.files.isEmpty, messages: transcript.messages)
    let chatID = chat.id
    if !files.sendsPaths { model.sentFiles.keep(taken.map(\.url) + composed.files, of: entry.id, words: message, chatID: chatID) }
    let ahead = held.last?.reason
    if ahead == nil { model.outbox[chatID, default: []].append(entry) }
    Task {
      var isReady = await record?() ?? true
      var uploads = uploads
      if isReady, !composed.files.isEmpty {
        let more = await files.upload(composed.files) { model.banner = AppModel.Banner(text: $0, isError: true) }
        if let more { uploads += more } else { isReady = false }
      }
      var outcome = AppModel.Delivery.failed
      if isReady, let ahead {
        outcome = .waits(ahead)
      } else if isReady {
        outcome = await model.deliver(message, session: session, chatID: chatID, uploadIDs: uploads)
      }
      if outcome == .sent {
        model.outbox[chatID] = ChatOutbox.sent(model.outbox[chatID] ?? [], entry: entry.id)
      } else {
        model.outbox[chatID]?.removeAll { $0.id == entry.id }
      }
      if case .waits(let reason) = outcome {
        if !taken.isEmpty { heldFiles[entry.id] = taken }
        model.hold(
          HeldMessage(
            entry: entry, sessionID: session.id, chatID: chatID, uploadIDs: uploads, isComposed: message != text, heldAt: Date(), reason: reason))
      } else if outcome == .failed {
        model.sentFiles.forget(entry.id)
        if draft.isEmpty { draft = text }
        files.putBack(taken)
        composed.giveBack()
      } else if let task {
        _ = await model.answerTask(task, of: session, reply: HumanTask.sentAsMessage)
      }
      isSending = false
    }
  }
}

/// The page fading out behind the question and reply box, from a little over them.
private struct FootFade: View {
  var body: some View {
    VStack(spacing: 0) {
      LinearGradient(colors: [Palette.content.opacity(0), Palette.content.opacity(0.9)], startPoint: .top, endPoint: .bottom)
        .frame(height: Scale.sp48)
      Palette.content.opacity(0.9)
    }
    .padding(.top, -Scale.sp16)
    .ignoresSafeArea(edges: .bottom)
    .allowsHitTesting(false)
    .accessibilityHidden(true)
  }
}

/// Scrolls a chat to its end at the scroll view itself: SwiftUI now and then drops a `scrollTo`, above
/// all while the page still coasts from a swipe, and says nothing.
@MainActor final class PageEnd {
  fileprivate(set) weak var page: UIScrollView?
  private var arriving: Task<Void, Never>?
  private(set) var isArriving = false
  /// A swipe has the page, or it still coasts from one.
  var isMoving: Bool { page.map { $0.isTracking || $0.isDecelerating } ?? false }
  let own = OwnMessagePlaces()

  /// The first line of the page under what covers its top.
  var top: CGFloat { page.map { $0.contentOffset.y + $0.adjustedContentInset.top } ?? 0 }
  var isShort: Bool {
    guard let page else { return false }
    return page.contentOffset.y + page.bounds.height - page.adjustedContentInset.bottom < page.contentSize.height - 160
  }

  /// To what is `top` under the start of the chat.
  func scroll(to top: CGFloat, isAnimated: Bool = true) {
    guard let page else { return }
    arriving?.cancel()
    isArriving = false
    let inset = page.adjustedContentInset
    let end = max(page.contentSize.height + inset.bottom - page.bounds.height, -inset.top)
    page.setContentOffset(
      CGPoint(x: page.contentOffset.x, y: min(max(top - inset.top, -inset.top), end)), animated: isAnimated && !UIAccessibility.isReduceMotionEnabled)
  }

  func scroll() {
    isArriving = true
    move(animated: !UIAccessibility.isReduceMotionEnabled)
    arriving?.cancel()
    // Once more when it should be there, as the chat can grow on the way. Not under a new swipe.
    arriving = Task {
      try? await Task.sleep(for: .milliseconds(450))
      guard !Task.isCancelled else { return }
      isArriving = false
      if !isMoving { move(animated: false) }
    }
  }

  private func move(animated: Bool) {
    guard let page else { return }
    let inset = page.adjustedContentInset
    let end = max(page.contentSize.height + inset.bottom - page.bounds.height, -inset.top)
    page.setContentOffset(CGPoint(x: page.contentOffset.x, y: end), animated: animated)
  }
}

/// Keeps what is on screen where it is while rows are added over it, also in the middle of a swipe,
/// which SwiftUI's own anchors do not.
private struct PlaceKeeper: UIViewRepresentable {
  let isAddingOver: Bool
  let end: PageEnd

  final class Marker: UIView {
    var isAddingOver = false
    var end: PageEnd?
    private var sizes: NSKeyValueObservation?

    override func didMoveToWindow() {
      super.didMoveToWindow()
      var above = superview
      while let view = above, !(view is UIScrollView) { above = view.superview }
      if let page = above as? UIScrollView { end?.page = page }
      sizes = (above as? UIScrollView)?.observe(\.contentSize, options: [.old, .new]) { [weak self] scroll, change in
        MainActor.assumeIsolated {
          guard let self, self.isAddingOver, let old = change.oldValue, let new = change.newValue, new.height > old.height else { return }
          scroll.contentOffset.y += new.height - old.height
        }
      }
    }
  }

  func makeUIView(context: Context) -> Marker {
    let marker = Marker()
    marker.end = end
    return marker
  }
  func updateUIView(_ marker: Marker, context: Context) { marker.isAddingOver = isAddingOver }
}

/// What the review page's chat adds to a conversation: the quotes being replied to, a notice, and
/// how one Send composes them with the typed words.
struct ReplyCompose {
  var trailing: (_ send: @escaping () -> Void) -> AnyView
  var notice: AnyView?
  var placeholder: String
  var empty: String?
  /// Quotes have replies, so Send works with nothing typed.
  var hasReplies: Bool
  /// The files go up as part of the send: a chat recorded by that send could not take them sooner.
  var take: (_ typed: String) -> (message: String, files: [URL], giveBack: () -> Void)
  /// The chat has no row yet: the step the first send takes to record it.
  var record: (() async -> Bool)?
}

/// What to do with the session's finished work, over the reply box: open its review page, and merge.
struct NextSteps: View {
  let session: Session
  let model: AppModel

  var body: some View {
    let canMerge = model.applies(.merge, to: session)
    if canMerge || model.mergeStage(of: session) != nil {
      GlassEffectContainer(spacing: Scale.sp8) {
        HStack(spacing: Scale.sp8) {
          if model.applies(.proof, to: session) {
            Button { model.turn(to: .proof) } label: { words("Review page", .proof) }
              .foregroundStyle(Palette.title)
              .glassEffect(.regular.interactive(), in: .capsule)
          }
          MergeButton(session: session, model: model)
          Spacer(minLength: 0)
        }
        .buttonStyle(.plain)
      }
    }
  }

  func words(_ text: String, _ icon: WebIconName) -> some View {
    HStack(spacing: Scale.sp6) {
      Image(web: icon, size: Scale.fs18)
      Text(text).font(Face.body.weight(.semibold)).fixedSize()
    }
    .padding(.horizontal, Scale.sp16)
    .frame(height: Phone.target)
    .contentShape(Capsule())
  }
}

/// What stops files from going, and the button that puts it right.
struct ReplyFix {
  let why: String
  let action: String
  let run: () -> Void
}

/// The reply box: the words, any picked files over them, the paperclip and the round send, on one
/// pane of glass that grows with the message.
struct ReplyBar: View {
  @Binding var text: String
  let placeholder: String
  let files: ReplyFiles
  let isSending: Bool
  let allowsFiles: Bool
  let hasMore: Bool
  /// Set while something the person can put right keeps files from going.
  var fix: ReplyFix?
  var focus: FocusState<Bool>.Binding
  /// Says why dictation could not start.
  let fail: (String) -> Void
  /// Stops the agent. Its button takes Send's place while there is nothing to send.
  var stop: (() -> Void)?
  let send: () -> Void
  @State private var isPickingFile = false
  @State private var isPickingPhoto = false
  @State private var isTakingPhoto = false
  @State private var photos: [PhotosPickerItem] = []
  @State private var dictation = Dictation()
  /// The attached photo being marked up.
  @State private var marking: Marking?
  @Environment(\.scenePhase) private var phase

  private struct Marking: Identifiable {
    let id: UUID
    let picture: MarkedPicture
  }

  var hasReady: Bool { files.items.contains { if case .ready = $0.phase { true } else { false } } }
  var canSend: Bool {
    !isSending && !files.isUploading && (hasMore || hasReady || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
  }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      if !files.items.isEmpty {
        ScrollView(.horizontal, showsIndicators: false) {
          HStack(spacing: Scale.sp6) {
            ForEach(files.items) { i in
              AttachmentChip(item: i, markUp: MarkupDrawing.isPicture(i.url) ? { markUp(i) } : nil) { files.remove(i.id) }
            }
          }
        }
        .padding(.top, Scale.sp4)
        if !files.failures.isEmpty { failure }
      }
      if dictation.phase == .idle { reply } else { DictationBar(dictation: dictation, cancel: dictation.cancel, finish: keepWords) }
    }
    .padding(Scale.sp4)
    .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 26))
    .animation(.snappy(duration: 0.2), value: canSend)
    .moves(.snappy(duration: 0.25), value: dictation.phase)
    .onChange(of: phase) { if phase == .background, dictation.phase != .idle { keepWords() } }
    .onDisappear { dictation.cancel() }
    .fullScreenCover(item: $marking) { m in MarkupScreen(marked: m.picture) { files.replace(m.id, with: $0) } }
    .fileImporter(isPresented: $isPickingFile, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
      if case .success(let urls) = result { attach(urls.compactMap(PickedFile.copy)) }
    }
    .fullScreenCover(isPresented: $isTakingPhoto) { CameraScreen { attach([$0]) }.ignoresSafeArea() }
    .photosPicker(isPresented: $isPickingPhoto, selection: $photos, maxSelectionCount: 10)
    .onChange(of: photos) {
      let picked = photos
      guard !picked.isEmpty else { return }
      photos = []
      focus.takeOnceShown()
      Task {
        for item in picked {
          if let file = try? await item.loadTransferable(type: PickedPhoto.self) { files.add([file.url]) }
        }
      }
    }
  }

  /// Why files did not go, in full, over the button that helps.
  var failure: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      if let fix { ErrorNote(fix.why) } else { ForEach(files.failures, id: \.self) { ErrorNote($0) } }
      if let fix {
        Button(fix.action, action: fix.run).buttonStyle(.pillPrimary)
      } else if files.canRetry {
        Button("Try again") { files.retry() }.buttonStyle(.pill)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.horizontal, Scale.sp12)
    .padding(.bottom, Scale.sp4)
  }

  /// Adds what was picked, and puts the cursor in the message to say what it is about.
  func attach(_ urls: [URL]) {
    guard !urls.isEmpty else { return }
    files.add(urls)
    focus.takeOnceShown()
  }

  func takePhoto() {
    Keyboard.close()
    Task {
      do throws(CameraScreen.Failure) {
        try await CameraScreen.ready()
        isTakingPhoto = true
      } catch { fail(error.words) }
    }
  }

  func dictate() {
    Keyboard.close()
    Task {
      do throws(Dictation.Failure) { try await dictation.start() } catch { fail(error.words) }
    }
  }

  /// Puts what was heard after the words already there. Nothing sends by itself.
  func keepWords() {
    Task {
      let heard = await dictation.finish()
      if !heard.isEmpty { text = [text.trimmingCharacters(in: .whitespacesAndNewlines), heard].filter { !$0.isEmpty }.joined(separator: " ") }
    }
  }

  func markUp(_ item: ReplyFiles.Item) {
    Keyboard.close()
    if let marked = item.marked {
      marking = Marking(id: item.id, picture: marked)
    } else if let data = try? Data(contentsOf: item.url) {
      marking = Marking(id: item.id, picture: MarkedPicture(picture: ProofPicture(data: data, caption: item.name), markup: Markup(), file: item.url))
    }
  }

  var reply: some View {
    HStack(alignment: .bottom, spacing: Scale.sp6) {
      if allowsFiles, files.canAttach {
        Menu {
          // The web's icons have none for a photo.
          Button { takePhoto() } label: { Label("Take photo", systemImage: "camera") }
          Button { isPickingPhoto = true } label: { Label("Photo library", systemImage: "photo.on.rectangle") }
          Button { isPickingFile = true } label: { Label("Choose files", systemImage: "folder") }
        } label: { Image(web: .attach, size: Scale.iconXl).foregroundStyle(Palette.secondary).frame(width: 40, height: 40).reach(2, 2) }
          .plainMenu()
          .accessibilityLabel("Attach files")
      }
      TextField("Message", text: $text, prompt: Text(placeholder).foregroundStyle(Palette.secondary), axis: .vertical)
        .font(.body)
        .foregroundStyle(Palette.title)
        .lineLimit(1...8)
        .focused(focus)
        .padding(.vertical, Scale.sp10)
        .padding(.leading, allowsFiles && files.canAttach ? 0 : Scale.sp10)
        .accessibilityLabel("Message")
      Button(action: dictate) {
        Image(web: .mic, size: Scale.iconXl).foregroundStyle(Palette.secondary).frame(width: 40, height: 40).reach(2, 2)
      }
      .buttonStyle(.plain)
      .accessibilityLabel("Dictate")
      let stop = canSend || !files.items.isEmpty || isSending ? nil : stop
      Button(action: stop ?? send) {
        Image(web: stop == nil ? .up : .stop, size: Scale.fs18, filled: stop != nil)
          .foregroundStyle(canSend || stop != nil ? Token.onAccent : Palette.secondary)
          .frame(width: 36, height: 36)
          .background(Circle().fill(canSend || stop != nil ? Token.accent : Token.chipFill))
          .frame(width: 40, height: 40)
          .reach(2, 2)
      }
      .buttonStyle(.plain)
      .disabled(!canSend && stop == nil)
      .accessibilityLabel(stop != nil ? "Stop agent" : files.isUploading ? "Send, waiting for files to finish uploading" : "Send")
      .sensoryFeedback(.impact(weight: .light), trigger: isSending) { _, new in new }
    }
  }
}

/// The reply box while it listens: the words so far, how loud it is, and whether to keep them.
struct DictationBar: View {
  let dictation: Dictation
  let cancel: () -> Void
  let finish: () -> Void

  var body: some View {
    let words = dictation.words
    let isListening = dictation.phase == .listening
    VStack(alignment: .leading, spacing: Scale.sp10) {
      Text(verbatim: !words.isEmpty ? words : dictation.phase == .preparing ? "Getting ready…" : "Listening…")
        .font(.body)
        .foregroundStyle(words.isEmpty ? Palette.secondary : Palette.title)
        .lineLimit(8)
        .truncationMode(.head)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Scale.sp10)
        .padding(.top, Scale.sp10)
      HStack(spacing: Scale.sp10) {
        round(.x, "Cancel dictation", isProminent: false, action: cancel)
        HStack(spacing: Scale.sp2) {
          ForEach(Array(dictation.levels.enumerated()), id: \.offset) { _, level in
            Capsule().fill(Token.accent).frame(maxWidth: 3).frame(height: 4 + 22 * level).frame(maxWidth: .infinity)
          }
        }
        .frame(height: 26)
        .animation(.linear(duration: 0.1), value: dictation.levels)
        .accessibilityHidden(true)
        if let started = dictation.startedAt {
          Text(started, style: .timer).font(Face.mini).monospacedDigit().foregroundStyle(Palette.secondary).fixedSize()
        }
        if dictation.phase == .listening {
          round(.check, "Use these words", isProminent: true, action: finish)
        } else {
          Spinner().frame(width: 40, height: 40)
        }
      }
    }
    .accessibilityElement(children: .contain)
    .sensoryFeedback(trigger: isListening) { _, new in new ? .start : .stop }
  }

  func round(_ icon: WebIconName, _ label: String, isProminent: Bool, action: @escaping () -> Void) -> some View {
    Button(action: action) {
      Image(web: icon, size: Scale.fs18).foregroundStyle(isProminent ? Token.onAccent : Palette.body)
        .frame(width: 36, height: 36).background(Circle().fill(isProminent ? Token.accent : Token.chipFill))
        .frame(width: 40, height: 40).reach(2, 2)
    }
    .buttonStyle(.plain)
    .accessibilityLabel(label)
  }
}

extension FocusState<Bool>.Binding {
  /// Focuses the field once nothing covers it: a picker still sliding away keeps it from taking focus.
  @MainActor func takeOnceShown() {
    Task {
      for _ in 0..<20 where !wrappedValue {
        try? await Task.sleep(for: .milliseconds(100))
        wrappedValue = true
      }
    }
  }
}

/// A picked file, copied into the app's own space: the system lets the app read the original only
/// while the picker's grant lasts, and an upload can outlive it.
enum PickedFile {
  static func copy(_ url: URL) -> URL? {
    let isScoped = url.startAccessingSecurityScopedResource()
    defer { if isScoped { url.stopAccessingSecurityScopedResource() } }
    return keep(url)
  }

  static func keep(_ url: URL) -> URL? {
    guard let url = still(of: url) else { return nil }
    if let jpeg = JPEGCopy(of: url) { return place(jpeg.name, jpeg.write) }
    return place(url.lastPathComponent) { try FileManager.default.copyItem(at: url, to: $0) }
  }

  /// The picture of a Live Photo, which iOS can hand over as a folder with its video. Any other folder
  /// has nothing to send.
  private static func still(of url: URL) -> URL? {
    guard (try? url.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true else { return url }
    let inside = (try? FileManager.default.contentsOfDirectory(at: url, includingPropertiesForKeys: nil)) ?? []
    return inside.sorted { $0.lastPathComponent < $1.lastPathComponent }.first { UTType(filenameExtension: $0.pathExtension)?.conforms(to: .image) == true }
  }

  static func keep(_ data: Data, named name: String) -> URL? { place(name) { try data.write(to: $0) } }

  private static func place(_ name: String, _ write: (URL) throws -> Void) -> URL? {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("attachments/\(UUID().uuidString)", isDirectory: true)
    let to = dir.appendingPathComponent(name)
    do {
      try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
      try write(to)
      return to
    } catch { return nil }
  }
}

struct PickedPhoto: Transferable {
  let url: URL

  static var transferRepresentation: some TransferRepresentation {
    // In this order: a Live Photo offers its picture beside a folder that holds both halves.
    FileRepresentation(importedContentType: .image, importing: keep)
    FileRepresentation(importedContentType: .movie, importing: keep)
    FileRepresentation(importedContentType: .item, importing: keep)
  }

  @Sendable private static func keep(_ received: ReceivedTransferredFile) throws -> PickedPhoto {
    guard let url = PickedFile.keep(received.file) else { throw CocoaError(.fileReadUnknown) }
    return PickedPhoto(url: url)
  }
}

/// An iPhone photo as a JPEG. The camera saves HEIC, which agents cannot open.
private struct JPEGCopy {
  let name: String
  private let source: CGImageSource

  init?(of url: URL) {
    guard let kind = UTType(filenameExtension: url.pathExtension), kind.conforms(to: .heic) || kind.conforms(to: .heif),
      let source = CGImageSourceCreateWithURL(url as CFURL, nil), CGImageSourceGetCount(source) > 0
    else { return nil }
    (name, self.source) = (url.deletingPathExtension().lastPathComponent + ".jpg", source)
  }

  func write(to url: URL) throws {
    guard let out = CGImageDestinationCreateWithURL(url as CFURL, UTType.jpeg.identifier as CFString, 1, nil) else { throw CocoaError(.fileWriteUnknown) }
    CGImageDestinationAddImageFromSource(out, source, CGImageSourceGetPrimaryImageIndex(source), [kCGImageDestinationLossyCompressionQuality: 0.85] as CFDictionary)
    guard CGImageDestinationFinalize(out) else { throw CocoaError(.fileWriteUnknown) }
  }
}

/// One picked file: its name, how its upload stands and a control to drop it.
struct AttachmentChip: View {
  let item: ReplyFiles.Item
  /// Set for a picture, which can be drawn on before it goes.
  var markUp: (() -> Void)?
  let remove: () -> Void

  var state: String {
    switch item.phase {
    case .queued: "Waiting"
    case .uploading(let share): "\(Int((share * 100).rounded()))%"
    case .ready: "Attached"
    // The reason is under the files, where there is room to read it.
    case .failed: "Not sent"
    }
  }

  var isFailed: Bool { if case .failed = item.phase { true } else { false } }

  var name: some View { Text(item.name).foregroundStyle(Palette.title).lineLimit(1).truncationMode(.middle).frame(maxWidth: 160) }

  var body: some View {
    HStack(spacing: Scale.sp6) {
      if let markUp {
        Button(action: markUp) {
          HStack(spacing: Scale.sp6) {
            Image(web: .pencil, size: Scale.iconMd).foregroundStyle(Token.link)
            name
          }
          .frame(minHeight: Phone.target)
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Mark up \(item.name)")
      } else {
        name
      }
      Text(state).foregroundStyle(isFailed ? Token.red : Palette.secondary).lineLimit(1)
      RemoveButton(label: "Remove \(item.name)", action: remove)
    }
    .font(Face.mini)
    .padding(.leading, Scale.sp12)
    .background(Capsule().fill(Token.chipFill))
    .overlay(Capsule().strokeBorder(isFailed ? Token.redRing : Token.chipBorder, lineWidth: 1))
  }
}

/// The agent waits on a prompt the chat could not show, so its terminal is where to answer.
struct HiddenPromptCard: View {
  let agent: String
  /// Messages wait behind the prompt.
  let isHolding: Bool
  let openTerminal: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      HStack(spacing: Scale.sp6) {
        StatusGlyph(kind: .answer)
        Text("\(agent) is waiting on a prompt in its terminal")
      }
      .font(Face.miniMedium)
      .foregroundStyle(Token.link)
      Text(isHolding ? "Your message goes by itself once the prompt is answered." : "It can’t be shown here. Open the terminal to answer it with the keys on screen.")
        .font(Face.small)
        .foregroundStyle(Palette.body)
        .fixedSize(horizontal: false, vertical: true)
      Button("Open the terminal", action: openTerminal).buttonStyle(.pillPrimary)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(Scale.sp16)
    .glassEffect(.regular.tint(Palette.accentSoft), in: .rect(cornerRadius: 26))
    .accessibilityElement(children: .contain)
  }
}
