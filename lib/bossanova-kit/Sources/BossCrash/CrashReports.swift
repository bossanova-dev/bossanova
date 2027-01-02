import Foundation
import Sentry

#if os(macOS)
  import AppKit
#endif

/// Tells us where the app crashed or froze, through Sentry. What it shows people is end-to-end
/// encrypted, so a report holds nothing but the place in the code, the device's model and the
/// versions: no screens, addresses, breadcrumbs or person.
@MainActor
public enum CrashReports {
  /// Only lets reports in; the daemon's and Bosso's are in the source too.
  #if os(macOS)
    nonisolated static let address = "https://c18212f9bb5d8177b1d1cacd6e20783a@o4511396716871680.ingest.de.sentry.io/4512695438278736"
  #else
    nonisolated static let address = "https://02c1f35b607ce4bb1edb396bca754c56@o4511396716871680.ingest.de.sentry.io/4512675927687248"
  #endif
  static let key = "sendsCrashReports"

  /// On until the person turns it off in Preferences.
  public static var isOn: Bool {
    get { UserDefaults.standard.object(forKey: key) as? Bool ?? true }
    set {
      UserDefaults.standard.set(newValue, forKey: key)
      if newValue { start() } else { SentrySDK.close() }
    }
  }

  /// Starts watching, first thing at launch. A build from Xcode sends nothing unless asked to.
  public static func start() {
    guard isOn, let environment else { return }
    #if os(macOS)
      keepingSurvivedErrorsOut { SentrySDK.start { configure($0, environment: environment) } }
      // Reading AppKit's errors makes the SDK end the app at each of them. Most do no harm, and AppKit
      // goes on after those by itself.
      UserDefaults.standard.register(defaults: [crashOnExceptions: false])
    #else
      SentrySDK.start { configure($0, environment: environment) }
    #endif
    #if DEBUG
      if let kind = ProcessInfo.processInfo.environment["BOSS_CRASH"] { crash(kind) }
    #endif
  }

  static let crashOnExceptions = "NSApplicationCrashOnExceptions"

  #if os(macOS)
    /// Starts the SDK, then gives AppKit back its own way of noting an error it goes on after. The
    /// SDK takes each of those for the crash that ends the app: it reports one that never was, and
    /// watches for no other until the next launch. Its hook on an error that does end the app stays.
    static func keepingSurvivedErrorsOut(_ start: () -> Void) {
      let method = class_getInstanceMethod(NSApplication.self, #selector(NSApplication.reportException(_:)))
      let own = method.map(method_getImplementation)
      start()
      if let method, let own { method_setImplementation(method, own) }
    }
  #endif

  /// What a report says of the app. The SDK adds an identifier it makes from the Mac's network address.
  nonisolated static let appFacts: Set<String> = [
    "app_identifier", "app_name", "app_version", "app_build", "app_id", "build_type", "app_start_time", "app_memory", "in_foreground",
  ]

  static var environment: String? {
    #if DEBUG
      ProcessInfo.processInfo.environment["BOSS_CRASH_REPORTS"] == nil ? nil : "development"
    #elseif os(macOS)
      // Only the Mac app from TestFlight is sandboxed.
      ProcessInfo.processInfo.environment["APP_SANDBOX_CONTAINER_ID"] == nil ? "production" : "testflight"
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
    #if os(macOS)
      // AppKit catches an error while it lays a window out, then ends the app without its reason. Only
      // this has the reason. All else that needs swizzling is off below.
      o.enableSwizzling = true
      o.enableUncaughtNSExceptionReporting = true
    #else
      o.enableSwizzling = false
    #endif
    o.enableAutoBreadcrumbTracking = false
    o.enableNetworkBreadcrumbs = false
    o.enableCaptureFailedRequests = false
    o.enableNetworkTracking = false
    o.enableAutoPerformanceTracing = false
    o.maxBreadcrumbs = 0
    // Nothing is sent about a launch that went well.
    o.enableAutoSessionTracking = false
    o.beforeSend = { isIdle($0) ? nil : trim($0) }
  }

  /// A freeze in which the app was only waiting for something to do. iOS pauses an app that leaves the
  /// screen, and the SDK takes the pause for a freeze of as long as it lasted, or for the app's end.
  nonisolated static func isIdle(_ e: Event) -> Bool {
    guard let fault = e.exceptions?.first, fault.mechanism?.type == "AppHang", let frames = fault.stacktrace?.frames else { return false }
    // Newest first: the kernel, called by the run loop itself, called by what runs the app.
    var libraries = frames.reversed().map { $0.package?.split(separator: "/").last ?? "" }[...]
    for library in ["libsystem_kernel.dylib", "CoreFoundation"] {
      guard libraries.first == Substring(library) else { return false }
      libraries = libraries.drop { $0 == Substring(library) }
    }
    return ["GraphicsServices", "HIToolbox"].contains(libraries.first)
  }

  nonisolated static func trim(_ e: Event) -> Event {
    (e.user, e.breadcrumbs, e.request, e.extra, e.serverName) = (nil, nil, nil, nil, nil)
    e.message = e.message.map { SentryMessage(formatted: ReportWords.trimmed($0.formatted)) }
    for x in e.exceptions ?? [] {
      x.value = x.value.map(ReportWords.trimmed)
      // The same words once more, as the system wrote them, and what the error carried.
      x.mechanism?.data = nil
      x.mechanism?.desc = x.mechanism?.desc.map(ReportWords.trimmed)
    }
    let stacks = (e.exceptions ?? []).map(\.stacktrace) + (e.threads ?? []).map(\.stacktrace) + [e.stacktrace]
    for frame in stacks.compactMap({ $0 }).flatMap(\.frames) { frame.package = frame.package.map(ReportWords.programPath) }
    for image in e.debugMeta ?? [] { image.codeFile = image.codeFile.map(ReportWords.programPath) }
    e.context = e.context?.filter { ["device", "os", "app"].contains($0.key) }
    // The device's language and time zone say something of the person and nothing of the crash.
    e.context?["culture"] = nil
    e.context?["device"]?["locale"] = nil
    e.context?["app"] = e.context?["app"]?.filter { appFacts.contains($0.key) }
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

  /// Where a program is, for the system's own ones only. A Mac app may run from a home folder or a
  /// disk whose name says something of the person.
  static func programPath(_ path: String) -> String {
    ["/System/", "/usr/lib/"].contains(where: path.hasPrefix) ? path : String(path.split(separator: "/").last ?? "")
  }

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
