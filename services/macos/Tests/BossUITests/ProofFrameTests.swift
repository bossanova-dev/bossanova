import Foundation
import SwiftUI
import Testing
import WebKit

@testable import BossApp
@testable import BossUI

/// The review page's highlight helper as the review pane runs it: in its own script world beside a
/// page the web view loads itself, talking to the app only through that world's handler.
@MainActor
@Suite struct ProofFrameTests {
  final class Inbox: NSObject, WKScriptMessageHandler {
    var messages: [[String: Any]] = []
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
      if let m = message.body as? [String: Any] { messages.append(m) }
    }
  }

  final class Loaded: NSObject, WKNavigationDelegate {
    var done: CheckedContinuation<Void, Never>?
    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
      done?.resume()
      done = nil
    }
  }

  func page() async -> (WKWebView, Inbox) {
    let view = WKWebView(frame: CGRect(x: 0, y: 0, width: 600, height: 400))
    let inbox = Inbox()
    let controller = view.configuration.userContentController
    controller.addUserScript(
      WKUserScript(source: ProofWeb.helper, injectionTime: .atDocumentEnd, forMainFrameOnly: true, in: ProofWeb.world))
    controller.add(inbox, contentWorld: ProofWeb.world, name: "proofQuote")
    let loaded = Loaded()
    view.navigationDelegate = loaded
    await withCheckedContinuation { c in
      loaded.done = c
      view.loadHTMLString(
        "<html><body><h2>Riskiest path</h2><p id=p>the lock is held while it updates</p></body></html>",
        baseURL: URL(string: "https://proof.example.test/x/index.html"))
    }
    return (view, inbox)
  }

  func settle() async throws { try await Task.sleep(for: .milliseconds(200)) }

  @Test func aHighlightReachesTheAppOnceTheAppHasSpoken() async throws {
    let (view, inbox) = await page()
    let select = """
      const t = document.getElementById('p').firstChild
      const r = document.createRange(); r.setStart(t, 4); r.setEnd(t, 17)
      getSelection().removeAllRanges(); getSelection().addRange(r)
      document.dispatchEvent(new PointerEvent('pointerup', { pointerType: 'mouse' }))
      """
    _ = try await view.evaluateJavaScript(select)
    try await settle()
    #expect(inbox.messages.isEmpty, "nothing leaves before the app speaks")

    _ = try await view.evaluateJavaScript("window.bossDeliver({ type: 'proof:quote:hello', v: 1 })", in: nil, in: ProofWeb.world)
    try await settle()
    let types = inbox.messages.compactMap { $0["type"] as? String }
    #expect(types == ["proof:quote", "proof:quote:ready"])
    #expect(inbox.messages.first?["text"] as? String == "lock is held")
    #expect(inbox.messages.first?["anchor"] as? String == "Riskiest path")
  }

  @Test func thePageItselfCannotReachTheBridge() async throws {
    let (view, inbox) = await page()
    let reach = try await view.evaluateJavaScript(
      "typeof window.bossDeliver + ' ' + typeof (window.webkit && window.webkit.messageHandlers.proofQuote)") as? String
    #expect(reach == "undefined undefined")
    _ = try? await view.evaluateJavaScript("window.postMessage({ type: 'proof:quote:hello', v: 1 }, '*')")
    try await settle()
    #expect(inbox.messages.isEmpty, "a window message is not the app")
  }

  /// Two windows on review pages at once each keep their own page.
  @Test func twoPanesEachShowAPage() async throws {
    func pane() -> NSHostingView<some View> {
      let view = NSHostingView(
        rootView: ProofFrame(url: URL(string: "about:blank")!, replies: ProofReplies(), state: .constant(.loading)))
      view.frame = CGRect(x: 0, y: 0, width: 400, height: 300)
      view.layoutSubtreeIfNeeded()
      return view
    }
    func pages(in view: NSView) -> [WKWebView] {
      view.subviews.flatMap { ($0 as? WKWebView).map { [$0] } ?? pages(in: $0) }
    }
    let first = pane()
    let second = pane()
    try await settle()
    #expect(pages(in: first).count == 1)
    #expect(pages(in: second).count == 1)
    #expect(pages(in: first).first !== pages(in: second).first)
  }

  /// A refused sign-in offers signing in again; a missing page says so; a page that loads shows.
  @Test func anErrorAnswerShowsAsThePanesFailureNotTheHostsText() {
    let page = URL(string: "https://proof.example.test/_signin?next=%2Fx")
    guard case .refused = ProofWeb.failure(status: 403, url: page) else {
      Issue.record("403 should ask to sign in again")
      return
    }
    guard case .refused = ProofWeb.failure(status: 401, url: page) else {
      Issue.record("401 should ask to sign in again")
      return
    }
    guard case .failed(let missing) = ProofWeb.failure(status: 404, url: page) else {
      Issue.record("404 should fail")
      return
    }
    #expect(missing.contains("isn’t there"))
    guard case .failed(let broken) = ProofWeb.failure(status: 502, url: page) else {
      Issue.record("502 should fail")
      return
    }
    #expect(broken.contains("502"))
    #expect(ProofWeb.failure(status: 200, url: page) == nil)
    #expect(ProofWeb.failure(status: 304, url: page) == nil)
  }

  /// Links from a review page go to the browser; every step of signing in stays in the pane.
  @Test func onlyAReviewPageItselfCountsAsTheReviewPage() async throws {
    let coordinator = ProofFrame.Coordinator(replies: ProofReplies(), page: URL(string: "https://proof.example.test/x/index.html")!)
    let view = WKWebView(frame: CGRect(x: 0, y: 0, width: 400, height: 300))
    let loaded = Loaded()
    view.navigationDelegate = loaded
    func show(_ url: String) async {
      await withCheckedContinuation { c in
        loaded.done = c
        view.loadHTMLString("<p>page</p>", baseURL: URL(string: url))
      }
    }
    await show("https://proof.example.test/x/index.html")
    #expect(coordinator.isOnReviewPage(view))
    await show("https://proof.example.test/_signin?next=%2Fx")
    #expect(!coordinator.isOnReviewPage(view))
    await show("https://team.cloudflareaccess.com/cdn-cgi/access/login")
    #expect(!coordinator.isOnReviewPage(view))
  }
}
