import Foundation
import Sentry
import Testing

@testable import BossMobile

@Suite struct CrashReportsTests {
  @Test("a report carries no person, trail or address @settings.AC550501") func aReportIsOnlyAboutTheCrash() {
    let event = Event(level: .fatal)
    event.user = User(userId: "u1")
    event.breadcrumbs = [Breadcrumb(level: .info, category: "http")]
    event.extra = ["title": "Fix the payroll export"]
    event.context = ["device": ["model": "iPhone15,2", "locale": "ja_JP"], "culture": ["timezone": "Asia/Tokyo"], "response": ["url": "x"]]
    event.exceptions = [Exception(value: "Duplicate values for key: 'Fix the payroll export'", type: "Fatal error")]
    let sent = CrashReports.trim(event)
    #expect(sent.user == nil && sent.breadcrumbs == nil && sent.extra == nil && sent.request == nil)
    #expect(sent.exceptions?.first?.value == "Duplicate values for key: “…”")
    #expect(sent.context.map { Set($0.keys) } == ["device"])
    #expect(sent.context?["device"]?["locale"] == nil && sent.context?["device"]?["model"] as? String == "iPhone15,2")
  }

  @Test("only a crash or a freeze sends anything @settings.AC550501") func nothingElseIsWatched() {
    let o = Options()
    CrashReports.configure(o, environment: "testflight")
    #expect(!o.enableSwizzling && !o.enableNetworkBreadcrumbs && !o.enableAutoSessionTracking && !o.enableCaptureFailedRequests)
    #expect(!o.sendDefaultPii && !o.attachScreenshot && !o.attachViewHierarchy && o.maxBreadcrumbs == 0 && o.tracesSampleRate == nil)
  }

  @Test(
    "what a crash says keeps the fault and loses the content @settings.AC550501",
    arguments: [
      ("Call must be made on main thread", "Call must be made on main thread"),
      ("-[NSNull length]: unrecognized selector sent to instance 0x1f2", "-[NSNull length]: unrecognized selector sent to instance 0x1f2"),
      ("Can't open file “payroll.csv” for dave@example.com", "Can't open file “…” for [email]"),
      ("Unexpectedly found nil: \"a title that was cut", "Unexpectedly found nil: “…”"),
      ("GET https://app.bossanova.dev/p/1#key failed at /var/mobile/x/y", "GET [address] failed at [path]"),
    ]) func words(_ said: String, _ kept: String) { #expect(ReportWords.trimmed(said) == kept) }
}
