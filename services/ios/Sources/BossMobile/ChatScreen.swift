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
  @FocusState private var isFocused: Bool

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

  var draft: String {
    get { model.replyDrafts[chat.id, default: ""] }
    nonmutating set { model.replyDrafts[chat.id] = newValue.isEmpty ? nil : newValue }
  }
  var agent: String { AgentChoice.agentLabel(chat.agentName) }
  var pending: [OutboxEntry] { model.outbox[chat.id] ?? [] }
  var isRecorded: Bool { compose.map { $0.record == nil } ?? transcript.exists }
  var openQuestion: ChatQuestion? {
    chat.status == .question ? transcript.messages.last(where: { $0.question != nil })?.question : nil
  }

  var emptyCopy: String {
    if let error = $transcript.loadError { return error.localizedDescription }
    if transcript.isAwaitingAnswer { return "Loading the conversation…" }
    if !transcript.reason.isEmpty { return transcript.reason }
    return transcript.exists ? "Catching up…" : "The agent hasn’t said anything yet. Type a message below to start."
  }

  var body: some View {
    ScrollViewReader { proxy in
      ScrollView {
        LazyVStack(alignment: .leading, spacing: 0) {
          if transcript.messages.isEmpty, pending.isEmpty {
            Text(compose?.empty ?? emptyCopy).font(Face.body).foregroundStyle(Palette.secondary).multilineTextAlignment(.center)
              .padding(.vertical, Scale.sp32).frame(maxWidth: .infinity)
          }
          if transcript.messages.count >= Transcript.readLimit { stamp("Earlier turns are not shown here. Open the terminal for all of them.") }
          if let at = TranscriptFolding.stamp(transcript.messages, now: now) { stamp(at) }
          let running = chat.status == .working
          let blocks = TranscriptFolding.blocks(transcript.messages, role: chat.role, running: running)
          let live = running ? blocks.last { if case .work = $0 { true } else { false } }?.id : nil
          ForEach(blocks) { b in
            BlockView(block: b, isLive: b.id == live, now: now, copy: model.copy, quote: quote).id(b.id)
          }
          ForEach(pending) { UserBubble(text: $0.text) }
          if let compose { compose.trailing(send) }
          Color.clear.frame(height: 1).id("end")
        }
        .padding(.horizontal, Phone.gutter)
        .padding(.top, Scale.sp12)
        .padding(.bottom, Scale.sp16)
        .frame(maxWidth: Scale.panelWChat)
        .frame(maxWidth: .infinity)
      }
      .scrollDismissesKeyboard(.interactively)
      .defaultScrollAnchor(.top, for: .alignment)
      .defaultScrollAnchor(.bottom, for: .initialOffset)
      .onChange(of: transcript.messages) {
        let kept = ChatOutbox.reconcile(pending, with: transcript.messages)
        if kept != pending { model.outbox[chat.id] = kept }
      }
      .onChange(of: transcript.messages.count) { if !isAway { withAnimation { proxy.scrollTo("end", anchor: .bottom) } } }
      // Read as a finger's scroll ends, and not from every change of the page: a lazy stack guesses
      // the height of what it has not drawn, so a page at its end can look far from it for a moment.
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
            withAnimation { proxy.scrollTo("end", anchor: .bottom) }
          }
            .padding(Scale.sp12)
            .transition(.scale(scale: 0.6).combined(with: .opacity))
        }
      }
      .animation(.snappy(duration: 0.25), value: isAway)
      .onChange(of: pending.count) {
        isAway = false
        withAnimation { proxy.scrollTo("end", anchor: .bottom) }
      }
      .onChange(of: isFocused) { if isFocused { Task { try? await Task.sleep(for: .milliseconds(250)); withAnimation { proxy.scrollTo("end", anchor: .bottom) } } } }
      .task(id: chat.id) {
        // Once more after the first layout, when the estimated rows have their real heights.
        await Task.yield()
        proxy.scrollTo("end", anchor: .bottom)
      }
    }
    .safeAreaBar(edge: .bottom, spacing: 0) { foot }
    // Agent text is untrusted: its links open only when they are http, https or mailto.
    .environment(\.openURL, OpenURLAction { isSafeProseLink($0) ? .systemAction : .discarded })
    .onChange(of: model.replyFocusRequest) { isFocused = true }
    .onDisappear { files.close() }
  }

  func stamp(_ text: String) -> some View {
    Text(text).font(Face.miniMedium).foregroundStyle(Palette.tertiary).multilineTextAlignment(.center)
      .frame(maxWidth: .infinity).padding(.bottom, Scale.sp18)
  }

  var foot: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      if let a = ChatActivity.of(status: chat.status, isSending: isSending, isRecorded: isRecorded) {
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
        QuestionCard(question: q, agent: agent, canAnswer: model.capabilities.contains(.answerQuestions)) {
          model.go(.terminal(chatID: chat.id))
        } answer: { model.answer(q, $0, session: session, chatID: chat.id) }
        .id(q.id)
      }
      if let notice = compose?.notice { notice }
      ReplyBar(
        text: Binding(get: { draft }, set: { draft = $0 }),
        placeholder: chat.status == .question ? "Answer \(agent)…" : compose?.placeholder ?? "Reply…",
        files: files, isSending: isSending, allowsFiles: compose?.record == nil,
        hasMore: compose?.hasReplies ?? false, focus: $isFocused, send: send)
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

  /// Sends the words with the finished uploads. A failed send gives both back, unless new words
  /// were typed meanwhile.
  func send() {
    let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !files.isUploading, !isSending else { return }
    let taken = files.take()
    let ready = taken.compactMap { if case .ready(let v) = $0.phase { v } else { nil } }
    let composed = compose?.take(text) ?? (message: text, giveBack: {})
    guard !composed.message.isEmpty || !ready.isEmpty else { return }
    draft = ""
    isSending = true
    let message = files.sendsPaths ? LocalAttachments.message(paths: ready, text: composed.message) : composed.message
    let uploads = files.sendsPaths ? [] : ready
    let record = compose?.record
    let entry = OutboxEntry(text: message, hasFiles: !uploads.isEmpty, messages: transcript.messages)
    let chatID = chat.id
    model.outbox[chatID, default: []].append(entry)
    Task {
      var isSent = await record?() ?? true
      if isSent { isSent = await model.send(message, session: session, chatID: chatID, uploadIDs: uploads) }
      if !isSent {
        model.outbox[chatID]?.removeAll { $0.id == entry.id }
        if draft.isEmpty { draft = text }
        files.putBack(taken)
        composed.giveBack()
      }
      isSending = false
    }
  }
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
  var take: (_ typed: String) -> (message: String, giveBack: () -> Void)
  /// The chat has no row yet: the step the first send takes to record it.
  var record: (() async -> Bool)?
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
  var focus: FocusState<Bool>.Binding
  let send: () -> Void
  @State private var isPickingFile = false
  @State private var isPickingPhoto = false
  @State private var photos: [PhotosPickerItem] = []

  var hasReady: Bool { files.items.contains { if case .ready = $0.phase { true } else { false } } }
  var canSend: Bool {
    !isSending && !files.isUploading && (hasMore || hasReady || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
  }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      if !files.items.isEmpty {
        ScrollView(.horizontal, showsIndicators: false) {
          HStack(spacing: Scale.sp6) { ForEach(files.items) { i in AttachmentChip(item: i) { files.remove(i.id) } } }
        }
        .padding(.top, Scale.sp4)
      }
      HStack(alignment: .bottom, spacing: Scale.sp6) {
        if allowsFiles, files.canAttach {
          Menu {
            // The web's icons have none for a photo.
            Button { isPickingPhoto = true } label: { Label("Photo library", systemImage: "photo.on.rectangle") }
            Button { isPickingFile = true } label: { Label("Choose files", systemImage: "folder") }
          } label: { Image(web: .attach, size: Scale.iconXl).foregroundStyle(Palette.secondary).frame(width: 40, height: 40).contentShape(Circle()) }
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
        Button(action: send) {
          Image(web: .up, size: Scale.fs18)
            .foregroundStyle(canSend ? Token.onAccent : Palette.secondary)
            .frame(width: 36, height: 36)
            .background(Circle().fill(canSend ? Token.accent : Token.chipFill))
            .frame(width: 40, height: 40)
            .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .disabled(!canSend)
        .accessibilityLabel(files.isUploading ? "Send, waiting for files to finish uploading" : "Send")
        .sensoryFeedback(.impact(weight: .light), trigger: isSending) { _, new in new }
      }
    }
    .padding(Scale.sp4)
    .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 26))
    .animation(.snappy(duration: 0.2), value: canSend)
    .fileImporter(isPresented: $isPickingFile, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
      if case .success(let urls) = result { files.add(urls.compactMap(PickedFile.copy)) }
    }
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
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("attachments/\(UUID().uuidString)", isDirectory: true)
    let to = dir.appendingPathComponent(url.lastPathComponent)
    do {
      try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
      try FileManager.default.copyItem(at: url, to: to)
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
  let remove: () -> Void

  var state: String {
    switch item.phase {
    case .queued: "Waiting"
    case .uploading(let share): "\(Int((share * 100).rounded()))%"
    case .ready: "Attached"
    case .failed(let why): why
    }
  }

  var isFailed: Bool { if case .failed = item.phase { true } else { false } }

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Text(item.name).foregroundStyle(Palette.title).lineLimit(1).truncationMode(.middle).frame(maxWidth: 160)
      Text(state).foregroundStyle(isFailed ? Token.red : Palette.secondary).lineLimit(1)
      RemoveButton(label: "Remove \(item.name)", action: remove)
    }
    .font(Face.mini)
    .padding(.leading, Scale.sp12)
    .background(Capsule().fill(Token.chipFill))
    .overlay(Capsule().strokeBorder(isFailed ? Token.redRing : Token.chipBorder, lineWidth: 1))
  }
}

/// A question the agent waits on, over the reply box: who asks, what about, then the answers as
/// full-width buttons a thumb can reach.
struct QuestionCard: View {
  let question: ChatQuestion
  let agent: String
  let canAnswer: Bool
  let openTerminal: () -> Void
  let answer: (QuestionAnswer) -> Void
  @State private var ticked: Set<Int>
  /// Folded to its first line, so the conversation it is about can be read before answering.
  @State private var isFolded = false
  @State private var words = ""

  init(question: ChatQuestion, agent: String, canAnswer: Bool, openTerminal: @escaping () -> Void, answer: @escaping (QuestionAnswer) -> Void) {
    self.question = question
    self.agent = agent
    self.canAnswer = canAnswer
    self.openTerminal = openTerminal
    self.answer = answer
    _ticked = State(initialValue: Set(question.selectedOptionIndexes))
  }

  var isPickable: Bool { canAnswer && question.isAnswerable }
  /// Words someone typed in the terminal are theirs: shown, never replaced.
  var isTypedElsewhere: Bool { !question.freeText.isEmpty }
  var typed: String { isTypedElsewhere ? "" : words.trimmingCharacters(in: .whitespacesAndNewlines) }

  var body: some View {
    ViewThatFits(in: .vertical) {
      parts
      ScrollView { parts }
    }
    .frame(maxHeight: 420)
    .fixedSize(horizontal: false, vertical: true)
    .glassEffect(.regular.tint(Palette.accentSoft), in: .rect(cornerRadius: 26))
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Question")
  }

  var parts: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      Button { withAnimation(.snappy) { isFolded.toggle() } } label: {
        HStack(spacing: Scale.sp6) {
          StatusGlyph(kind: .answer)
          Text(question.isPermission ? "\(agent) needs your permission" : "\(agent) has a question")
          Spacer(minLength: 0)
          Image(web: .down, size: Scale.iconLg).rotationEffect(.degrees(isFolded ? 180 : 0))
        }
        .font(Face.miniMedium)
        .foregroundStyle(Token.link)
        .frame(minHeight: Scale.sp28)
        .contentShape(Rectangle())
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
        ErrorNote("The top of this command was cut off in the terminal capture. Read it in full in the terminal before approving.")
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
        Button { answer(.option(i)) } label: { Text(option).lineLimit(3).multilineTextAlignment(.center).padding(.vertical, Scale.sp6) }
          .buttonStyle(.wide)
          .disabled(!isPickable)
      }
      if question.hasFreeText {
        HStack(spacing: Scale.sp8) {
          field
          Button("Answer") { answer(.text(typed)) }.buttonStyle(.pillPrimary).disabled(!isPickable || typed.isEmpty)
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
      Button("Submit") { answer(.choices(ticked.sorted(), text: typed)) }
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
