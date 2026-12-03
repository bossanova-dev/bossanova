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

enum KeylessPage {
  struct Links: Equatable {
    /// The session's review view in the web app, which asks the session's machine for the key.
    var inBrowser: URL
    /// Where a browser sets itself up as a viewer that machine can approve.
    var setUp: URL
    var pullRequest: URL?
  }

  static func html(_ s: Session, links: Links) -> String {
    let name = escape("\(repoPath(s)) #\(s.prNumber.map(String.init) ?? "")")
    let prLink = links.pullRequest.map { "<a class=\"prlink\" href=\"\(escape($0.absoluteString))\">\(name)</a>" }
      ?? "<span>\(name)</span>"
    let head = s.prProofHeadSHA.isEmpty ? s.prHeadSHA : s.prProofHeadSHA
    var meta: [String] = []
    if !s.title.isEmpty { meta.append(prLink) }
    if s.prChangedFiles > 0 { meta.append(totals(s)) }
    if !head.isEmpty { meta.append("<code class=\"sha\">\(escape(String(head.prefix(7))))</code>") }
    if let pr = links.pullRequest { meta.append("<a href=\"\(escape(pr.absoluteString))/files\">Files</a>") }
    let title = s.title.isEmpty ? prLink : escape(s.title)
    return """
      <!doctype html><html lang="en"><head><meta charset="utf-8">\
      <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">\
      <meta name="viewport" content="width=device-width, initial-scale=1">\
      <title>\(escape(s.title))</title><style>\(ReviewPageStyle.css)</style></head><body><main class="wrap">\
      <header class="pr"><div class="bnotice stacked" role="status">\(infoIcon)<div>\
      <b>This review page can’t open here.</b><span>\(notice(links))</span></div></div>\
      <h1>\(title)</h1><div class="meta">\(meta.joined(separator: " "))</div></header>\
      \(footer(head: head, digest: s.prProofDigest))</main></body></html>
      """
  }

  static func notice(_ links: Links) -> String {
    let fromPR = links.pullRequest.map { "<a href=\"\(escape($0.absoluteString))\">its link in the pull request</a>" }
      ?? "its link in the pull request"
    return """
      Its key stays on the machine that runs this session, which sends it only to browsers approved \
      there. <a href="\(escape(links.inBrowser.absoluteString))">Open it in your browser</a> once that \
      browser is approved. To approve one, <a href="\(escape(links.setUp.absoluteString))">set it up</a> \
      and run the approve command it shows on that machine. Or open the page from \(fromPR).
      """
  }

  /// Lines added and removed, the five size squares split between them, and the file count.
  static func totals(_ s: Session) -> String {
    let n = { (v: Int) in v.formatted(.number.locale(Locale(identifier: "en"))) }
    let blocks = sizeBlocks(adds: s.prAddedLines, dels: s.prDeletedLines)
      .map { $0.isEmpty ? "<i></i>" : "<i class=\"\($0)\"></i>" }.joined()
    let files = s.prChangedFiles == 1 ? "1 file" : "\(s.prChangedFiles) files"
    return """
      <span><span class="diffstat"><span class="a">+\(n(s.prAddedLines))</span> \
      <span class="d">−\(n(s.prDeletedLines))</span></span>\
      <span class="blocks" aria-hidden="true">\(blocks)</span> \(files)</span>
      """
  }

  /// The five size squares split by the share of lines added and removed, as the hosted page splits them.
  static func sizeBlocks(adds: Int, dels: Int) -> [String] {
    let all = adds + dels
    let a = all > 0 ? adds * 5 / all : 0
    let d = all > 0 ? dels * 5 / all : 0
    return (0..<5).map { $0 < a ? "a" : $0 < a + d ? "d" : "" }
  }

  static func footer(head: String, digest: String) -> String {
    guard !head.isEmpty else { return "" }
    let proof = digest.isEmpty ? "" : ", proof <code>\(escape(String(digest.prefix(19))))</code>"
    return "<footer class=\"foot\"><span>Head <code>\(escape(String(head.prefix(12))))</code>\(proof)</span></footer>"
  }

  static func repoPath(_ s: Session) -> String {
    Repository.key(originURL: s.repoOriginURL).split(separator: "/").dropFirst().joined(separator: "/")
  }

  static func escape(_ s: String) -> String {
    s.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;")
      .replacingOccurrences(of: ">", with: "&gt;").replacingOccurrences(of: "\"", with: "&quot;")
  }

  static let infoIcon = """
    <svg class="bi" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">\
    <circle cx="8" cy="8" r="6.25"/><path d="M8 7.25v3.75M8 4.9v.1" stroke-linecap="round"/></svg>
    """
}

extension KeylessPage.Links {
  @MainActor
  init(_ s: Session, model: AppModel) {
    self.init(
      inBrowser: model.webReviewURL(s), setUp: model.webURL("settings/security"),
      pullRequest: s.prURL.flatMap(URL.init(string:)).flatMap { $0.scheme == "https" ? $0 : nil })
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
