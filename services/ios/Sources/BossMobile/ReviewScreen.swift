import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI
import WebKit

/// The review page with replies to it: highlight a passage and the replies rise over the page's
/// foot, as the web's narrow sheet does. The page is untrusted; `ProofWeb` keeps its script away
/// from the app and checks every message.
struct ReviewScreen: View {
  let session: Session
  let model: AppModel
  @State private var url: URL?
  @State private var isLoaded = false
  @State private var error: String?
  @State private var attempt = 0
  /// The page is the session's hosted review page, whose key this app has no way to get.
  @State private var isKeyless = false
  @SharedReader(.machines) private var machines

  /// The session's computer, when its changed key is why there is no page.
  var untrusted: DeviceList.Device? { error == nil ? nil : model.devices?.untrusted(session.daemonID) }

  var body: some View {
    Group {
      if isKeyless {
        StaticPage(html: KeylessPage.html(session, links: KeylessPage.Links(session, model: model))) { model.openExternal($0) }
          .ignoresSafeArea(edges: .bottom)
      } else if let url {
        ReviewWithReplies(session: session, model: model, url: url) { attempt += 1 }.id(url)
      } else if !isLoaded {
        ProofCover()
      } else {
        EmptyNote(
          title: error == nil ? "No review page" : "The review page couldn’t be opened", message: error ?? "There is no review page for this head yet.", icon: .proof, isDanger: error != nil
        ) {
          if let untrusted {
            Button("Check \(untrusted.quotedName(machines))…") { model.confirmingComputer = untrusted }.buttonStyle(.pillPrimary)
            Button("Open in browser") { model.openExternal(model.webReviewURL(session)) }.buttonStyle(.pill)
          } else if error != nil {
            Button("Try again") { attempt += 1 }.buttonStyle(.pillPrimary)
          }
          if session.prNumber != nil { Button("Verify again") { model.verifyAgain(session) }.buttonStyle(error == nil ? .pillPrimary : .pill) }
        }
      }
    }
    .findsUntrustedComputer(model, when: error != nil)
    .onChange(of: model.devices?.untrusted(session.daemonID)) { old, new in if old != nil, new == nil, error != nil { attempt += 1 } }
    // Looked up again whenever anything naming the page changes: verify can replace a page at an
    // unchanged head. A failed lookup takes the old page down, so no reply names a page not shown.
    .task(id: [session.id, session.prHeadSHA, session.prProofHeadSHA, session.prProofDigest, session.prProofURL, session.attention.proofURL, String(attempt)]) {
      do {
        url = try await model.router.current.proofViewURL(session)
        error = nil
        isKeyless = false
      } catch is CancellationError {
        return
      } catch {
        url = nil
        isKeyless = error is ProofKeyMissing
        self.error = isKeyless ? nil : error.localizedDescription
      }
      isLoaded = true
    }
  }
}

private struct ReviewWithReplies: View {
  let session: Session
  let model: AppModel
  let url: URL
  /// Looks the page's address up again, so a lapsed view link is minted afresh.
  let lookUpAgain: () -> Void
  @State private var replies = ProofReplies()
  @State private var isOpen = false
  @State private var pageState = ProofPageState.loading
  @State private var attempt = 0
  @SharedReader(.sessions) var list

  static let handle: CGFloat = 48

  /// The replies wait for the review page itself, so they never cover its host's sign-in form.
  var hasPane: Bool { replies.helper != .waiting || isOpen || replies.draftCount > 0 }

  var body: some View {
    GeometryReader { geo in
      ZStack(alignment: .bottom) {
        ProofFrame(url: url, replies: replies, isReplying: isOpen, openInApp: { model.openPullRequest($0, in: list.sessions) }, state: $pageState)
          .id(attempt)
          .overlay { cover }
          // A page that never reports it has drawn shows after 15 seconds, as the web's frame.
          .task(id: attempt) {
            try? await Task.sleep(for: .seconds(15))
            if pageState == .loading { pageState = .shown }
          }
          .ignoresSafeArea(edges: .bottom)
        if hasPane { pane(height: geo.size.height) }
      }
    }
    .onChange(of: replies.draft) { replies.sendMarks() }
    // A highlight opens the replies, as on the web's narrow layout.
    .onChange(of: replies.draftCount) { old, new in if new > old { isOpen = true } }
    .fullScreenCover(item: $replies.marking) { MarkupScreen(marked: $0, done: replies.add) }
    .task { if let marked = MarkupDemo.picture() { replies.marking = marked } }
    .moves(.snappy(duration: 0.3), value: isOpen)
  }

  @ViewBuilder var cover: some View {
    switch pageState {
    case .loading: ProofCover()
    case .shown: EmptyView()
    case .failed(let why), .refused(let why):
      let isRefused = pageState == .refused(why)
      EmptyNote(title: "Couldn’t load the review page", message: why, icon: .proof, isDanger: true) {
        if isRefused {
          Button("Sign in again") {
            Task {
              await ProofWeb.forgetSignIn(for: url)
              pageState = .loading
              attempt += 1
            }
          }
          .buttonStyle(.pillPrimary)
        }
        Button("Try again") {
          pageState = .loading
          lookUpAgain()
          attempt += 1
        }
        .buttonStyle(isRefused ? .pill : .pillPrimary)
        Button("Open in browser") { Platform.open(url) }.buttonStyle(.pill)
      }
      .background(Palette.content)
    }
  }

  func pane(height: CGFloat) -> some View {
    let count = replies.draftCount
    return VStack(spacing: 0) {
      Button { isOpen.toggle() } label: {
        HStack(spacing: Scale.sp8) {
          Image(web: .chat, size: Scale.fs18)
          Text("Chat").font(Face.bodyMedium)
          if count > 0 { Text("\(count) draft").font(Face.mini).foregroundStyle(Palette.secondary) }
          Spacer()
          Image(web: .down, size: Scale.iconMd).rotationEffect(.degrees(isOpen ? 0 : 180)).foregroundStyle(Palette.secondary)
        }
        .foregroundStyle(Palette.title)
        .padding(.horizontal, Scale.sp18)
        .frame(height: Self.handle)
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
      if isOpen {
        RepliesPane(
          session: session, model: model, proofKey: session.prProofHeadSHA.isEmpty ? url.absoluteString : session.prProofHeadSHA,
          replies: replies)
      }
    }
    .frame(height: isOpen ? max(height * 0.7, 300) : Self.handle, alignment: .top)
    .glassEffect(isOpen ? .regular.tint(Palette.content.opacity(0.75)) : .regular.interactive(), in: .rect(cornerRadius: isOpen ? 30 : Self.handle / 2))
    .clipShape(.rect(cornerRadius: isOpen ? 30 : Self.handle / 2))
    .padding(.horizontal, isOpen ? Scale.sp6 : Phone.gutter)
    .padding(.bottom, Scale.sp6)
    .gesture(
      DragGesture(minimumDistance: 20).onEnded { v in
        if v.predictedEndTranslation.height > 80 { isOpen = false } else if v.predictedEndTranslation.height < -80 { isOpen = true }
      })
  }
}

/// The replies: the page's one chat with the quoted passages and their replies at its end, and one
/// Send for them all. Until the chat has a row it offers the agent to start on, and the first Send
/// records it.
private struct RepliesPane: View {
  let session: Session
  let model: AppModel
  let proofKey: String
  @Bindable var replies: ProofReplies
  @SharedReader var chats: ChatList
  @State private var agent = AgentChoice()
  @State private var options = AgentOptions()

  init(session: Session, model: AppModel, proofKey: String, replies: ProofReplies) {
    self.session = session
    self.model = model
    self.proofKey = proofKey
    self.replies = replies
    _chats = SharedReader(.chats(session.id))
  }

  var chatID: String { ProofReply.chatID(sessionID: session.id, proofKey: proofKey) }

  var proofChat: ProofChat {
    ProofChat(
      id: chatID, sessionID: session.id, listed: chats.chats, isRecordedHere: replies.recordedChatID == chatID,
      agentName: agent.agent.isEmpty ? session.agentName : agent.agent)
  }

  var body: some View {
    let shown = proofChat
    if model.capabilities.contains(.machineContent) {
      ChatScreen(session: session, chat: shown.chat, model: model, compose: compose(isRecorded: shown.isRecorded))
        .id(chatID)
        .onChange(of: shown.isListed) { if shown.isListed { replies.recordedChatID = nil } }
        .task { await options.load(session: session, choice: $agent, backend: model.router.current) }
        .task(id: agent.agent) { await options.loadModels(session: session, choice: agent, backend: model.router.current) }
    } else {
      NotVerifiedNote(model: model, session: session)
    }
  }

  func compose(isRecorded: Bool) -> ReplyCompose {
    let isBlank = !isRecorded && replies.draftCount == 0 && replies.helper != .missing
    var start: (() async -> Bool)?
    if !isRecorded { start = { await record() } }
    return ReplyCompose(
      trailing: { _ in AnyView(quotes) },
      notice: AnyView(notices(isRecorded: isRecorded)),
      placeholder: "Other comments…",
      empty: isBlank ? "Highlight text or mark up a picture to reply to it" : "",
      hasReplies: !replies.draft.replied.isEmpty || !replies.pictures.isEmpty,
      take: { typed in take(typed) },
      record: start)
  }

  @ViewBuilder func notices(isRecorded: Bool) -> some View {
    if let notice = replies.notice {
      HStack(alignment: .top, spacing: Scale.sp8) {
        Text(notice).frame(maxWidth: .infinity, alignment: .leading)
        RemoveButton(label: "Dismiss") { replies.notice = nil }
      }
      .font(Face.mini)
      .foregroundStyle(Palette.secondary)
      .padding(Scale.sp12)
      .card(Scale.rXl)
    }
    if replies.helper == .missing, replies.draftCount == 0 {
      Text("This review page was published before replies to it were possible. Copy text from it and paste it into Other comments.")
        .font(Face.mini).foregroundStyle(Palette.secondary)
    }
    if !isRecorded { Flow(spacing: Scale.sp8) { AgentPills(choice: $agent, options: options, fallbackAgent: session.agentName) } }
  }

  var quotes: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      ForEach(Array(replies.draft.quotes.enumerated()), id: \.element.id) { i, q in QuoteCard(number: i + 1, quote: q, replies: replies) }
      ForEach(replies.pictures) { p in
        MarkedPictureCard(marked: p) { replies.marking = p } remove: { replies.pictures.removeAll { $0.id == p.id } }
      }
    }
    .padding(.top, Scale.sp10)
  }

  /// One send's message. The quotes it carries leave the draft as sent, and come back when the send
  /// does not reach the agent.
  func take(_ typed: String) -> (message: String, files: [URL], giveBack: () -> Void) {
    let carried = replies.draft.replied
    let pictures = replies.pictures
    let message = ProofReply.compose(
      quotes: replies.draft.quotes + pictures.map(\.quote), comments: typed, prNumber: session.prNumber ?? 0, headSHA: session.prProofHeadSHA,
      nonce: ProofReply.nonce())
    guard !message.isEmpty else { return (message, [], {}) }
    replies.draft.markSent(carried)
    replies.pictures = []
    return (
      message, pictures.map(\.file),
      { [replies] in
        replies.draft.markReturned(carried)
        replies.pictures = pictures + replies.pictures
      }
    )
  }

  func record() async -> Bool {
    guard await model.recordProofChat(session, chatID: chatID, agent: agent) else { return false }
    replies.recordedChatID = chatID
    return true
  }
}

/// One quote behind Linear's quote bar, and the reply to it.
private struct QuoteCard: View {
  let number: Int
  let quote: ProofQuote
  @Bindable var replies: ProofReplies
  @State private var isOpen = false
  @FocusState private var isFocused: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      HStack(alignment: .top, spacing: Scale.sp4) {
        quoteText
        RemoveButton(label: "Remove quote \(number)") { replies.draft.remove(quote.id) }
      }
      if quote.flagged {
        ErrorNote("Markup or hidden characters in this quote were removed or shown as text. Check it is what you highlighted.")
      }
      TextField(
        "Your reply to quote \(number)", text: Binding(get: { quote.reply }, set: { replies.draft.setReply(quote.id, $0) }),
        prompt: Text("What should we change?").foregroundStyle(Palette.secondary), axis: .vertical
      )
      .font(.body)
      .foregroundStyle(Palette.title)
      .lineLimit(1...12)
      .focused($isFocused)
      .frame(minHeight: 36)
    }
    .padding(Scale.sp14)
    .card()
    .onChange(of: replies.draft.active, initial: true) { if replies.draft.active == quote.id { isFocused = true } }
  }

  /// Plain text, as it came from the page; a long quote shows its ends until opened.
  var quoteText: some View {
    let preview = ProofReply.preview(quote.text)
    return VStack(alignment: .leading, spacing: Scale.sp2) {
      if let preview, !isOpen {
        Text(verbatim: preview.head)
        Button("… +\(preview.hidden)") { isOpen = true }.accessibilityLabel("Show \(preview.hidden) more of quote \(number)")
        Text(verbatim: preview.tail)
      } else {
        Text(verbatim: quote.text)
        if preview != nil { Button("Show less") { isOpen = false }.accessibilityLabel("Collapse quote \(number)") }
      }
    }
    .font(Face.small)
    .foregroundStyle(Palette.secondary)
    .frame(maxWidth: .infinity, alignment: .leading)
    .quoteBar()
    .contentShape(Rectangle())
    .onTapGesture {
      replies.draft.activate(quote.id)
      replies.focus(quote.id)
    }
  }
}

/// The review page as the web view's own page, so its host's sign-in cookie is first-party.
private struct ProofFrame: UIViewRepresentable {
  let url: URL
  let replies: ProofReplies
  /// The replies are up, so nothing the page posts comes from the reader.
  let isReplying: Bool
  let openInApp: (PullRequestRef) -> Bool
  @Binding var state: ProofPageState

  func makeCoordinator() -> ProofPageCoordinator { ProofPageCoordinator(replies: replies, page: url) }

  func makeUIView(context: Context) -> WKWebView {
    let coordinator = context.coordinator
    let view = ProofWeb.makeView(coordinator, marksPictures: true)
    view.isOpaque = false
    view.backgroundColor = .clear
    view.scrollView.contentInset.bottom = 64
    view.scrollView.keyboardDismissMode = .interactive
    coordinator.onState = { [$state] state in $state.wrappedValue = state }
    let touches = TouchRecorder { [weak coordinator] in coordinator?.lastTouch = Date() }
    view.addGestureRecognizer(touches)
    view.load(URLRequest(url: url))
    return view
  }

  func updateUIView(_ view: WKWebView, context: Context) {
    context.coordinator.openInApp = openInApp
    context.coordinator.isReplying = isReplying
  }

  static func dismantleUIView(_ view: WKWebView, coordinator: ProofPageCoordinator) { ProofWeb.dismantle(view) }
}

/// Notes each touch on the page without taking part in any gesture.
private final class TouchRecorder: UIGestureRecognizer, UIGestureRecognizerDelegate {
  let onTouch: () -> Void

  init(onTouch: @escaping () -> Void) {
    self.onTouch = onTouch
    super.init(target: nil, action: nil)
    cancelsTouchesInView = false
    delaysTouchesEnded = false
    delegate = self
  }

  override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) { onTouch() }

  override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
    onTouch()
    state = .failed
  }

  override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) { state = .failed }

  func gestureRecognizer(_ a: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith b: UIGestureRecognizer) -> Bool { true }
}

/// Our own HTML in a web view that runs no script and loads nothing else; a link opens in the
/// browser.
private struct StaticPage: UIViewRepresentable {
  let html: String
  let open: @MainActor (URL) -> Void

  func makeCoordinator() -> Coordinator { Coordinator() }

  func makeUIView(context: Context) -> WKWebView {
    let configuration = WKWebViewConfiguration()
    configuration.defaultWebpagePreferences.allowsContentJavaScript = false
    configuration.websiteDataStore = .nonPersistent()
    let view = WKWebView(frame: .zero, configuration: configuration)
    view.isOpaque = false
    view.backgroundColor = .clear
    view.navigationDelegate = context.coordinator
    return view
  }

  func updateUIView(_ view: WKWebView, context: Context) {
    context.coordinator.open = open
    guard context.coordinator.html != html else { return }
    context.coordinator.html = html
    view.loadHTMLString(html, baseURL: nil)
  }

  @MainActor
  final class Coordinator: NSObject, WKNavigationDelegate {
    var html = ""
    var open: @MainActor (URL) -> Void = { _ in }

    func webView(
      _ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
      decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void
    ) {
      guard let url = action.request.url, url.scheme != "about" else { return decisionHandler(.allow) }
      if action.navigationType == .linkActivated { open(url) }
      decisionHandler(.cancel)
    }
  }
}

/// The summary's shape until the page draws.
struct ProofCover: View {
  var body: some View {
    GeometryReader { geo in
      let width = geo.size.width - Scale.sp24 * 2
      VStack(alignment: .leading, spacing: Scale.sp14) {
        SkeletonBar(width: width, height: 64)
        ForEach([0.92, 0.7, 0.8, 0.6, 0.45, 0.55, 0.7, 0.5], id: \.self) { SkeletonBar(width: width * $0, height: 14) }
      }
      .padding(Scale.sp24)
    }
    .pulsing("Loading the review page")
    .background(Palette.content)
  }
}
