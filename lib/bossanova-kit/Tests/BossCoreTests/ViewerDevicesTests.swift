import Foundation
import Testing

@testable import BossCore

@Suite struct ViewerDevicesTests {
  let fingerprint = "ABCD-EFGH-IJKL-MNOP"

  /// As bossd's approval: the current fingerprint passes in any case and with or without dashes;
  /// another one, a partial one and nothing at all do not.
  @Test func onlyTheDaemonsFingerprintMatches() {
    #expect(ViewerFingerprint.matches(typed: fingerprint, expected: fingerprint))
    #expect(ViewerFingerprint.matches(typed: " abcdefghijklmnop ", expected: fingerprint))
    #expect(!ViewerFingerprint.matches(typed: "ABCD-EFGH-IJKL-MNOQ", expected: fingerprint))
    #expect(!ViewerFingerprint.matches(typed: "ABCD-EFGH", expected: fingerprint))
    #expect(!ViewerFingerprint.matches(typed: "", expected: fingerprint))
    #expect(!ViewerFingerprint.matches(typed: "--", expected: ""))
  }

  @Test func typingGroupsInFoursAsTheBrowserShowsIt() {
    #expect(ViewerFingerprint.grouped("abcdefghij") == "ABCD-EFGH-IJ")
    #expect(ViewerFingerprint.grouped("ABCD-EFGH-IJKL-MNOP") == fingerprint)
    #expect(ViewerFingerprint.grouped("abcd efgh") == "ABCD-EFGH")
    #expect(ViewerFingerprint.grouped("") == "")
    #expect(ViewerFingerprint.isComplete("abcdefghijklmnop"))
    #expect(!ViewerFingerprint.isComplete("ABCD-EFGH-IJKL-MNO"))
  }

  /// The registry never authorizes: a browser the account lists is still waiting until this
  /// machine approves it, and an approval stays listed after the account drops the browser.
  @Test func onlyThisMachinesApprovalMakesABrowserApproved() {
    let paired = Date(timeIntervalSince1970: 1_795_000_000)
    let local = [
      LocalViewerDevice(id: "v-pending", label: "Safari on macOS", fingerprint: "P"),
      LocalViewerDevice(id: "v-gone", label: "Firefox on Linux", fingerprint: "G", isApproved: true),
      LocalViewerDevice(id: "v-ok", label: "Chrome on macOS", fingerprint: "O", isApproved: true),
    ]
    let account = [ViewerDevice(id: "v-pending", label: "Safari on macOS", createdAt: paired), ViewerDevice(id: "v-ok", label: "Chrome on macOS")]
    let list = ViewerDeviceList(local: local, account: account)
    #expect(list.pending.map(\.id) == ["v-pending"])
    #expect(list.pending.first?.pairedAt == paired)
    #expect(list.approved.map(\.id) == ["v-ok", "v-gone"])
    #expect(list.approved.map(\.isOnAccount) == [true, false])
  }

  /// Removing has something to do only where there is an approval here or a registration there;
  /// signed out, a request can be approved but not removed.
  @Test func aRowCanBeRemovedOnlyWhereSomethingTrustsOrListsIt() {
    let local = [
      LocalViewerDevice(id: "a", label: "", fingerprint: "A"),
      LocalViewerDevice(id: "b", label: "B", fingerprint: "B", isApproved: true),
    ]
    let signedOut = ViewerDeviceList(local: local, account: nil)
    #expect(signedOut.pending.map(\.canRemove) == [false])
    #expect(signedOut.approved.map(\.canRemove) == [true])
    #expect(signedOut.pending.first?.title == "Unnamed browser")
    let signedIn = ViewerDeviceList(local: local, account: [ViewerDevice(id: "a", label: "")])
    #expect(signedIn.pending.map(\.canRemove) == [true])
    #expect(ViewerDeviceList(local: [], account: []).isEmpty)
  }
}
