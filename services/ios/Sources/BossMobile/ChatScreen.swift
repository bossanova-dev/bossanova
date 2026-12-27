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
  var compose: ReplyCompose?
  @SharedReader var transcript: Transcript
  @Dependency(\.date.now) var now
  @State private var files: ReplyFiles
  @State private var isSending = false
  /// The reader has scrolled up, so nothing new may move the page under them.
  @State private var isAway = false
  /// The first block drawn. Earlier ones are laid out as the reader nears them: a long chat's all at
  /// once would hold up its opening.
  @State private var firstDrawn: String?
  @State private var isAddingEarlier = false
  @State private var isNearTop = false
  static let page = 10
  /// Counts the times the bars over the page's end changed height.
  @State private var roomChanges = 0
  @FocusState private var isFocused: Bool
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @Environment(\.scenePhase) private var phase
  @SharedReader(.machines) private var machines
  /// The files of messages held from this screen, for taking one back.
  @State private var heldFiles: [UUID: [ReplyFiles.Item]] = [:]

  init(session: Session, chat: Chat, model: AppModel, compose: ReplyCompose? = nil) {
    self.session = session
    self.chat = chat
    self.model = model
    self.compose = compose
    // A chat with no row yet has no transcript to read.
    _transcript =
      compose?.record == nil
      ? SharedReader(.transcript(session.id, chat.id)) : SharedReader(value: Transcript(messages: [], exists: false))
    _files = State(initialValue: ReplyFiles(model: model, sessionID: session.id, chatID: chat.id, daemonID: session.daemonID))
  }

  var isUnderTerminal: Bool {
    guard compose == nil, model.selectedSessionID == session.id, case .terminal = model.sessionPlace else { return false }
    return true
  }

  var draft: String {
    get { model.replyDrafts[chat.id, default: ""] }
    nonmutating set { model.replyDrafts[chat.id] = newValue.isEmpty ? nil : newValue }
  }
  var agent: String { AgentChoice.agentLabel(chat.agentName) }
  var pending: [OutboxEntry] { model.outbox[chat.id] ?? [] }
  var held: [HeldMessage] { model.held(in: chat.id) }
  var isRecorded: Bool { compose.map { $0.record == nil } ?? transcript.exists }
  var openQuestion: ChatQuestion? {
    chat.status == .question ? transcript.messages.last(where: { $0.question != nil })?.question : nil
  }

  /// The agent waits on something only its terminal shows: no question came with the chat, and
  /// either its last words ask nothing or a message is held behind a prompt. The chat has to say so.
  var isPromptHidden: Bool {
    guard openQuestion == nil, transcript.exists, !transcript.isAwaitingAnswer else { return false }
    return held.contains { $0.needsTerminal(asking: openQuestion) } || chat.status == .question && !transcript.asksInWords
  }
  /// The session's computer, when this iPhone has not confirmed it.
  var untrusted: DeviceList.Device? { model.devices?.untrusted(session.daemonID) }

  static func trustWords(_ d: DeviceList.Device, _ machines: [Machine]) -> (why: String, action: String) {
    let name = d.quotedName(machines)
    return d.trust == .changed
      ? ("\(name) has a different key than the one this iPhone confirmed, so files can’t go to it.", "Check \(name)…")
      : ("This iPhone is approved, but hasn’t confirmed \(name) yet, so files can’t go to it.", "Confirm \(name)…")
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
    if let firstDrawn, let at = blocks.firstIndex(where: { $0.id == firstDrawn }) { return blocks[at...] }
    return blocks.suffix(Self.page)
  }

  var body: some View {
    let running = chat.status == .working
    let blocks = TranscriptFolding.blocks(transcript.messages, role: chat.role, running: running)
    let drawn = drawn(blocks)
    ScrollViewReader { proxy in
      addingEarlier(ScrollView { messages(blocks, drawn) }, blocks, drawn)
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
        guard new == .decelerating || new == .idle else { return }
        let g = context.geometry
        // The container's height leaves out the bars over the page, which the offset counts.
        let isShort = g.contentOffset.y + g.contentInsets.top + g.containerSize.height < g.contentSize.height - 160
        isAway = isShort && (isAway || old == .interacting || old == .decelerating)
      }
      .overlay(alignment: .bottomTrailing) {
        if isAway {
          GlassIconButton(icon: .down, label: "Jump to the latest") {
            isAway = false
            moving { proxy.scrollTo("end", anchor: .bottom) }
          }
            .padding(Scale.sp12)
            .transition(reduceMotion ? .opacity : .scale(scale: 0.6).combined(with: .opacity))
        }
      }
      .animation(.snappy(duration: 0.25), value: isAway)
      .onChange(of: pending.count + held.count) {
        isAway = false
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
    .findsUntrustedComputer(model, when: !files.failures.isEmpty)
    // The computer was confirmed, so the files it refused go now.
    .onChange(of: untrusted) { old, new in if old != nil, new == nil { files.retry() } }
    .onChange(of: model.replyFocusRequest) { isFocused = true }
    // Sent here from another app.
    .onChange(of: model.filesForChat[chat.id], initial: true) {
      guard files.canAttach, let sent = model.filesForChat.removeValue(forKey: chat.id) else { return }
      files.add(sent)
    }
    // The agent finished while the person had its chat open.
    .sensoryFeedback(trigger: chat.status) { old, new in
      old == .working && new == .idle && phase == .active && model.selectedSessionID == session.id && !isUnderTerminal ? .success : nil
    }
    // Under its own terminal the chat is only covered, and its files go on uploading.
    .onDisappear { if !isUnderTerminal { files.close() } }
  }

  /// Adds the page before the first block drawn as the reader nears it.
  func addingEarlier(_ page: some View, _ blocks: [TranscriptBlock], _ drawn: ArraySlice<TranscriptBlock>) -> some View {
    page
      // The end stays in view as it grows, unless the reader has left it.
      .defaultScrollAnchor(isAddingEarlier || isAway ? .top : .bottom, for: .sizeChanges)
      .onChange(of: drawn.first?.id, initial: true) { _, id in firstDrawn = id }
      .onScrollGeometryChange(for: Bool.self, of: { $0.contentOffset.y < $0.containerSize.height * 1.5 }) { isNearTop = $1 }
      .task(id: isNearTop ? drawn.first?.id : nil) {
        guard isNearTop, drawn.startIndex > 0 else { return }
        isAddingEarlier = true
        firstDrawn = blocks[max(0, drawn.startIndex - Self.page)].id
        try? await Task.sleep(for: .milliseconds(100))
        isAddingEarlier = false
      }
      // The chat opens at its end: a page that starts empty would open at its top.
      .id(blocks.isEmpty)
  }

  /// Not lazy: a lazy stack guesses the heights over the screen, and the page jumps as it learns them.
  func messages(_ blocks: [TranscriptBlock], _ drawn: ArraySlice<TranscriptBlock>) -> some View {
    VStack(alignment: .leading, spacing: 0) {
      PlaceKeeper(isAddingOver: isAddingEarlier).frame(height: 0)
      if transcript.messages.isEmpty, pending.isEmpty, held.isEmpty {
        Text(compose?.empty ?? emptyCopy).font(Face.body).foregroundStyle(Palette.secondary).multilineTextAlignment(.center)
          .padding(.vertical, Scale.sp32).frame(maxWidth: .infinity)
      }
      if drawn.count == blocks.count, !transcript.isAwaitingAnswer {
        if transcript.messages.count >= Transcript.readLimit { stamp("Earlier turns are not shown here. Open the terminal for all of them.") }
        if let at = TranscriptFolding.stamp(transcript.messages, now: now) { stamp(at) }
      }
      let live = chat.status == .working ? blocks.last.flatMap { if case .work = $0 { $0.id } else { nil } } : nil
      ForEach(drawn) { b in
        BlockView(block: b, isLive: b.id == live, now: now, files: files(of: b), copy: model.copy, quote: quote).equatable().id(b.id)
      }
      ForEach(pending) { UserBubble(text: $0.text, files: model.sentFiles.files(of: $0.id)) }
      if chat.status == .working, live == nil {
        WorkingLine(label: TranscriptFolding.workLabel(startedAt: askedAt, endedAt: nil, live: true, now: now))
      }
      waiting
      if let compose { compose.trailing(send) }
      Color.clear.frame(height: Scale.sp16).id("end")
    }
    .padding(.horizontal, Phone.gutter)
    .padding(.top, Scale.sp12)
    .frame(maxWidth: Scale.panelWChat)
    .frame(maxWidth: .infinity)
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
          words: model.draft(.answer(chatID: chat.id, questionID: q.id)), isMakingRoom: isFocused) {
          model.go(.terminal(chatID: chat.id))
        } answer: {
          Keyboard.close()
          model.answer(q, $0, session: session, chatID: chat.id)
        }
        .id(q.id)
      }
      if isPromptHidden {
        HiddenPromptCard(agent: agent, isHolding: held.contains { $0.reason == .prompt }) { model.go(.terminal(chatID: chat.id)) }
      }
      if let notice = compose?.notice { notice }
      if compose == nil { NextSteps(session: session, model: model) }
      ReplyBar(
        text: Binding(get: { draft }, set: { draft = $0 }),
        placeholder: chat.status == .question && !isPromptHidden ? "Answer \(agent)…" : compose?.placeholder ?? "Reply…",
        files: files, isSending: isSending, allowsFiles: compose?.record == nil,
        hasMore: compose?.hasReplies ?? false, fix: fileFix, focus: $isFocused, fail: { model.banner = AppModel.Banner(text: $0, isError: true) },
        stop: chat.status == .working && model.capabilities.contains(.stopChats) ? { model.askStopChat(session, chat) } : nil, send: send)
    }
    .padding(.horizontal, Scale.sp10)
    .padding(.top, Scale.sp8)
    .padding(.bottom, Scale.sp8)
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
      if outcome != .sent { model.outbox[chatID]?.removeAll { $0.id == entry.id } }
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

/// Keeps what is on screen where it is while rows are added over it, also in the middle of a swipe,
/// which SwiftUI's own anchors do not.
private struct PlaceKeeper: UIViewRepresentable {
  let isAddingOver: Bool

  final class Marker: UIView {
    var isAddingOver = false
    private var sizes: NSKeyValueObservation?

    override func didMoveToWindow() {
      super.didMoveToWindow()
      var above = superview
      while let view = above, !(view is UIScrollView) { above = view.superview }
      sizes = (above as? UIScrollView)?.observe(\.contentSize, options: [.old, .new]) { [weak self] scroll, change in
        MainActor.assumeIsolated {
          guard let self, self.isAddingOver, let old = change.oldValue, let new = change.newValue, new.height > old.height else { return }
          scroll.contentOffset.y += new.height - old.height
        }
      }
    }
  }

  func makeUIView(context: Context) -> Marker { Marker() }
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

/// What to do with the session's finished work, over the reply box: open its proof, and merge.
struct NextSteps: View {
  let session: Session
  let model: AppModel

  var body: some View {
    let canMerge = model.applies(.merge, to: session)
    if canMerge || model.mergeStage(of: session) != nil {
      GlassEffectContainer(spacing: Scale.sp8) {
        HStack(spacing: Scale.sp8) {
          if model.applies(.proof, to: session) {
            Button { model.turn(to: .proof) } label: { words("Open proof", .proof) }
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
      if case .success(let urls) = result { files.add(urls.compactMap(PickedFile.copy)) }
    }
    .fullScreenCover(isPresented: $isTakingPhoto) { CameraScreen { files.add([$0]) }.ignoresSafeArea() }
    .photosPicker(isPresented: $isPickingPhoto, selection: $photos, maxSelectionCount: 10)
    .onChange(of: photos) {
      let picked = photos
      guard !picked.isEmpty else { return }
      photos = []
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

/// A picked file, copied into the app's own space: the system lets the app read the original only
/// while the picker's grant lasts, and an upload can outlive it.
enum PickedFile {
  static func copy(_ url: URL) -> URL? {
    let isScoped = url.startAccessingSecurityScopedResource()
    defer { if isScoped { url.stopAccessingSecurityScopedResource() } }
    return keep(url)
  }

  static func keep(_ url: URL) -> URL? {
    place(url.lastPathComponent) { try FileManager.default.copyItem(at: url, to: $0) }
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
    FileRepresentation(importedContentType: .item) { received in
      guard let url = PickedFile.keep(received.file) else { throw CocoaError(.fileReadUnknown) }
      return PickedPhoto(url: url)
    }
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

/// A question the agent waits on, over the reply box: who asks, what about, then the answers as
/// full-width buttons a thumb can reach.
struct QuestionCard: View {
  let question: ChatQuestion
  let agent: String
  let canAnswer: Bool
  /// On glass over a chat; a page's own content, as in Catch up, is flat.
  let isFloating: Bool
  /// The keyboard is up for the reply box, which would be left one line tall beside the whole card.
  let isMakingRoom: Bool
  let openTerminal: () -> Void
  let answer: (QuestionAnswer) -> Void
  /// What is typed under the choices, kept until the question is answered.
  @Binding var words: String
  @State private var ticked: Set<Int>
  /// Folded to its first line, so the conversation it is about can be read before answering.
  @State private var isFolded = false
  /// Counts the answers given, each of them felt.
  @State private var answers = 0

  init(
    question: ChatQuestion, agent: String, canAnswer: Bool, words: Binding<String>, isFloating: Bool = true, isMakingRoom: Bool = false, openTerminal: @escaping () -> Void,
    answer: @escaping (QuestionAnswer) -> Void
  ) {
    self.isFloating = isFloating
    self.isMakingRoom = isMakingRoom
    self.question = question
    self.agent = agent
    self.canAnswer = canAnswer
    _words = words
    self.openTerminal = openTerminal
    self.answer = answer
    _ticked = State(initialValue: Set(question.selectedOptionIndexes))
  }

  var isPickable: Bool { canAnswer && question.isAnswerable }
  /// Words someone typed in the terminal are theirs: shown, never replaced.
  var isTypedElsewhere: Bool { !question.freeText.isEmpty }
  var typed: String { isTypedElsewhere ? "" : words.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    Group {
      if isFloating {
        ViewThatFits(in: .vertical) {
          parts
          ScrollView { parts }
        }
        .frame(maxHeight: 420)
        .fixedSize(horizontal: false, vertical: true)
        .glassEffect(.regular.tint(Palette.accentSoft), in: .rect(cornerRadius: 26))
      } else {
        parts.background(RoundedRectangle(cornerRadius: Phone.card, style: .continuous).fill(Palette.accentSoft))
      }
    }
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Question")
    .onChange(of: isMakingRoom) { moving { isFolded = isMakingRoom } }
    .sensoryFeedback(.impact(weight: .light), trigger: answers)
  }

  func give(_ a: QuestionAnswer) {
    answers += 1
    answer(a)
  }

  var parts: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      Button { moving { isFolded.toggle() } } label: {
        HStack(spacing: Scale.sp6) {
          StatusGlyph(kind: .answer)
          Text(question.isPermission ? "\(agent) needs your permission" : "\(agent) has a question")
          Spacer(minLength: 0)
          Image(web: .down, size: Scale.iconLg).rotationEffect(.degrees(isFolded ? 180 : 0))
        }
        .font(Face.miniMedium)
        .foregroundStyle(Token.link)
        .frame(minHeight: Scale.sp28)
        .reach(8)
      }
      .buttonStyle(.plain)
      .accessibilityValue(isFolded ? "Collapsed" : "Expanded")
      if !isFolded { ask }
    }
    .padding(.horizontal, Scale.sp16)
    .padding(.top, Scale.sp10)
    .padding(.bottom, isFolded ? Scale.sp10 : Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  var ask: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if !question.title.isEmpty { Text(question.title).font(Face.body.weight(.semibold)).foregroundStyle(Palette.title) }
      if question.isDetailTruncated {
        ErrorNote("The top of this command was cut off. Open the terminal and read it in full before you approve it.")
      }
      if !question.detail.isEmpty {
        ScrollView {
          Text(verbatim: question.detail).font(Face.monoMini).foregroundStyle(Palette.body).textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading).padding(Scale.sp12)
        }
        .frame(maxHeight: 160)
        .fixedSize(horizontal: false, vertical: true)
        .codeBox()
      }
      if !question.warning.isEmpty { ErrorNote(question.warning) }
      if !question.text.isEmpty { Text(LocalizedStringKey(question.text)).font(Face.body).foregroundStyle(Palette.title) }
      if question.isMultiSelect { choices } else { options }
      if canAnswer, !question.isAnswerable {
        Button("\(agent) asked in its terminal menu. Open the terminal to answer.", action: openTerminal)
          .font(Face.small).foregroundStyle(Token.link).multilineTextAlignment(.leading)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  @ViewBuilder var options: some View {
    VStack(spacing: Scale.sp8) {
      ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
        Button { give(.option(i)) } label: { Text(option).lineLimit(3).multilineTextAlignment(.center).padding(.vertical, Scale.sp6) }
          .buttonStyle(.wide)
          .disabled(!isPickable)
      }
      if question.hasFreeText {
        HStack(spacing: Scale.sp8) {
          field
          Button("Answer") { give(.text(typed)) }.buttonStyle(.pillPrimary).disabled(!isPickable || typed.isEmpty)
        }
      }
    }
  }

  @ViewBuilder var choices: some View {
    VStack(spacing: Scale.sp4) {
      ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
        Button { if ticked.remove(i) == nil { ticked.insert(i) } } label: {
          HStack(spacing: Scale.sp10) {
            RoundedRectangle(cornerRadius: Scale.rSm).strokeBorder(ticked.contains(i) ? Token.accent : Token.cbBorder, lineWidth: 1.5)
              .background(RoundedRectangle(cornerRadius: Scale.rSm).fill(ticked.contains(i) ? Token.accent : .clear))
              .overlay { if ticked.contains(i) { Image(web: .check, size: Scale.iconMd).foregroundStyle(Token.onAccent) } }
              .frame(width: 22, height: 22)
            Text(option).font(Face.body).foregroundStyle(Palette.title).multilineTextAlignment(.leading)
            Spacer(minLength: 0)
          }
          .frame(minHeight: Phone.target)
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(ticked.contains(i) ? .isSelected : [])
      }
      if question.hasFreeText { field }
      Button("Submit") { give(.choices(ticked.sorted(), text: typed)) }
        .buttonStyle(.widePrimary)
        .disabled(ticked.isEmpty && typed.isEmpty)
        .padding(.top, Scale.sp4)
    }
    .disabled(!isPickable)
  }

  var field: some View {
    TextField("Type something", text: isTypedElsewhere ? .constant(question.freeText) : $words)
      .font(Face.body)
      .padding(.horizontal, Scale.sp14)
      .frame(minHeight: Phone.target)
      .background(Capsule().fill(Token.field))
      .overlay(Capsule().strokeBorder(Token.fieldBorder, lineWidth: 1))
      .disabled(!isPickable || isTypedElsewhere)
  }
}
