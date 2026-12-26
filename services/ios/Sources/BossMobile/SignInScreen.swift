import BossApp
import BossClient
import SafariServices
import SwiftUI

/// Signed out: what the app is, and the one way in. Signing in opens the sign-in page under the code
/// it should show, the same device sign-in the Mac app and `boss login` use.
struct SignInScreen: View {
  let account: AccountModel

  var body: some View {
    VStack(spacing: 0) {
      Spacer()
      BrandMark()
        .frame(width: 72, height: 72)
        .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))
        .padding(.bottom, Scale.sp24)
      Text("Bossanova").font(.largeTitle.bold()).foregroundStyle(Palette.title)
      Text("Answer your coding agents, review their work and merge it from anywhere.")
        .font(.body)
        .foregroundStyle(Palette.secondary)
        .multilineTextAlignment(.center)
        .padding(.top, Scale.sp8)
      Spacer()
      Spacer()
      panel
    }
    .padding(.horizontal, Scale.sp24)
    .padding(.bottom, Scale.sp16)
    .frame(maxWidth: 480)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Palette.content.ignoresSafeArea())
    .fullScreenCover(item: Binding(get: { page }, set: { if $0 == nil { account.cancel() } })) { SignInPage(page: $0) { account.cancel() } }
  }

  var page: SignInPage.Page? {
    if case .waiting(let code, let url) = account.state { .init(code: code, url: url) } else { nil }
  }

  @ViewBuilder var panel: some View {
    VStack(spacing: Scale.sp14) {
      if let error = account.error {
        Text(error).font(Face.body).foregroundStyle(Token.red).multilineTextAlignment(.center)
      }
      Button("Sign in") { account.signIn() }.buttonStyle(.widePrimary)
      Text("With the account you use on the web.").font(Face.small).foregroundStyle(Palette.secondary)
    }
  }
}

/// The sign-in page in Safari's own view, which Google and GitHub accept where they refuse an app's
/// web view, under the code the person compares with the one the page shows.
struct SignInPage: View {
  struct Page: Identifiable, Equatable {
    let code: String
    let url: URL
    var id: String { code }
  }

  let page: Page
  let cancel: () -> Void

  var body: some View {
    VStack(spacing: 0) {
      HStack(spacing: Scale.sp12) {
        Text("Check that the page shows this code").font(Face.small).foregroundStyle(Palette.secondary)
        Spacer(minLength: 0)
        Text(page.code)
          .font(.system(.body, design: .monospaced).weight(.semibold))
          .foregroundStyle(Palette.title)
          .fixedSize()
          .textSelection(.enabled)
          .accessibilityLabel("Sign-in code \(page.code)")
      }
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp12)
      SafariPage(url: page.url, closed: cancel).ignoresSafeArea(edges: .bottom)
    }
    .background(Palette.content.ignoresSafeArea())
  }
}

private struct SafariPage: UIViewControllerRepresentable {
  let url: URL
  let closed: () -> Void

  func makeUIViewController(context: Context) -> SFSafariViewController {
    let page = SFSafariViewController(url: url)
    page.delegate = context.coordinator
    page.dismissButtonStyle = .cancel
    return page
  }

  func updateUIViewController(_ page: SFSafariViewController, context: Context) { context.coordinator.closed = closed }
  func makeCoordinator() -> Closer { Closer(closed: closed) }

  final class Closer: NSObject, SFSafariViewControllerDelegate {
    var closed: () -> Void
    init(closed: @escaping () -> Void) { self.closed = closed }
    func safariViewControllerDidFinish(_ page: SFSafariViewController) { closed() }
  }
}
