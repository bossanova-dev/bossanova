import BossCore
import Foundation
import WebKit
#if canImport(AppKit)
import AppKit
#else
import UIKit
#endif

public enum ProofPageState: Equatable {
  case loading, shown
  case failed(String)
  /// The host refused this viewer's sign-in; signing in afresh may pick an account it allows.
  case refused(String)
}

/// What both apps' review pages share: the world the highlight helper runs in, its bridge, and
/// what an answer from the page's host means.
public enum ProofWeb {
  /// Where the helper runs: page scripts cannot reach its bridge to the app.
  @MainActor public static let world = WKContentWorld.world(name: "review-replies")

  /// The helper with its bridge: it posts to the app's handler, and the app delivers its own
  /// messages through `bossDeliver`, both in the helper's world only.
  public static let helper = """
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

  /// What an error answer to the page means, in place of the host's bare error text. Nil for an
  /// answer the pane shows.
  public static func failure(status: Int, url: URL?) -> ProofPageState? {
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
  public static func forgetSignIn(for url: URL) async {
    let store = WKWebsiteDataStore.default()
    let host = url.host() ?? ""
    let records = await store.dataRecords(ofTypes: [WKWebsiteDataTypeCookies])
    let mine = records.filter { r in
      host.hasSuffix(r.displayName) || r.displayName.hasSuffix("cloudflareaccess.com")
    }
    await store.removeData(ofTypes: [WKWebsiteDataTypeCookies], for: mine)
  }

  /// A web view on `page` with the helper in its own world, reporting to `coordinator`. Every one
  /// keeps its cookies in the default store, so one sign-in covers them all. With `marksPictures`
  /// each picture on the page has a Mark up button.
  @MainActor
  public static func makeView(_ coordinator: ProofPageCoordinator, marksPictures: Bool = false) -> WKWebView {
    let configuration = WKWebViewConfiguration()
    let controller = configuration.userContentController
    controller.addUserScript(WKUserScript(source: helper, injectionTime: .atDocumentEnd, forMainFrameOnly: true, in: world))
    if marksPictures {
      controller.addUserScript(WKUserScript(source: ProofPictures.helper, injectionTime: .atDocumentEnd, forMainFrameOnly: true, in: world))
    }
    controller.add(coordinator, contentWorld: world, name: "proofQuote")
    let view = WKWebView(frame: .zero, configuration: configuration)
    view.uiDelegate = coordinator
    view.navigationDelegate = coordinator
    coordinator.view = view
    coordinator.replies.post = { [weak coordinator] message in coordinator?.post(message) }
    return view
  }

  /// The controller holds its handler strongly, so the handler goes with the view.
  @MainActor
  public static func dismantle(_ view: WKWebView) {
    view.configuration.userContentController.removeScriptMessageHandler(forName: "proofQuote", contentWorld: world)
    view.stopLoading()
  }
}

/// The review page's one listener: it checks every message from the page and keeps what the page
/// may do to itself, links out of it going to the browser.
@MainActor
public final class ProofPageCoordinator: NSObject, WKScriptMessageHandler, WKUIDelegate, WKNavigationDelegate {
  public let replies: ProofReplies
  public let page: URL
  public weak var view: WKWebView?
  public var onState: (ProofPageState) -> Void = { _ in }
  public var openInApp: (PullRequestRef) -> Bool = { _ in false }

  /// A link a review page follows out of itself: a PR with a session opens there, in the app;
  /// any other PR opens on its git host, and anything else as it is, in the default browser.
  public func follow(_ url: URL) {
    if let pr = PullRequestRef(url) {
      if openInApp(pr) { return }
      if let forge = pr.forgeURL {
        Platform.open(forge)
        return
      }
    }
    Platform.open(url)
  }

  public init(replies: ProofReplies, page: URL) {
    self.replies = replies
    self.page = page
  }

  public func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
    guard message.webView === view, message.world == ProofWeb.world, message.frameInfo.isMainFrame,
      let parsed = ProofFrameMessage.parse(message.body)
    else { return }
    replies.receive(parsed, focused: isReaderInPage)
  }

  /// Whether the reader is in the page rather than in a reply, as each app can tell.
  public var isReaderInPage: Bool {
    guard let view, let window = view.window, window.isKeyWindow else { return false }
    #if canImport(AppKit)
    // The page has the keyboard.
    guard let responder = window.firstResponder as? NSView else { return false }
    return responder === view || responder.isDescendant(of: view)
    #else
    return Self.isTouched(lastTouch: lastTouch, isReplying: isReplying)
    #endif
  }

  #if !canImport(AppKit)
  /// The replies have the reader's attention: their sheet is up.
  public var isReplying = false
  /// When a finger was last on the page.
  public var lastTouch = Date.distantPast

  /// A phone has no pointer or keyboard to place the reader by, so they are in the page while no
  /// reply is up over it and a finger was on it lately. A page cannot make a touch, so it cannot
  /// quote itself.
  public static func isTouched(lastTouch: Date, isReplying: Bool, now: Date = Date()) -> Bool {
    !isReplying && now.timeIntervalSince(lastTouch) < 60
  }
  #endif

  public func post(_ message: [String: Any]) {
    guard let data = try? JSONSerialization.data(withJSONObject: message), let json = String(data: data, encoding: .utf8)
    else { return }
    view?.evaluateJavaScript("window.bossDeliver && window.bossDeliver(\(json))", in: nil, in: ProofWeb.world)
  }

  public func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
    if webView === view { onState(.loading) }
  }

  public func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
    if webView === view { onState(.failed(error.localizedDescription)) }
  }

  public func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
    // A navigation the app cancelled, a link sent to the browser or an error page held back, is
    // not a failure of its own.
    let e = error as NSError
    guard webView === view, e.code != NSURLErrorCancelled, !(e.domain == "WebKitErrorDomain" && e.code == 102)
    else { return }
    onState(.failed(error.localizedDescription))
  }

  /// An error answer for the page itself shows as the pane's failure, never as the host's bare
  /// text on the web view's own background.
  public func webView(
    _ webView: WKWebView, decidePolicyFor response: WKNavigationResponse,
    decisionHandler: @escaping @MainActor (WKNavigationResponsePolicy) -> Void
  ) {
    if webView === view, response.isForMainFrame, let http = response.response as? HTTPURLResponse,
      let failure = ProofWeb.failure(status: http.statusCode, url: http.url)
    {
      onState(failure)
      return decisionHandler(.cancel)
    }
    decisionHandler(.allow)
  }

  /// A page has drawn; when it is a review page, not a step of signing in, the helper is told the
  /// app is here.
  public func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
    guard webView === view else { return }
    onState(.shown)
    guard let url = webView.url, url.host == page.host, !url.path.hasPrefix("/_signin") else { return }
    replies.loaded()
    post(["type": "proof:quote:hello", "v": 1])
  }

  /// Whether the pane shows a review page itself, not a step of signing in to its host.
  public func isOnReviewPage(_ webView: WKWebView) -> Bool {
    guard let url = webView.url else { return false }
    return url.host == page.host && !url.path.hasPrefix("/_signin")
  }

  /// Signing in moves through the host's redirects, its sign-in page and the identity provider's
  /// own pages, links and forms, all of which stay here so the sign-in lands back in the pane. A
  /// link the reader follows from a review page to another site opens in the default browser.
  public func webView(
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
  public func webView(
    _ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction,
    windowFeatures: WKWindowFeatures
  ) -> WKWebView? {
    guard let url = httpsURL(action.request.url?.absoluteString) else { return nil }
    if isOnReviewPage(webView) { follow(url) } else { webView.load(URLRequest(url: url)) }
    return nil
  }
}
