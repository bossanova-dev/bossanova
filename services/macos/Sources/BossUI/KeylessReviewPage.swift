import AppKit
import BossCore
import SwiftUI
import WebKit

/// A hosted review page this app has no key for, drawn as the web draws it: the hosted page's own
/// stylesheet and header, under a notice that says why it cannot open here and where it can.
struct KeylessReviewPage: View {
  let session: Session
  let model: AppModel

  var body: some View {
    StaticPage(html: KeylessPage.html(session, links: KeylessPage.Links(session, model: model))) {
      model.openExternal($0)
    }
  }
}

/// Our own HTML in a web view that runs no script and loads nothing else; a link opens in the
/// browser.
struct StaticPage: NSViewRepresentable {
  let html: String
  let open: @MainActor (URL) -> Void

  func makeCoordinator() -> Coordinator { Coordinator() }

  func makeNSView(context: Context) -> WKWebView {
    let configuration = WKWebViewConfiguration()
    configuration.defaultWebpagePreferences.allowsContentJavaScript = false
    configuration.websiteDataStore = .nonPersistent()
    let view = WKWebView(frame: .zero, configuration: configuration)
    view.navigationDelegate = context.coordinator
    updateNSView(view, context: context)
    return view
  }

  func updateNSView(_ view: WKWebView, context: Context) {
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
