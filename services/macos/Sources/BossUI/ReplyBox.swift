import BossClient
import BossCore
import SwiftUI
import UniformTypeIdentifiers

/// The files in one chat's reply box (features/chat/hooks/useChatAttachments.ts). On a machine
/// whose agent runs on this Mac a file goes as its path; otherwise each starts uploading when
/// added, four at a time with the rest queued in pick order.
@MainActor
@Observable
final class ReplyFiles {
  enum Phase: Equatable {
    case queued
    case uploading(Double)
    /// The upload id a send names, or the path a local agent reads.
    case ready(String)
    case failed(String)
  }

  struct Item: Identifiable, Equatable {
    let id = UUID()
    let url: URL
    var phase: Phase
    var name: String { url.lastPathComponent }
  }

  enum Route {
    case paths
    case uploads(any ChatUploadChannel)
  }

  static let maxActive = 4

  private(set) var items: [Item] = []
  @ObservationIgnored let route: Route?
  @ObservationIgnored var transfers: [UUID: Task<Void, Never>] = [:]

  init(route: Route?) { self.route = route }

  /// The route the backend offers a chat: paths to a local agent, uploads through the cloud.
  convenience init(model: AppModel, sessionID: String, chatID: String, daemonID: String) {
    if model.capabilities.contains(.localFiles) {
      self.init(route: .paths)
    } else if model.capabilities.contains(.chatUploads),
      let channel = model.router.current.uploadChannel(sessionID: sessionID, chatID: chatID, daemonID: daemonID)
    {
      self.init(route: .uploads(channel))
    } else {
      self.init(route: nil)
    }
  }

  var canAttach: Bool { route != nil }
  var sendsPaths: Bool { if case .paths = route { true } else { false } }
  /// A file is still on its way, which holds the send.
  var isUploading: Bool {
    items.contains {
      switch $0.phase {
      case .queued, .uploading: true
      default: false
      }
    }
  }

  func add(_ urls: [URL]) {
    for url in urls where url.isFileURL && !items.contains(where: { $0.url == url }) {
      items.append(Item(url: url, phase: sendsPaths ? .ready(url.path) : .queued))
    }
    pump()
  }

  /// Drops a file, cancelling its transfer.
  func remove(_ id: UUID) {
    transfers.removeValue(forKey: id)?.cancel()
    items.removeAll { $0.id == id }
    pump()
  }

  /// Takes the finished files for a send and drops the failed ones; a failed send puts them back.
  func take() -> [Item] {
    let taken = items.filter { if case .ready = $0.phase { true } else { false } }
    items.removeAll {
      switch $0.phase {
      case .ready, .failed: true
      default: false
      }
    }
    return taken
  }

  func putBack(_ taken: [Item]) { items = taken + items }

  func close() {
    for t in transfers.values { t.cancel() }
    transfers = [:]
    if case .uploads(let channel) = route { Task { await channel.close() } }
  }

  func pump() {
    guard case .uploads(let channel) = route else { return }
    var active = items.filter { if case .uploading = $0.phase { true } else { false } }.count
    for item in items where item.phase == .queued && active < Self.maxActive {
      active += 1
      set(item.id, .uploading(0))
      let id = item.id
      transfers[id] = Task { [weak self] in
        let result = await channel.upload(item.url) { share in
          Task { @MainActor in self?.progress(id, share) }
        }
        self?.finish(id, result)
      }
    }
  }

  func progress(_ id: UUID, _ share: Double) {
    guard case .uploading = items.first(where: { $0.id == id })?.phase else { return }
    set(id, .uploading(share))
  }

  func finish(_ id: UUID, _ result: UploadResult) {
    transfers[id] = nil
    switch result {
    case .uploaded(let uploadID): set(id, .ready(uploadID))
    case .failed(let why): set(id, .failed(why))
    }
    pump()
  }

  func set(_ id: UUID, _ phase: Phase) {
    if let at = items.firstIndex(where: { $0.id == id }) { items[at].phase = phase }
  }
}

/// What a chat's reply area sends and shows besides its own words
/// (features/chat/hooks/useComposedReply.ts `ReplyCompose`): the review page's replies pane gives
/// one, and the Chats tab none.
struct ReplyCompose {
  /// At the end of the conversation, scrolling with it. Given the chat's send, for a Return there.
  var trailing: (_ send: @escaping () -> Void) -> AnyView = { _ in AnyView(EmptyView()) }
  /// Short notices just above the reply box, which stay in sight.
  var above = AnyView(EmptyView())
  var placeholder: String
  /// One send's message for the typed words, empty when there is nothing to send, and how to give
  /// back what it took when the send does not reach the agent.
  var take: (_ typed: String) -> (message: String, giveBack: () -> Void)
  /// The full-width Send under the box, in place of its round one: what it says for the typed words
  /// and the files ready to go, nil when there is nothing to send.
  var sendLabel: (_ typed: String, _ files: Int) -> String?
  /// Controls at the start of the box's bar.
  var bar: AnyView?
  /// The chat has no row yet: what the conversation shows meanwhile, and the step the first send
  /// takes to record it, false when it could not.
  var start: Start?
  /// The columns' padding, where the chat fills a narrow pane.
  var inset: CGFloat = Scale.sp12

  struct Start {
    var empty: AnyView
    var record: () async -> Bool
  }
}

/// The reply box (features/chat/components/ReplyBox.tsx): borderless on the reply fill with a soft
/// shadow, the text over the picked files over a bar with the paperclip and the round send. Return
/// sends; Shift-Return and Option-Return start a new line, as on the web and in Messages; Escape
/// leaves the box for the chat list where there is one. Send waits for files still uploading.
struct ReplyBox: View {
  @Binding var text: String
  var placeholder = "Reply…"
  let files: ReplyFiles
  var isSending = false
  var focus: FocusState<Bool>.Binding
  /// Controls at the start of the bar, as the agent to start a chat on.
  var bar: AnyView?
  /// False where a Send outside the box sends, so the box has no round one.
  var showsSend = true
  /// False while the chat has no row for files to go to.
  var allowsFiles = true
  var minHeight: CGFloat = 128
  /// Run after Escape gives up the keyboard, to hand it on.
  var leave: (() -> Void)?
  let send: () -> Void
  @State var isPicking = false
  @State var isDropping = false

  var canAttach: Bool { allowsFiles && files.canAttach }

  var isIdle: Bool {
    isSending || (text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !files.items.contains { if case .ready = $0.phase { true } else { false } })
  }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      TextField("Message", text: $text, prompt: Text(placeholder).foregroundStyle(Palette.secondary), axis: .vertical)
        .textFieldStyle(.plain)
        .font(.system(size: Scale.fsRegular))
        .foregroundStyle(Token.text)
        .lineLimit(2...12)
        .padding(.horizontal, Scale.sp6)
        .padding(.vertical, Scale.sp2)
        .frame(minHeight: 72, alignment: .topLeading)
        // The box's name, as the web's `aria-label`; the placeholder is only its prompt.
        .accessibilityLabel("Message")
        .focused(focus)
        .onSubmit { if !files.isUploading { send() } }
        .startsLineOnShiftReturn()
        .onKeyPress(.escape) {
          // Focus moves once: unfocusing the box as well as focusing the list leaves it on nothing.
          if let leave { leave() } else { focus.wrappedValue = false }
          return .handled
        }
      if !files.items.isEmpty {
        FlowLayout(spacing: Scale.sp6) {
          ForEach(files.items) { item in AttachmentChip(item: item) { files.remove(item.id) } }
        }
        .padding(.horizontal, Scale.sp4)
      }
      if bar != nil || canAttach || showsSend {
        HStack(spacing: Scale.sp6) {
          if let bar { bar }
          if canAttach {
            RoundButton(icon: .attach, label: "Attach files", style: .quiet) { isPicking = true }
              .fileImporter(isPresented: $isPicking, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                if case .success(let urls) = result { files.add(urls) }
              }
          }
          Spacer()
          if showsSend {
            RoundButton(icon: .up, label: "Send", style: focus.wrappedValue ? .lit : .resting) {
              if isIdle { focus.wrappedValue = true } else { send() }
            }
            .disabled(files.isUploading)
            .help(files.isUploading ? "Waiting for files to finish uploading" : "Send")
          }
        }
      }
    }
    .padding(Scale.sp12)
    .frame(minHeight: minHeight, alignment: .top)
    // A press on the box's padding or bar reaches the text, as Linear's editor does.
    .background { Color.clear.contentShape(Rectangle()).onTapGesture { focus.wrappedValue = true } }
    .replyCard()
    .overlay {
      if isDropping {
        RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.accent, lineWidth: Scale.strokeThick)
          .allowsHitTesting(false)
      }
    }
    .dropDestination(for: URL.self) { urls, _ in
      guard canAttach else { return false }
      files.add(urls)
      return true
    } isTargeted: { isDropping = $0 && canAttach }
  }
}

extension View {
  /// Shift-Return starts a line at the cursor, as on the web. A multi-line field's editor turns it
  /// into the same insert-newline command as Return, which SwiftUI answers with `onSubmit`, so the
  /// key is answered here first; Option-Return already reaches the editor as a line break. The key
  /// goes to the editor holding the keyboard, in the key window or else the one that has it.
  func startsLineOnShiftReturn() -> some View {
    onKeyPress(.return, phases: [.down, .repeat]) { press in
      let windows = [NSApp.keyWindow].compactMap { $0 } + NSApp.windows
      guard press.modifiers == .shift,
        let editor = windows.lazy.compactMap({ $0.firstResponder as? NSTextView }).first(where: \.isFieldEditor)
      else { return .ignored }
      editor.insertNewlineIgnoringFieldEditor(nil)
      return .handled
    }
  }

  /// The reply box's card (ReplyBox.css `.chat-reply`): the reply fill, the group radius and the
  /// main shadow.
  func replyCard() -> some View {
    background(
      RoundedRectangle(cornerRadius: Scale.rGroup).fill(Token.reply)
        .shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
  }
}

/// The bar's round controls: the quiet paperclip (`.chat-attach`) and the send (`.chat-send`), lit
/// with the accent while the box has the keyboard.
struct RoundButton: View {
  enum Style { case quiet, resting, lit }
  let icon: WebIconName
  let label: String
  let style: Style
  let action: () -> Void
  @State var isHovered = false
  @Environment(\.isEnabled) var isEnabled

  var fill: Color {
    switch style {
    case .quiet: isHovered ? Token.hover : .clear
    case .resting: Token.chipFill
    case .lit: isEnabled ? Token.accent : Token.chipFill
    }
  }

  var ink: Color {
    switch style {
    case .quiet: isHovered ? Token.text : Palette.secondary
    case .resting: Token.menuText3
    case .lit: isEnabled ? Token.onAccent : Token.menuText3
    }
  }

  var body: some View {
    Button(action: action) {
      Image(web: icon, size: Scale.iconMd)
        .foregroundStyle(ink)
        .frame(width: Scale.hCtlSm, height: Scale.hCtlSm)
        .background(
          Circle().fill(fill)
            .overlay { if style != .quiet { Circle().strokeBorder(Token.ringMenu, lineWidth: 0.5) } }
            .shadow(color: style == .quiet ? .clear : Palette.cardShadow, radius: 1, y: 0.5))
        .contentShape(Circle())
    }
    .buttonStyle(.plain)
    .opacity(isEnabled ? 1 : 0.5)
    .onHover { isHovered = $0 }
    .help(label)
    .accessibilityLabel(label)
  }
}

/// One picked file (`.chat-attach-chip`): its name, how its upload stands and a control to drop it.
/// A failed upload keeps the chip to one line and says why underneath.
struct AttachmentChip: View {
  let item: ReplyFiles.Item
  let remove: () -> Void

  var state: String? {
    switch item.phase {
    case .queued: "Waiting"
    case .uploading(let share): "\(Int((share * 100).rounded()))%"
    case .ready: "Attached"
    case .failed: nil
    }
  }

  var isLive: Bool {
    switch item.phase {
    case .queued, .uploading: true
    default: false
    }
  }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      HStack(spacing: Scale.sp6) {
        Image(web: .attach, size: Scale.iconSm).foregroundStyle(Palette.secondary)
        Text(item.name).foregroundStyle(Token.text).lineLimit(1).truncationMode(.middle).frame(maxWidth: 240, alignment: .leading)
          .help(item.name)
        if case .uploading(let share) = item.phase {
          ProgressView(value: share).progressViewStyle(.linear).tint(Token.accent).frame(width: Scale.sp48)
            .accessibilityLabel("Uploading \(item.name)")
        }
        if let state { Text(state).foregroundStyle(Palette.secondary) }
        Button(action: remove) {
          Image(web: .x, size: Scale.iconXs)
            .foregroundStyle(Palette.secondary)
            .frame(width: Scale.hCtlXs, height: Scale.hCtlXs)
            .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .help("\(isLive ? "Cancel" : "Remove") \(item.name)")
        .accessibilityLabel("\(isLive ? "Cancel" : "Remove") \(item.name)")
      }
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.body)
      .padding(.leading, Scale.sp8)
      .padding(.trailing, Scale.sp4)
      .frame(minHeight: Scale.hCtlSm)
      .background(Capsule().fill(Token.chipFill))
      .overlay(Capsule().strokeBorder(isFailed ? Token.redRing : Token.chipBorder, lineWidth: 1))
      if case .failed(let why) = item.phase {
        Text(why).font(.system(size: Scale.fsMini)).foregroundStyle(Token.red).padding(.horizontal, Scale.sp8)
          .accessibilityAddTraits(.isStaticText)
      }
    }
  }

  var isFailed: Bool { if case .failed = item.phase { true } else { false } }
}
