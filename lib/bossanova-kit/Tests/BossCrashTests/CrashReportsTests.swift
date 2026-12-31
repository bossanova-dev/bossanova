import Foundation
import Sentry
import Testing

@testable import BossCrash

#if os(macOS)
  import AppKit
#endif

@Suite struct CrashReportsTests {
  @Test("a report carries no person, trail or address @settings.AC550501 @settings.AC570201") func aReportIsOnlyAboutTheCrash() {
    let event = Event(level: .fatal)
    event.user = User(userId: "u1")
    event.breadcrumbs = [Breadcrumb(level: .info, category: "http")]
    event.extra = ["title": "Fix the payroll export"]
    event.context = ["device": ["model": "iPhone15,2", "locale": "ja_JP"], "culture": ["timezone": "Asia/Tokyo"], "response": ["url": "x"],
      "app": ["app_version": "1.253.0", "device_app_hash": "1e6fc954"]]
    let fault = Exception(value: "Duplicate values for key: 'Fix the payroll export'", type: "Fatal error")
    fault.mechanism = Mechanism(type: "nsexception")
    fault.mechanism?.data = ["crash_info_messages": ["Duplicate values for key: 'Fix the payroll export'"]]
    let frame = Frame()
    frame.package = "/Users/ana/Downloads/Bossanova.app/Contents/MacOS/Bossanova"
    fault.stacktrace = SentryStacktrace(frames: [frame], registers: [:])
    event.exceptions = [fault]
    let (own, system) = (DebugMeta(), DebugMeta())
    own.codeFile = frame.package
    system.codeFile = "/usr/lib/swift/libswiftCore.dylib"
    event.debugMeta = [own, system]
    let sent = CrashReports.trim(event)
    #expect(sent.user == nil && sent.breadcrumbs == nil && sent.extra == nil && sent.request == nil)
    #expect(sent.exceptions?.first?.value == "Duplicate values for key: “…”")
    #expect(sent.exceptions?.first?.mechanism?.type == "nsexception" && sent.exceptions?.first?.mechanism?.data == nil)
    #expect(sent.exceptions?.first?.stacktrace?.frames.first?.package == "Bossanova")
    #expect(sent.debugMeta?.map(\.codeFile) == ["Bossanova", "/usr/lib/swift/libswiftCore.dylib"])
    #expect(ReportWords.programPath("/Volumes/Ana’s disk/Bossanova.app/Contents/MacOS/Bossanova") == "Bossanova")
    #expect(sent.context.map { Set($0.keys) } == ["device", "app"])
    #expect(sent.context?["app"].map { Set($0.keys) } == ["app_version"], "an identifier made from the device is left out")
    #expect(sent.context?["device"]?["locale"] == nil && sent.context?["device"]?["model"] as? String == "iPhone15,2")
  }

  @Test("only a crash or a freeze sends anything @settings.AC550501 @settings.AC570201") func nothingElseIsWatched() {
    let o = Options()
    CrashReports.configure(o, environment: "testflight")
    #if os(macOS)
      #expect(o.enableSwizzling && o.enableUncaughtNSExceptionReporting, "AppKit's own errors come with their reason")
      #expect(o.webViewTracing == nil && !o.enableAutoBreadcrumbTracking && !o.enableNetworkTracking && !o.enableAutoPerformanceTracing)
    #else
      #expect(!o.enableSwizzling && !o.attachScreenshot && !o.attachViewHierarchy)
    #endif
    #expect(!o.enableNetworkBreadcrumbs && !o.enableAutoSessionTracking && !o.enableCaptureFailedRequests)
    #expect(!o.sendDefaultPii && o.maxBreadcrumbs == 0 && o.tracesSampleRate == nil)
  }

  #if os(macOS)
    @Test("an AppKit error the app goes on after is no crash @settings.AC570201") @MainActor func aSurvivedErrorIsNoCrash() throws {
      let method = try #require(class_getInstanceMethod(NSApplication.self, #selector(NSApplication.reportException(_:))))
      let own = method_getImplementation(method)
      let hook: @convention(block) (NSApplication, NSException) -> Void = { _, _ in }
      CrashReports.keepingSurvivedErrorsOut { method_setImplementation(method, imp_implementationWithBlock(hook)) }
      #expect(method_getImplementation(method) == own)
    }
  #endif

  @Test(
    "what a crash says keeps the fault and loses the content @settings.AC550501 @settings.AC570201",
    arguments: [
      ("Call must be made on main thread", "Call must be made on main thread"),
      ("-[NSNull length]: unrecognized selector sent to instance 0x1f2", "-[NSNull length]: unrecognized selector sent to instance 0x1f2"),
      ("Can't open file “payroll.csv” for dave@example.com", "Can't open file “…” for [email]"),
      ("Unexpectedly found nil: \"a title that was cut", "Unexpectedly found nil: “…”"),
      ("GET https://app.bossanova.dev/p/1#key failed at /var/mobile/x/y", "GET [address] failed at [path]"),
    ]) func words(_ said: String, _ kept: String) { #expect(ReportWords.trimmed(said) == kept) }
}
