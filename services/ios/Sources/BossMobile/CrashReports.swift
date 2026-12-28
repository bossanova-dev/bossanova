import Foundation
import Sentry

/// Tells us where the app crashed or froze, through Sentry. What it shows people is end-to-end
/// encrypted, so a report holds nothing but the place in the code, the iPhone's model and the
/// versions: no screens, addresses, breadcrumbs or person.
@MainActor
public enum CrashReports {
  /// Only lets reports in; the daemon's and Bosso's are in the source too.
  nonisolated static let address = "https://02c1f35b607ce4bb1edb396bca754c56@o4511396716871680.ingest.de.sentry.io/4512675927687248"
  static let key = "sendsCrashReports"

  /// On until the person turns it off in Preferences.
  static var isOn: Bool {
    get { UserDefaults.standard.object(forKey: key) as? Bool ?? true }
    set {
      UserDefaults.standard.set(newValue, forKey: key)
      if newValue { start() } else { SentrySDK.close() }
    }
  }

  /// Starts watching, first thing at launch. A build from Xcode sends nothing unless asked to.
  public static func start() {
    guard isOn, let environment else { return }
    SentrySDK.start { configure($0, environment: environment) }
    #if DEBUG
      if let kind = ProcessInfo.processInfo.environment["BOSS_CRASH"] { crash(kind) }
    #endif
  }

  static var environment: String? {
    #if DEBUG
      ProcessInfo.processInfo.environment["BOSS_CRASH_REPORTS"] == nil ? nil : "development"
    #else
      // TestFlight's builds carry a sandbox receipt, and the App Store's do not.
      Bundle.main.appStoreReceiptURL?.lastPathComponent == "sandboxReceipt" ? "testflight" : "production"
    #endif
  }

  nonisolated static func configure(_ o: Options, environment: String) {
    o.dsn = address
    o.environment = environment
    o.sendDefaultPii = false
    // Everything that would note what was on screen or which addresses were asked.
    o.enableSwizzling = false
    o.enableAutoBreadcrumbTracking = false
    o.enableNetworkBreadcrumbs = false
    o.enableCaptureFailedRequests = false
    o.enableNetworkTracking = false
    o.enableAutoPerformanceTracing = false
    o.maxBreadcrumbs = 0
    // Nothing is sent about a launch that went well.
    o.enableAutoSessionTracking = false
    o.beforeSend = { trim($0) }
  }

  nonisolated static func trim(_ e: Event) -> Event {
    (e.user, e.breadcrumbs, e.request, e.extra, e.serverName) = (nil, nil, nil, nil, nil)
    e.message = e.message.map { SentryMessage(formatted: ReportWords.trimmed($0.formatted)) }
    for x in e.exceptions ?? [] { x.value = x.value.map(ReportWords.trimmed) }
    e.context = e.context?.filter { ["device", "os", "app"].contains($0.key) }
    // The iPhone's language and time zone say something of the person and nothing of the crash.
    e.context?["culture"] = nil
    e.context?["device"]?["locale"] = nil
    return e
  }

  #if DEBUG
    /// Crashes on purpose, to see a report arrive.
    private static func crash(_ kind: String) {
      DispatchQueue.main.asyncAfter(deadline: .now() + 2) {
        if kind == "exception" {
          NSException(name: .internalInconsistencyException, reason: "A test of crash reports about “a session’s title”", userInfo: nil).raise()
        }
        fatalError("A test of crash reports")
      }
    }
  #endif
}

/// What the system says of a crash, without what it may quote from a session. An error names the
/// text or key it failed on in quotes.
enum ReportWords {
  static let limit = 300

  static func trimmed(_ s: String) -> String {
    var s = String(s.prefix(limit))
    for (pattern, with) in [
      (#""[^"]*("|$)|“[^”]*(”|$)|`[^`]*(`|$)|(?<!\w)'[^']*('|$)|‘[^’]*(’|$)"#, "“…”"),
      (#"[A-Za-z][A-Za-z0-9+.-]*://\S+"#, "[address]"),
      (#"[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}"#, "[email]"),
      (#"(?<![\w/])(/[^\s/]+){2,}/?"#, "[path]"),
      (#"[A-Za-z0-9_-]{32,}"#, "[token]"),
    ] { s = s.replacingOccurrences(of: pattern, with: with, options: .regularExpression) }
    return s
  }
}
