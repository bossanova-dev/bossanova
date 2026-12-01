import AppKit
import ApplicationServices
import CoreGraphics
import DesignProbeKit
import Foundation
import IOKit

let usage = """
  usage: design-probe <command> [options]

    check                              report Accessibility, Screen Recording and screen-lock state
    tree --bundle <id>                 print the app's main-window accessibility tree as JSON
    measure --profile <file> --out <spec.json> [--scratch <dir>] [--appearance light|dark] [--no-motion]
                                       drive the app, write the spec, and build the contact sheet
    restore                            put back settings a failed run left changed
    diff --expected <spec> --actual <spec> [--ignore <path>,...]
                                       compare two specs; exits 1 when any value is over tolerance
  """

func fail(_ s: String) -> Never {
  FileHandle.standardError.write(Data("design-probe: \(s)\n".utf8))
  exit(2)
}

/// Parses `--name value` pairs and bare `--flag`s.
func options(_ args: ArraySlice<String>, flags: Set<String> = []) -> [String: String] {
  var out: [String: String] = [:]
  var it = args.makeIterator()
  while let a = it.next() {
    guard a.hasPrefix("--") else { fail("unexpected argument \(a)\n\(usage)") }
    let name = String(a.dropFirst(2))
    if flags.contains(name) {
      out[name] = "true"
    } else {
      guard let v = it.next() else { fail("--\(name) needs a value") }
      out[name] = v
    }
  }
  return out
}

/// The console lock state from the I/O Registry. `CGSessionCopyCurrentDictionary` can report a
/// stale lock to a process started outside the login session, such as one under bossd.
func screenLocked() -> Bool {
  let root = IORegistryGetRootEntry(kIOMainPortDefault)
  defer { IOObjectRelease(root) }
  let v = IORegistryEntryCreateCFProperty(root, "IOConsoleLocked" as CFString, kCFAllocatorDefault, 0)
  return (v?.takeRetainedValue() as? Bool) ?? false
}

/// The permissions a run needs, with the exact grant to ask for when one is missing.
func preflight() -> [String] {
  var problems: [String] = []
  let who = responsibleProcessHint()
  if !AXIsProcessTrusted() {
    problems.append("Accessibility is not granted. Grant it to \(who) in System Settings → Privacy & Security → Accessibility.")
  }
  if !CGPreflightScreenCaptureAccess() {
    problems.append("Screen Recording is not granted. Grant it to \(who) in System Settings → Privacy & Security → Screen & System Audio Recording.")
  }
  if screenLocked() { problems.append("The screen is locked: captures come back black and input is dropped. Unlock it.") }
  return problems
}

/// macOS attributes permissions to the app that started the session, not to this tool. Name the
/// top of the parent chain as a hint; a daemonised tmux hides its launcher, such as bossd.
func responsibleProcessHint() -> String {
  var pid = getppid()
  var last = "the app that runs this command (your terminal, or bossd)"
  for _ in 0..<32 {
    guard pid > 1 else { break }
    var info = kinfo_proc()
    var size = MemoryLayout<kinfo_proc>.stride
    var mib: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_PID, pid]
    guard sysctl(&mib, 4, &info, &size, nil, 0) == 0 else { break }
    var path = [CChar](repeating: 0, count: 4096)
    if proc_pidpath(pid, &path, UInt32(path.count)) > 0 { last = String(cString: path) }
    pid = info.kp_eproc.e_ppid
  }
  return "the app that started this session (top of the process chain: \(last); under a boss chat, the bossd binary)"
}

@MainActor
func main() async {
  let args = CommandLine.arguments.dropFirst()
  guard let cmd = args.first else { fail(usage) }
  let rest = args.dropFirst()
  do {
    switch cmd {
    case "check":
      let p = preflight()
      if p.isEmpty {
        print("ready: Accessibility and Screen Recording granted, screen unlocked")
      } else {
        p.forEach { print($0) }
        exit(1)
      }

    case "tree":
      let o = options(rest)
      guard let id = o["bundle"] else { fail("tree needs --bundle") }
      guard AXIsProcessTrusted() else { fail(preflight().joined(separator: "\n")) }
      guard let r = AXApp.running(bundleId: id) else { fail("\(id) is not running") }
      let app = AXApp(pid: r.processIdentifier)
      let e = JSONEncoder()
      e.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
      print(String(decoding: try e.encode(app.tree(of: try app.mainWindow())), as: UTF8.self))

    case "measure":
      let o = options(rest, flags: ["no-motion"])
      guard let profilePath = o["profile"], let out = o["out"] else { fail("measure needs --profile and --out") }
      let problems = preflight()
      guard problems.isEmpty else { fail(problems.joined(separator: "\n")) }
      let profile = try Profile.load(URL(fileURLWithPath: profilePath))
      let scratch = o["scratch"].map { URL(fileURLWithPath: $0) }
        ?? FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("design-probe/runs/\(profile.app.bundleId)")
      try FileManager.default.createDirectory(at: scratch, withIntermediateDirectories: true)
      let probe = Probe(profile: profile, scratch: scratch)
      var spec = try await probe.measure(
        appearances: o["appearance"].map { [$0] }, motion: o["no-motion"] == nil)
      // A single-appearance run keeps the other appearance from the existing spec.
      if o["appearance"] != nil, let old = try? Spec.decode(Data(contentsOf: URL(fileURLWithPath: out))) {
        for (k, v) in old.appearances where spec.appearances[k] == nil { spec.appearances[k] = v }
        if spec.motion.isEmpty { spec.motion = old.motion }
      }
      try spec.encoded().write(to: URL(fileURLWithPath: out), options: .atomic)
      print("wrote \(out)")
      print("contact sheet: \(scratch.appendingPathComponent("sheet/index.html").path)")
      if !probe.report.isEmpty { print("\(probe.report.count) notes; see the contact sheet") }

    case "restore":
      guard let s = SystemState.saved() else {
        print("nothing to restore")
        return
      }
      try s.apply()
      SystemState.clearSaved()
      print("restored appearance, accent and Reduce Transparency")

    case "diff":
      let o = options(rest)
      guard let e = o["expected"], let a = o["actual"] else { fail("diff needs --expected and --actual") }
      let expected = try Spec.decode(Data(contentsOf: URL(fileURLWithPath: e)))
      let actual = try Spec.decode(Data(contentsOf: URL(fileURLWithPath: a)))
      let ignore = o["ignore"]?.split(separator: ",").map(String.init) ?? []
      let d = SpecDiff.compare(expected: expected, actual: actual, ignore: ignore)
      d.forEach { print($0) }
      if !d.isEmpty { exit(1) }
      print("no differences over tolerance")

    default:
      fail(usage)
    }
  } catch {
    fail("\(error)")
  }
}

await main()
