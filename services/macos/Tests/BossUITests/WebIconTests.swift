import BossCore
import CoreGraphics
import Testing

@testable import BossApp
@testable import BossUI

@Suite struct WebIconTests {
  func bounds(_ d: String) -> CGRect { SVGPath.parse(d).boundingRect }

  @Test func relativeLinesFollowTheCurrentPoint() {
    let r = bounds("M3 9h18")
    #expect(r.minX == 3 && r.maxX == 21 && r.minY == 9 && r.maxY == 9)
    #expect(bounds("m12 2 9 5-9 5-9-5 9-5z") == CGRect(x: 3, y: 2, width: 18, height: 10))
  }

  @Test func aMovetosFurtherPairsAreLines() {
    #expect(bounds("M0 0 10 0 10 10") == CGRect(x: 0, y: 0, width: 10, height: 10))
  }

  @Test func twoHalfArcsDrawACircle() {
    let r = bounds("M12 2a10 10 0 1 1 0 20 10 10 0 1 1 0-20")
    #expect(abs(r.minX - 2) < 0.01 && abs(r.maxX - 22) < 0.01)
    #expect(abs(r.minY - 2) < 0.01 && abs(r.maxY - 22) < 0.01)
  }

  @Test func arcFlagsMayRunIntoTheNextNumber() {
    // The compose icon writes "a2.1 2.1 0 1 1 3 3": large-arc and sweep flags with no separator.
    #expect(bounds("M16.5 3.5a2.1 2.1 0 1 1 3 3").width > 3)
    #expect(bounds("M0 0a5 5 0 1010 0").width == 10)
  }

  @Test func everyWebIconDrawsInsideItsBox() {
    for name in WebIconName.allCases {
      let box = WebIconGeometry.box(name)
      let paths = (WebIconData.parts[name] ?? []).compactMap(WebIconGeometry.path)
      #expect(!paths.isEmpty, "\(name) drew nothing")
      for p in paths {
        let r = p.boundingRect
        #expect(r.minX >= -0.5 && r.minY >= -0.5 && r.maxX <= box + 0.5 && r.maxY <= box + 0.5, "\(name) leaves its box: \(r)")
      }
    }
  }

  @Test func everySessionActionNamesAWebIcon() {
    for action in SessionAction.allCases {
      #expect(WebIconName(rawValue: action.icon) != nil, "\(action) names \(action.icon), which the web does not draw")
    }
  }
}
