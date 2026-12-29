import SwiftUI
import Testing
import UIKit

@testable import BossMobile

@MainActor
@Suite struct LongAnswerTests {
  @MainActor @Observable final class Field { var height: CGFloat = 50; var isTyping = false }

  struct Page: View {
    let field: Field
    var body: some View {
      ScrollView {
        VStack(spacing: 0) {
          Color.gray.frame(height: 340)
          Color.blue.frame(height: field.height).staysOverKeyboard(field.isTyping)
          Color.gray.frame(height: 400)
        }
      }
    }
  }

  @Test("a page scrolls with an answer that grows past the keyboard @human-tasks.AC557801") func thePageFollowsTheAnswer() async throws {
    let field = Field()
    let host = UIHostingController(rootView: Page(field: field))
    host.additionalSafeAreaInsets.bottom = 400
    let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 400, height: 800))
    window.rootViewController = host
    window.isHidden = false
    defer { window.isHidden = true }
    func scroll(in view: UIView) -> UIScrollView? { view as? UIScrollView ?? view.subviews.lazy.compactMap(scroll).first }
    func settled(_ isDone: () -> Bool) async throws { for _ in 0..<200 where !isDone() { try await Task.sleep(for: .milliseconds(20)) } }
    try await settled { scroll(in: host.view) != nil }
    let page = try #require(scroll(in: host.view))
    try await settled { page.contentSize.height > 700 }
    let before = page.contentOffset.y

    field.height = 100
    try await settled { page.contentSize.height > 830 }
    try await Task.sleep(for: .milliseconds(100))
    #expect(page.contentOffset.y == before, "nobody types in it")

    field.isTyping = true
    field.height = 200
    try await settled { page.contentOffset.y >= before + 150 }
    #expect(page.contentOffset.y >= before + 150)
  }

  @Test("the button that closes the keyboard has room of its own over it @human-tasks.AC557803") func theCloseButtonCoversNothing() async throws {
    let page = Field()
    let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 400, height: 800))
    window.rootViewController = UIHostingController(rootView: Color.gray.onGeometryChange(for: CGFloat.self, of: \.size.height) { page.height = $0 }.closesKeyboard())
    window.isHidden = false
    defer { window.isHidden = true }
    func keyboard(at top: CGFloat) {
      let frame = CGRect(x: 0, y: top, width: 400, height: 336)
      NotificationCenter.default.post(name: UIResponder.keyboardWillChangeFrameNotification, object: nil, userInfo: [UIResponder.keyboardFrameEndUserInfoKey: frame])
    }
    func settled(_ isDone: () -> Bool) async throws { for _ in 0..<200 where !isDone() { try await Task.sleep(for: .milliseconds(20)) } }
    try await settled { page.height > 600 }
    let whole = page.height

    keyboard(at: Phone.screenHeight - 336)
    try await settled { page.height <= whole - 40 }
    #expect(page.height <= whole - 40)
    keyboard(at: Phone.screenHeight)
    try await settled { page.height == whole }
    #expect(page.height == whole)
  }

  @Test("what a card asks gives its room to the field under it @human-tasks.AC557802") func whatIsAskedMakesWay() {
    func height(of content: CGFloat, in room: CGFloat) -> CGFloat {
      UIHostingController(rootView: ScrollingPart(height: 340) { Color.gray.frame(height: content) }).sizeThatFits(in: CGSize(width: 300, height: room)).height
    }
    #expect(height(of: 120, in: 800) == 120)
    #expect(height(of: 900, in: 800) == 340)
    #expect(height(of: 900, in: 150) == 150)
  }
}
