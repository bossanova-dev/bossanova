import BossCore
import Testing

@testable import BossDaemon

struct LocalCloudAccessTests {
  @Test("reads this Mac's cloud access from the settings summary @settings.AC543002") func read() {
    let summary = "  Poll interval:    30 seconds\n  Cloud control:    View only\n  Encryption required: On\n"
    #expect(LocalCloudAccess.access(in: summary) == .viewOnly)
    #expect(LocalCloudAccess.access(in: "  Cloud control:    View only (unrecognised value \"x\")") == .viewOnly)
    #expect(LocalCloudAccess.access(in: "  Poll interval:    30 seconds") == nil)
  }
}
