import Foundation
import Testing

@testable import BossCore

@Suite struct APITokenTests {
  let now = Date(timeIntervalSince1970: 1_795_910_400)
  var utc: Calendar {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = TimeZone(identifier: "UTC")!
    return c
  }

  @Test func aTokenSaysWhereItWorksWhatItMayDoAndWhenItEnds() {
    let rw = APIToken(
      id: "t", name: "CI", organizationID: "org-1", organizationName: "Acme",
      permissions: ["sessions:read", "sessions:write"], expiresAt: now.addingTimeInterval(86_400))
    #expect(rw.summary(now: now, calendar: utc).hasPrefix("Acme · read and write · expires "))
    let ro = APIToken(id: "t", name: "Dash", organizationID: "org-1", permissions: ["sessions:read"])
    #expect(ro.summary(now: now, calendar: utc) == "org-1 · read only · never expires")
    var old = ro
    old.expiresAt = now.addingTimeInterval(-86_400)
    #expect(old.summary(now: now, calendar: utc).contains("expired "))
  }

  @Test func readOnlyGrantsOnlyReadingFromWhatIsHeld() {
    let all = [
      PermissionSpec(slug: "sessions:read", isReadOnly: true), PermissionSpec(slug: "sessions:write", isReadOnly: false),
      PermissionSpec(slug: "billing:write", isReadOnly: false),
    ]
    let member = TokenAccess.held(all: all, effective: ["sessions:read", "sessions:write"], isOwner: false)
    #expect(TokenAccess.full.grant(member) == ["sessions:read", "sessions:write"])
    #expect(TokenAccess.read.grant(member) == ["sessions:read"])
    // An owner holds every permission, whatever the effective list says.
    #expect(TokenAccess.full.grant(TokenAccess.held(all: all, effective: [], isOwner: true)).count == 3)
  }

  @Test func expiryCountsFromNow() {
    #expect(TokenExpiry.days30.date(from: now) == now.addingTimeInterval(30 * 86_400))
    #expect(TokenExpiry.never.date(from: now) == nil)
  }
}
