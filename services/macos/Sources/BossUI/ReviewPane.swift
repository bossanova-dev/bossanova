import AppKit
import BossClient
import BossCore
import Sharing
import SwiftUI
import WebKit

/// The review page, and replies to it: highlight a passage and a reply box opens beside the page;
/// Send hands every replied quote, and any other comments, to the one chat that answers this proof.
/// The page is untrusted: it runs sandboxed in a frame of a small page of ours, which passes on
/// only messages from that frame, and the app parses each one itself.
struct ProofPane: View {
  let session: Session
  let model: AppModel
  @State var url: URL?
  @State var loaded = false
  @State var error: String?
  @State var attempt = 0
  /// The page is the session's hosted review page, whose key this app has no way to get.
  @State var isKeyless = false

  var body: some View {
    Group {
      if isKeyless {
        KeylessReviewPage(session: session, model: model)
      } else if let url {
        ReviewWithReplies(session: session, model: model, url: url) { attempt += 1 }.id(url)
      } else if !loaded {
        ProgressView("Loading the review page").controlSize(.small)
      } else {
        EmptyState(title: "No review page", message: error ?? "There is no review page for this head yet.", isDanger: error != nil) {
          // One primary action: Try again after a failed lookup, else Verify again.
          if error != nil { Button("Try again") { attempt += 1 }.primaryButton() }
          if session.prNumber != nil {
            if error == nil {
              Button("Verify again") { model.verifyAgain(session) }.primaryButton()
            } else {
              Button("Verify again") { model.verifyAgain(session) }.secondaryButton()
            }
          }
        }
      }
    }
    // Verify can publish or replace a page at an unchanged head, so the page is looked up again
    // whenever anything naming it changes. A failed lookup unmounts the previous page, so the
    // error shows and no reply goes out tagged with a proof the page on screen is not.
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
      loaded = true
    }
  }
}

/// What the replies pane and the frame share: the draft, whether the page's highlight helper
/// answered, and the latest notice.
@MainActor
@Observable
final class ProofReplies {
  enum Helper { case waiting, ready, missing }

  var draft = ReplyDraft()
  var helper = Helper.waiting
  var notice: String?
  /// The chat a first Send recorded, until the chat list names it.
  var recordedChatID: String?
  @ObservationIgnored var lastQuote = Date.distantPast
  @ObservationIgnored var post: (([String: Any]) -> Void)?

  static let unfocused =
    "Ignored a quote the review page sent while you were not using it. Highlight the text yourself to reply to it."
  static let burst = "Ignored quotes that arrived faster than anyone can highlight."
  static let full = "This draft holds \(ReplyDraft.maxQuotes) quotes. Send or remove some first."

  /// A message from the frame. A quote or a click on a mark counts only while the reader is in the
  /// page, so a page can never pull the keyboard out of a reply by posting on its own.
  func receive(_ message: ProofFrameMessage, focused: Bool, now: Date = Date()) {
    switch message {
    case .ready:
      helper = .ready
      sendMarks()
    case .open(let id):
      guard focused else { return notice = Self.unfocused }
      draft.activate(id)
    case .quote(let q):
      guard focused else { return notice = Self.unfocused }
      guard now.timeIntervalSince(lastQuote) >= 0.3 else { return notice = Self.burst }
      guard !draft.isFull else { return notice = Self.full }
      lastQuote = now
      draft.highlight(q)
      sendMarks()
    }
  }

  func loaded() {
    helper = .waiting
    Task {
      try? await Task.sleep(for: .seconds(3))
      if helper == .waiting { helper = .missing }
    }
  }

  func sendMarks() {
    post?([
      "type": "proof:quote:marks", "v": 1,
      "marks": draft.marks.map { m -> [String: Any] in
        var d: [String: Any] = ["id": m.id, "state": m.state]
        if let n = m.n { d["n"] = n }
        return d
      },
    ])
  }

  func focus(_ id: String, at: Double = 0.3) {
    post?(["type": "proof:quote:focus", "v": 1, "id": id, "at": at])
  }
}

struct ReviewWithReplies: View {
  let session: Session
  let model: AppModel
  let url: URL
  /// Looks the page's address up again, so a lapsed view link is minted afresh.
  var lookUpAgain: () -> Void = {}
  @State var replies = ProofReplies()
  @State var isSheetOpen = false
  @SharedReader(.sessions) var sessions
  @State var pageState = ProofFrame.PageState.loading
  /// Bumped by Try again, which loads the page afresh.
  @State var attempt = 0
  @Environment(\.accessibilityReduceMotion) var reduceMotion
  @AppStorage("proofRepliesWidth") var repliesWidth = ColumnRange.proofReplies.initial

  /// The width from which the replies pane sits beside the page (the web's proof-view query).
  static let sideBySideWidth: CGFloat = 1024

  var pane: some View {
    RepliesPane(
      session: session, model: model, proofKey: session.prProofHeadSHA.isEmpty ? url.absoluteString : session.prProofHeadSHA,
      replies: replies)
  }

  /// The pane as the web's narrow sheet: its handle across the page's foot, and the pane above it
  /// at seven tenths of the height while open.
  func sheet(height: CGFloat) -> some View {
    let count = replies.draft.quotes.count
    return VStack(spacing: 0) {
      Button { isSheetOpen.toggle() } label: {
        HStack(spacing: Scale.sp8) {
          Text("Chat").font(.system(size: Scale.fsSmall, weight: .medium)).foregroundStyle(Palette.title)
          if count > 0 {
            Text("\(count) draft").font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
          }
          Spacer()
          Image(web: .down, size: Scale.iconMd).rotationEffect(.degrees(isSheetOpen ? 0 : 180)).foregroundStyle(Palette.secondary)
        }
        .padding(.leading, Scale.sp18)
        .padding(.trailing, Scale.sp8)
        .frame(height: Scale.hBar)
        .background(Palette.content)
        .overlay(alignment: .bottom) { if isSheetOpen { Rectangle().fill(Token.borderPanel).frame(height: 1) } }
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .accessibilityValue(isSheetOpen ? "Expanded" : "Collapsed")
      if isSheetOpen { pane }
    }
    .frame(height: isSheetOpen ? height * 0.7 : Scale.hBar, alignment: .top)
    // Square and edge to edge over a hairline, as the header bar above the page.
    .background(Palette.content)
    .clipped()
    .overlay(alignment: .top) { Rectangle().fill(Token.borderPanel).frame(height: 1) }
    .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: isSheetOpen)
  }

  /// Beside a review page the replies pane always shows, as on the web: empty, it says how to
  /// start a reply. Under 1024 points of its own width the page keeps the width and the pane
  /// becomes a sheet over its foot, closed to its handle until opened, as the web's below its
  /// container breakpoint. The page stays in one place in either layout, so it never reloads.
  var body: some View {
    GeometryReader { geo in
      let isWide = geo.size.width >= Self.sideBySideWidth
      let paneWidth = ColumnRange.proofReplies.clamp(repliesWidth)
      ZStack(alignment: isWide ? .trailing : .bottom) {
        ProofFrame(url: url, replies: replies, openInApp: { model.openPullRequest($0, in: sessions.sessions) }, state: $pageState)
          .id(attempt)
          .overlay {
            switch pageState {
            case .loading: ProofCover()
            case .shown: EmptyView()
            case .failed(let why), .refused(let why):
              ZStack {
                Palette.content
                EmptyState(title: "Couldn’t load the review page", message: why, isDanger: true) {
                  // One primary action: Sign in again after a refusal, else Try again.
                  let isRefused = pageState == .refused(why)
                  if isRefused {
                    Button("Sign in again") {
                      Task {
                        await ProofFrame.forgetSignIn(for: url)
                        pageState = .loading
                        attempt += 1
                      }
                    }
                    .primaryButton()
                  }
                  let retry = Button("Try again") {
                    pageState = .loading
                    lookUpAgain()
                    attempt += 1
                  }
                  if isRefused { retry.secondaryButton() } else { retry.primaryButton() }
                  Button("Open in Browser") { NSWorkspace.shared.open(url) }.secondaryButton()
                }
              }
            }
          }
          // As the web's frame, a page that never reports it has drawn shows after 15 seconds.
          .task(id: attempt) {
            try? await Task.sleep(for: .seconds(15))
            if pageState == .loading { pageState = .shown }
          }
          .padding(.trailing, isWide ? paneWidth + 1 : 0)
          .padding(.bottom, isWide ? 0 : Scale.hBar)
        if isWide {
          HStack(spacing: 0) {
            ResizeHandle(width: $repliesWidth, range: .proofReplies, column: .trailing, label: "Resize the replies pane")
            pane.frame(width: paneWidth)
          }
        } else {
          sheet(height: geo.size.height)
        }
      }
    }
    .onChange(of: replies.draft) { replies.sendMarks() }
  }
}

/// The review page's chat as the replies pane shows it: its row once the chat list names it, else
/// a chat to start on the chosen agent. Recorded here bridges the first Send recording the chat and
/// the list naming it; once listed, the list decides, so a chat deleted later is recorded again.
struct ProofChat: Equatable {
  let chat: Chat
  let isListed: Bool
  let isRecorded: Bool

  init(id: String, sessionID: String, listed: [Chat], isRecordedHere: Bool, agentName: String) {
    if let row = listed.first(where: { $0.id == id }) {
      chat = row
      isListed = true
      isRecorded = true
    } else {
      chat = Chat(id: id, sessionID: sessionID, title: "", agentName: agentName, status: .stopped)
      isListed = false
      isRecorded = isRecordedHere
    }
  }
}

/// The replies pane (features/sessions/components/ProofReplies.tsx): the review page's one chat,
/// drawn as the Chats tab draws a chat, with the quoted passages and their replies at the end of
/// the conversation, notices over Other comments, and one full-width Send under it. Until the chat
/// has a row the pane offers the agent to start it on, and the first Send records it.
struct RepliesPane: View {
  let session: Session
  let model: AppModel
  let proofKey: String
  @Bindable var replies: ProofReplies
  @SharedReader var chats: ChatList
  @State var agent = AgentChoice()
  @State var agents: [String] = []
  @State var models: [AgentModel] = []
  @FocusState var focused: String?

  init(session: Session, model: AppModel, proofKey: String, replies: ProofReplies) {
    self.session = session
    self.model = model
    self.proofKey = proofKey
    self.replies = replies
    _chats = SharedReader(.chats(session.id))
  }

  var chatID: String { ProofReply.chatID(sessionID: session.id, proofKey: proofKey) }
  var machineID: String { session.daemonID.isEmpty ? "local" : session.daemonID }

  var proofChat: ProofChat {
    ProofChat(
      id: chatID, sessionID: session.id, listed: chats.chats, isRecordedHere: replies.recordedChatID == chatID,
      agentName: agent.agent.isEmpty ? session.agentName : agent.agent)
  }

  var body: some View {
    let shown = proofChat
    TranscriptView(session: session, chat: shown.chat, model: model, compose: compose(isRecorded: shown.isRecorded))
      .id(chatID)
      .background(Palette.content)
      .onChange(of: replies.draft.active) {
        if let a = replies.draft.active { focused = a }
      }
      .onChange(of: shown.isListed) {
        if shown.isListed { replies.recordedChatID = nil }
      }
      .task {
        agents = (try? await model.router.current.agents(machineID: machineID)) ?? []
        if agent.agent.isEmpty, agents.contains(session.agentName) { agent.agent = session.agentName }
      }
      .task(id: agent.agent) {
        let name = agent.agent.isEmpty ? (session.agentName.isEmpty ? "claude" : session.agentName) : agent.agent
        models = (try? await model.router.current.agentModels(machineID: machineID, agent: name)) ?? []
      }
  }

  /// The web's compose override for the proof's chat (ProofReplies.tsx `useProofCompose`).
  func compose(isRecorded: Bool) -> ReplyCompose {
    ReplyCompose(
      trailing: { send in AnyView(quotes(send: send)) },
      above: AnyView(notices),
      placeholder: "Other comments…",
      take: take,
      sendLabel: { typed, files in
        ProofReply.sendLabel(
          replied: replies.draft.replied.count, comment: !typed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, files: files)
      },
      bar: isRecorded ? nil : AnyView(pills),
      start: isRecorded ? nil : ReplyCompose.Start(empty: AnyView(emptyLine), record: record))
  }

  @ViewBuilder var notices: some View {
    if let notice = replies.notice {
      HStack(alignment: .top, spacing: Scale.sp8) {
        Text(notice).frame(maxWidth: .infinity, alignment: .leading)
        Button { replies.notice = nil } label: { Image(web: .x, size: Scale.iconSm) }
          .buttonStyle(.plain)
          .accessibilityLabel("Dismiss")
      }
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.secondary)
      .padding(.horizontal, Scale.sp8)
      .padding(.vertical, Scale.sp6)
      .background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(Palette.card))
    }
    if replies.helper == .missing && replies.draft.quotes.isEmpty {
      Text("This review page was published before replies to it were possible. Copy text from it and paste it into Other comments.")
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.secondary)
    }
  }

  /// What the conversation shows until the chat exists: how to start a reply, unless the draft
  /// has quotes or the page cannot take highlights.
  @ViewBuilder var emptyLine: some View {
    if replies.draft.quotes.isEmpty && replies.helper != .missing {
      Text("Highlight text in the report to reply to it")
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.secondary)
        .multilineTextAlignment(.center)
        .frame(maxWidth: .infinity)
        .padding(.horizontal, Scale.sp8)
    }
  }

  @ViewBuilder func quotes(send: @escaping () -> Void) -> some View {
    if !replies.draft.quotes.isEmpty {
      VStack(alignment: .leading, spacing: Scale.sp10) {
        ForEach(Array(replies.draft.quotes.enumerated()), id: \.element.id) { i, q in
          QuoteCard(number: i + 1, quote: q, isActive: replies.draft.active == q.id, replies: replies, focused: $focused, send: send)
        }
      }
      .padding(.top, Scale.sp10)
    }
  }

  /// The agent, model and effort to start the chat on, in Other comments' bar; effort gives way
  /// first, then the model, as the pane narrows.
  var pills: some View {
    ViewThatFits(in: .horizontal) {
      AgentPills(choice: $agent, agents: agents, models: models, fallbackAgent: session.agentName)
      AgentPills(choice: $agent, agents: agents, models: models, fallbackAgent: session.agentName, showsEffort: false)
      AgentPills(
        choice: $agent, agents: agents, models: models, fallbackAgent: session.agentName, showsModel: false, showsEffort: false)
    }
  }

  /// One send's message: the replied quotes and the typed comments. The quotes it carries leave the
  /// draft as sent, and come back when the send does not reach the agent.
  func take(_ typed: String) -> (message: String, giveBack: () -> Void) {
    let carried = replies.draft.replied
    let message = ProofReply.compose(
      quotes: replies.draft.quotes, comments: typed, prNumber: session.prNumber ?? 0, headSHA: session.prProofHeadSHA,
      nonce: ProofReply.nonce())
    guard !message.isEmpty else { return (message, {}) }
    replies.draft.markSent(carried)
    return (message, { [replies] in replies.draft.markReturned(carried) })
  }

  /// The first Send's step: records the chat on the chosen agent, resuming one that existed.
  func record() async -> Bool {
    guard await model.recordProofChat(session, chatID: chatID, agent: agent) else { return false }
    replies.recordedChatID = chatID
    return true
  }
}

/// One quote and the reply to it (ProofQuoteList.tsx `.proof-quote`), in the same box as Other
/// comments: the quote dimmed behind a bar at the top, its remove button beside it, and a
/// borderless reply under it.
struct QuoteCard: View {
  let number: Int
  let quote: ProofQuote
  let isActive: Bool
  @Bindable var replies: ProofReplies
  var focused: FocusState<String?>.Binding
  /// Sends every reply, as the pane's Send does.
  let send: () -> Void
  @State var isOpen = false
  @State var isRemoveHovered = false

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      HStack(alignment: .top, spacing: Scale.sp4) {
        quoteText
        Button { replies.draft.remove(quote.id) } label: {
          Image(web: .x, size: Scale.iconMd)
            .foregroundStyle(isRemoveHovered ? Token.text : Palette.tertiary)
            .frame(width: Scale.hCtlSm, height: Scale.hCtlSm)
            .background(Circle().fill(isRemoveHovered ? Token.hover : .clear))
            .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .onHover { isRemoveHovered = $0 }
        .help("Remove this quote")
        .accessibilityLabel("Remove quote \(number)")
      }
      if quote.flagged {
        Text("Markup or hidden characters in this quote were removed or shown as text. Check it is what you highlighted.")
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Token.red)
          .padding(.horizontal, Scale.sp6)
      }
      TextField(
        "Your reply to quote \(number)", text: Binding(get: { quote.reply }, set: { replies.draft.setReply(quote.id, $0) }),
        prompt: Text("What should we change?").foregroundStyle(Palette.secondary), axis: .vertical
      )
      .textFieldStyle(.plain)
      .font(.system(size: Scale.fsRegular))
      .foregroundStyle(Token.text)
      .lineLimit(1...12)
      .padding(.horizontal, Scale.sp6)
      .padding(.vertical, Scale.sp2)
      .focused(focused, equals: quote.id)
      // As on the web: Return sends the replies (Shift-Return and Option-Return start a new line),
      // and Escape in an empty reply drops the quote.
      .onSubmit(send)
      .startsLineOnShiftReturn()
      .onExitCommand {
        if quote.reply.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { replies.draft.remove(quote.id) }
      }
    }
    .padding(Scale.sp12)
    .replyCard()
  }

  /// The quote as plain text (it came from the page), a long one shortened to its start and end
  /// until opened, behind Linear's quote bar.
  var quoteText: some View {
    let preview = ProofReply.preview(quote.text)
    return VStack(alignment: .leading, spacing: 0) {
      if let preview, !isOpen {
        Text(verbatim: preview.head)
        moreButton("… +\(preview.hidden)", label: "Show \(preview.hidden) more of quote \(number)")
        Text(verbatim: preview.tail)
      } else {
        Text(verbatim: quote.text)
        if preview != nil { moreButton("Show less", label: "Collapse quote \(number)") }
      }
    }
    .font(.system(size: Scale.fsSmall))
    .foregroundStyle(Palette.secondary)
    .lineSpacing(Scale.sp4)
    .textSelection(.enabled)
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.leading, Scale.sp16)
    .padding(.trailing, Scale.sp6)
    .overlay(alignment: .leading) {
      RoundedRectangle(cornerRadius: Scale.r2xs).fill(Token.quoteBar).frame(width: Scale.sp4).padding(.vertical, Scale.sp2)
    }
    .contentShape(Rectangle())
    .onTapGesture {
      replies.draft.activate(quote.id)
      replies.focus(quote.id)
    }
  }

  func moreButton(_ title: String, label: String) -> some View {
    Button(title) { isOpen.toggle() }
      .buttonStyle(.plain)
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.tertiary)
      .accessibilityLabel(label)
  }
}

/// The review page, loaded as the web view's own page rather than framed. A framed page is a
/// third-party frame, and WebKit sends it its host's sign-in cookie only after granting it
/// storage access, which it does only when the reader uses a sign-in popup; a reader already
/// signed in never does, and stays at the page's sign-in gate. As the web view's own page the
/// cookie is first-party, and a reader who is signed out signs in right here, through the host's
/// own redirects.
///
/// The page is untrusted. The highlight helper runs in a script world of its own, the only world
/// that can reach the app, and the app checks every message itself. A link to another site opens
/// in the default browser.
struct ProofFrame: NSViewRepresentable {
  let url: URL
  let replies: ProofReplies
  /// Opens a PR the page links in the app, its session, and says whether it could.
  var openInApp: (PullRequestRef) -> Bool = { _ in false }
  /// Until the page draws the pane shows the theme and a skeleton, and a page that cannot load
  /// says so, instead of the web view's white.
  @Binding var state: PageState

  enum PageState: Equatable {
    case loading, shown
    case failed(String)
    /// The host refused this viewer's sign-in; signing in afresh may pick an account it allows.
    case refused(String)
  }

  /// What an error answer to the page means, in place of the host's bare error text. Nil for an
  /// answer the pane shows.
  static func failure(status: Int, url: URL?) -> PageState? {
    switch status {
    case ..<400: return nil
    case 401, 403:
      return .refused("The review host refused this sign-in. Sign in again with an account it allows, or open the page in your browser.")
    case 404: return .failed("The review page isn’t there. It may still be publishing, or its link has lapsed.")
    default: return .failed("The review host answered \(status) for \(url?.host() ?? "the page").")
    }
  }

  /// Forgets the sign-in cookies of the page's host and of Cloudflare Access, so the next load
  /// asks again and the reader can choose the account.
  @MainActor
  static func forgetSignIn(for url: URL) async {
    let store = WKWebsiteDataStore.default()
    let host = url.host() ?? ""
    let records = await store.dataRecords(ofTypes: [WKWebsiteDataTypeCookies])
    let mine = records.filter { r in
      host.hasSuffix(r.displayName) || r.displayName.hasSuffix("cloudflareaccess.com")
    }
    await store.removeData(ofTypes: [WKWebsiteDataTypeCookies], for: mine)
  }

  func makeCoordinator() -> Coordinator { Coordinator(replies: replies, page: url) }

  func updateNSView(_ view: WKWebView, context: Context) { context.coordinator.openInApp = openInApp }

  /// Where the helper runs: page scripts cannot reach its bridge to the app.
  static let world = WKContentWorld.world(name: "review-replies")

  /// Each pane has its own web view, so two windows can show review pages at once. Every web view
  /// keeps its cookies in the default store, so one sign-in covers them all.
  func makeNSView(context: Context) -> WKWebView {
    let configuration = WKWebViewConfiguration()
    let controller = configuration.userContentController
    controller.addUserScript(
      WKUserScript(source: Self.helper, injectionTime: .atDocumentEnd, forMainFrameOnly: true, in: Self.world))
    controller.add(context.coordinator, contentWorld: Self.world, name: "proofQuote")
    let view = WKWebView(frame: .zero, configuration: configuration)
    view.uiDelegate = context.coordinator
    view.navigationDelegate = context.coordinator
    context.coordinator.view = view
    context.coordinator.onState = { [$state] state in $state.wrappedValue = state }
    replies.post = { [weak coordinator = context.coordinator] message in coordinator?.post(message) }
    view.load(URLRequest(url: url))
    return view
  }

  /// The controller holds its handler strongly, so the handler goes with the view.
  static func dismantleNSView(_ view: WKWebView, coordinator: Coordinator) {
    view.configuration.userContentController.removeScriptMessageHandler(forName: "proofQuote", contentWorld: world)
    view.stopLoading()
  }

  /// The helper with its bridge: it posts to the app's handler, and the app delivers its own
  /// messages through `bossDeliver`, both in the helper's world only.
  static let helper = """
    (() => {
      let receive = null
      window.bossDeliver = (m) => { if (receive) receive(m) }
      const bridge = {
        postMessage: (m) => window.webkit.messageHandlers.proofQuote.postMessage(JSON.parse(JSON.stringify(m))),
        listen: (fn) => { receive = fn },
      }
      ;(\(ProofQuoteSource.function))(document, bridge)
    })()
    """

  @MainActor
  final class Coordinator: NSObject, WKScriptMessageHandler, WKUIDelegate, WKNavigationDelegate {
    let replies: ProofReplies
    let page: URL
    weak var view: WKWebView?
    var onState: (PageState) -> Void = { _ in }
    var openInApp: (PullRequestRef) -> Bool = { _ in false }

    /// A link a review page follows out of itself: a PR with a session opens there, in the app;
    /// any other PR opens on its git host, and anything else as it is, in the default browser.
    func follow(_ url: URL) {
      if let pr = PullRequestRef(url) {
        if openInApp(pr) { return }
        if let forge = pr.forgeURL {
          NSWorkspace.shared.open(forge)
          return
        }
      }
      NSWorkspace.shared.open(url)
    }

    init(replies: ProofReplies, page: URL) {
      self.replies = replies
      self.page = page
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
      guard message.webView === view, message.world == ProofFrame.world, message.frameInfo.isMainFrame,
        let parsed = ProofFrameMessage.parse(message.body)
      else { return }
      replies.receive(parsed, focused: isReaderInPage)
    }

    /// In the page as the reader sees it: the page has the keyboard and its window is the key one.
    var isReaderInPage: Bool {
      guard let view, let window = view.window, window.isKeyWindow, let responder = window.firstResponder as? NSView
      else { return false }
      return responder === view || responder.isDescendant(of: view)
    }

    func post(_ message: [String: Any]) {
      guard let data = try? JSONSerialization.data(withJSONObject: message), let json = String(data: data, encoding: .utf8)
      else { return }
      view?.evaluateJavaScript("window.bossDeliver && window.bossDeliver(\(json))", in: nil, in: ProofFrame.world)
    }

    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
      if webView === view { onState(.loading) }
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
      if webView === view { onState(.failed(error.localizedDescription)) }
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
      // A navigation the app cancelled, a link sent to the browser or an error page held back, is
      // not a failure of its own.
      let e = error as NSError
      guard webView === view, e.code != NSURLErrorCancelled, !(e.domain == "WebKitErrorDomain" && e.code == 102)
      else { return }
      onState(.failed(error.localizedDescription))
    }

    /// An error answer for the page itself shows as the pane's failure, never as the host's bare
    /// text on the web view's own background.
    func webView(
      _ webView: WKWebView, decidePolicyFor response: WKNavigationResponse,
      decisionHandler: @escaping @MainActor (WKNavigationResponsePolicy) -> Void
    ) {
      if webView === view, response.isForMainFrame, let http = response.response as? HTTPURLResponse,
        let failure = ProofFrame.failure(status: http.statusCode, url: http.url)
      {
        onState(failure)
        return decisionHandler(.cancel)
      }
      decisionHandler(.allow)
    }

    /// A page has drawn; when it is a review page, not a step of signing in, the helper is told the
    /// app is here.
    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
      guard webView === view else { return }
      onState(.shown)
      guard let url = webView.url, url.host == page.host, !url.path.hasPrefix("/_signin") else { return }
      replies.loaded()
      post(["type": "proof:quote:hello", "v": 1])
    }

    /// Whether the pane shows a review page itself, not a step of signing in to its host.
    func isOnReviewPage(_ webView: WKWebView) -> Bool {
      guard let url = webView.url else { return false }
      return url.host == page.host && !url.path.hasPrefix("/_signin")
    }

    /// Signing in moves through the host's redirects, its sign-in page and the identity provider's
    /// own pages, links and forms, all of which stay here so the sign-in lands back in the pane. A
    /// link the reader follows from a review page to another site opens in the default browser.
    func webView(
      _ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
      decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void
    ) {
      guard let url = action.request.url else { return decisionHandler(.cancel) }
      let isFrame = action.targetFrame?.isMainFrame == false
      if url.scheme != "https", url.absoluteString != "about:blank", !isFrame { return decisionHandler(.cancel) }
      if action.navigationType == .linkActivated, !isFrame, url.host != page.host, isOnReviewPage(webView) {
        follow(url)
        return decisionHandler(.cancel)
      }
      decisionHandler(.allow)
    }

    /// A review page asking for a new window gets the default browser, https only; a sign-in page
    /// asking for one gets this pane, so the sign-in comes back here.
    func webView(
      _ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction,
      windowFeatures: WKWindowFeatures
    ) -> WKWebView? {
      guard let url = httpsURL(action.request.url?.absoluteString) else { return nil }
      if isOnReviewPage(webView) { follow(url) } else { webView.load(URLRequest(url: url)) }
      return nil
    }
  }
}

/// What the review page's box shows until the page draws (the web's ProofCover and
/// SummarySkeleton): the theme's ground and the summary's shape, pulsing.
struct ProofCover: View {
  @Environment(\.accessibilityReduceMotion) var reduceMotion

  var body: some View {
    ZStack(alignment: .top) {
      Palette.content
      VStack(alignment: .leading, spacing: Scale.sp32) {
          block(height: 64)
          HStack(alignment: .top, spacing: Scale.sp32) {
            VStack(alignment: .leading, spacing: Scale.sp12) {
              block(height: 12, fraction: 0.92)
              block(height: 12, fraction: 0.7)
              VStack(alignment: .leading, spacing: Scale.sp24) {
                block(height: 14, fraction: 0.6)
                block(height: 14, fraction: 0.45)
                block(height: 14, fraction: 0.55)
              }
              .padding(.top, Scale.sp16)
            }
            VStack(alignment: .leading, spacing: Scale.sp12) {
              ForEach([0.7, 0.5, 0.6], id: \.self) { f in
                VStack(alignment: .leading, spacing: Scale.sp8) {
                  RoundedRectangle(cornerRadius: Scale.r3xs).fill(Palette.skeleton).frame(width: 52, height: 9)
                  block(height: 14, fraction: f)
                }
              }
            }
            .frame(width: 220)
          }
        }
        .frame(maxWidth: 880)
        .padding(Scale.sp24)
        // The ground's colour over the shape at half strength draws the shape at half opacity.
        .overlay { PulsingVeil(color: Palette.content, isOn: !reduceMotion) }
        .accessibilityHidden(true)
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel("Loading the review page")
  }

  func block(height: CGFloat, fraction: CGFloat = 1) -> some View {
    GeometryReader { geo in
      RoundedRectangle(cornerRadius: Scale.r3xs).fill(Palette.skeleton).frame(width: geo.size.width * fraction, height: height)
    }
    .frame(height: height)
  }
}

/// A veil of one colour fading to half strength and back, as the web pulses its skeletons. The fade
/// is a Core Animation on the veil's own layer: a SwiftUI animation repeating forever has the
/// window's whole view graph update every frame, which a long conversation beside it cannot afford.
struct PulsingVeil: NSViewRepresentable {
  let color: Color
  var isOn = true

  func makeNSView(context: Context) -> Veil { Veil() }

  func updateNSView(_ veil: Veil, context: Context) {
    veil.color = color
    veil.needsDisplay = true
    veil.pulses = isOn
  }

  final class Veil: NSView {
    static let pulseKey = "pulse"
    var color: Color?
    var pulses = false {
      didSet { if pulses != oldValue { updatePulse() } }
    }

    init() {
      super.init(frame: .zero)
      wantsLayer = true
      layer?.opacity = 0
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    override var wantsUpdateLayer: Bool { true }

    /// Called again when the appearance changes, so the veil follows light and dark.
    override func updateLayer() {
      layer?.backgroundColor = color.map { Token.appKit($0).cgColor }
    }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    /// A layer leaving its window drops its animations, so a return starts the pulse again.
    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      updatePulse()
    }

    func updatePulse() {
      guard let layer else { return }
      guard pulses, window != nil else {
        layer.removeAnimation(forKey: Self.pulseKey)
        return
      }
      guard layer.animation(forKey: Self.pulseKey) == nil else { return }
      let pulse = CABasicAnimation(keyPath: "opacity")
      pulse.fromValue = 0
      pulse.toValue = 0.5
      pulse.duration = 0.8
      pulse.autoreverses = true
      pulse.repeatCount = .infinity
      pulse.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
      layer.add(pulse, forKey: Self.pulseKey)
    }
  }
}
