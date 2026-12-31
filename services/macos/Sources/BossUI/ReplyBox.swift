import BossClient
import BossCore
import SwiftUI
import UniformTypeIdentifiers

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
  /// Controls after the paperclip in the box's bar.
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
  /// Controls after the paperclip, as the agent to start a chat on.
  var bar: AnyView?
  /// What comes and goes with the words, after those so that nothing moves.
  var barEnd: AnyView?
  /// False where a Send outside the box sends, so the box has no round one.
  var showsSend = true
  /// False while the chat has no row for files to go to.
  var allowsFiles = true
  var minHeight: CGFloat = 128
  /// Run after Escape gives up the keyboard, to hand it on.
  var leave: (() -> Void)?
  /// Whether what is typed with the keyboard elsewhere on the page goes here.
  var takesStrayTyping = false
  let send: () -> Void
  @State var isPicking = false
  @State var isDropping = false

  var canAttach: Bool { allowsFiles && files.canAttach }

  var isIdle: Bool {
    isSending || (text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !files.items.contains { if case .ready = $0.phase { true } else { false } })
  }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      // The box's name, as the web's `aria-label`; the placeholder is only its prompt.
      GrowingField(label: "Message", text: $text, prompt: placeholder, lines: 2...12) { if !files.isUploading { send() } }
        .padding(.horizontal, Scale.sp6)
        .padding(.vertical, Scale.sp2)
        .frame(minHeight: 72, alignment: .topLeading)
        .focused(focus)
        .background { if takesStrayTyping { ReplyBoxMark() } }
        .startsLineOnShiftReturn()
        .onFieldKey(.escape) {
          // Focus moves once: unfocusing the box as well as focusing the list leaves it on nothing.
          if let leave { leave() } else { focus.wrappedValue = false }
          return .handled
        }
      if !files.items.isEmpty {
        FlowLayout(spacing: Scale.sp6) {
          ForEach(files.items) { item in AttachmentChip(item: item, retry: { files.retry(item.id) }) { files.remove(item.id) } }
        }
        .padding(.horizontal, Scale.sp4)
      }
      if bar != nil || canAttach || showsSend {
        HStack(spacing: Scale.sp6) {
          if canAttach {
            RoundButton(icon: .attach, label: "Attach files", style: .quiet) { isPicking = true }
              .fileImporter(isPresented: $isPicking, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                if case .success(let urls) = result { attach(urls) }
              }
          }
          if let bar { bar }
          if let barEnd { barEnd }
          Spacer()
          if showsSend {
            RoundButton(icon: .up, label: "Send", style: focus.wrappedValue ? .lit : .resting) {
              // The keyboard goes back to the box, so the next reply can be typed, as on the web.
              focus.wrappedValue = true
              if !isIdle { send() }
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
    .overlay { if canAttach { FileDrop(isTargeted: $isDropping, take: attach) } }
  }

  /// Adds the files, and puts the cursor in the message to say what they are about.
  func attach(_ urls: [URL]) {
    guard !urls.isEmpty else { return }
    files.add(urls)
    focus.wrappedValue = true
    // Once more when the file panel or the drag has let go of the keyboard.
    Task {
      try? await Task.sleep(for: .milliseconds(200))
      focus.wrappedValue = true
    }
  }
}

/// The editor of the field holding the keyboard, in the key window or else the open one that has it: a
/// closed window can still hold its field's.
@MainActor func fieldEditor() -> NSTextView? {
  let windows = [NSApp.keyWindow].compactMap { $0 } + NSApp.windows.filter(\.isVisible)
  return windows.lazy.compactMap { $0.firstResponder as? NSTextView }.first(where: \.isFieldEditor)
}

extension View {
  /// A key of the text field this is on, except while an input method composes in it: Return and the
  /// arrows then pick a candidate, and Escape takes back what is composed.
  func onFieldKey(_ key: KeyEquivalent, perform action: @escaping () -> KeyPress.Result) -> some View {
    onKeyPress(key) { fieldEditor()?.hasMarkedText() == true ? .ignored : action() }
  }

  /// Shift-Return starts a line at the cursor, as on the web. A multi-line field's editor turns it
  /// into the same insert-newline command as Return, which SwiftUI answers with `onSubmit`, so the
  /// key is answered here first; Option-Return already reaches the editor as a line break. The key
  /// goes to the editor holding the keyboard, in the key window or else the one that has it.
  func startsLineOnShiftReturn() -> some View {
    onKeyPress(.return, phases: [.down, .repeat]) { press in
      guard press.modifiers == .shift, let editor = fieldEditor() else { return .ignored }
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
  let retry: () -> Void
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
      if case .failed(let why, _) = item.phase {
        HStack(alignment: .firstTextBaseline, spacing: Scale.sp6) {
          Text(why).foregroundStyle(Token.red).accessibilityAddTraits(.isStaticText)
          if item.canRetry { Button("Try again", action: retry).linkButton().accessibilityLabel("Try \(item.name) again") }
        }
        .font(.system(size: Scale.fsMini))
        .padding(.horizontal, Scale.sp8)
      }
    }
  }

  var isFailed: Bool { if case .failed = item.phase { true } else { false } }
}
