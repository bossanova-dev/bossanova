// Runs a command and fails if any process it starts shows a window on a screen or becomes the
// frontmost app: a test run must leave the person at the Mac free to keep working.
import AppKit
import CoreGraphics

let command = Array(CommandLine.arguments.dropFirst())
guard !command.isEmpty else {
  FileHandle.standardError.write(Data("usage: bossanova-window-watch <command> [argument…]\n".utf8))
  exit(2)
}

func descendants(of root: pid_t) -> Set<pid_t> {
  var mib: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_ALL, 0]
  var size = 0
  guard sysctl(&mib, 4, nil, &size, nil, 0) == 0 else { return [root] }
  var procs = [kinfo_proc](repeating: kinfo_proc(), count: size / MemoryLayout<kinfo_proc>.stride + 16)
  size = procs.count * MemoryLayout<kinfo_proc>.stride
  guard sysctl(&mib, 4, &procs, &size, nil, 0) == 0 else { return [root] }
  let parents = procs.prefix(size / MemoryLayout<kinfo_proc>.stride).map { ($0.kp_proc.p_pid, $0.kp_eproc.e_ppid) }
  var tree: Set<pid_t> = [root]
  var grew = true
  while grew {
    grew = false
    for (pid, ppid) in parents where tree.contains(ppid) && tree.insert(pid).inserted { grew = true }
  }
  return tree
}

/// Every connected display, asleep or not: a sleeping display has no active bounds, and a check
/// that skipped it would pass whenever the screen locked.
func displayBounds() -> [CGRect] {
  var count: UInt32 = 0
  CGGetOnlineDisplayList(0, nil, &count)
  var ids = [CGDirectDisplayID](repeating: 0, count: Int(count))
  CGGetOnlineDisplayList(count, &ids, &count)
  return ids.prefix(Int(count)).map(CGDisplayBounds)
}

/// The windows of `tree` that some part of a screen shows.
func visibleWindows(of tree: Set<pid_t>) -> [(number: Int, text: String)] {
  let screens = displayBounds()
  let windows = (CGWindowListCopyWindowInfo([.optionOnScreenOnly], kCGNullWindowID) as? [[String: Any]]) ?? []
  return windows.compactMap { info in
    guard let pid = info[kCGWindowOwnerPID as String] as? pid_t, tree.contains(pid) else { return nil }
    let alpha = info[kCGWindowAlpha as String] as? Double ?? 0
    var bounds = CGRect.null
    if let dict = info[kCGWindowBounds as String] as? NSDictionary { CGRectMakeWithDictionaryRepresentation(dict, &bounds) }
    guard alpha > 0, screens.contains(where: { !$0.intersection(bounds).isEmpty }) else { return nil }
    let owner = info[kCGWindowOwnerName as String] as? String ?? "pid \(pid)"
    let number = info[kCGWindowNumber as String] as? Int ?? 0
    return (number, "\(owner) window \(number) at \(bounds)")
  }
}

let process = Process()
process.executableURL = URL(fileURLWithPath: "/usr/bin/env")
process.arguments = command
try process.run()

let frontAtStart = NSWorkspace.shared.frontmostApplication
var front = frontAtStart?.processIdentifier
var frontChanges: [String] = []
var seen: [(number: Int, text: String)] = []
var focusTakers: [String] = []
while process.isRunning {
  // The run loop delivers the workspace's notice of a new frontmost app.
  RunLoop.main.run(until: Date().addingTimeInterval(0.05))
  let tree = descendants(of: process.processIdentifier)
  for window in visibleWindows(of: tree) where !seen.contains(where: { $0.number == window.number }) { seen.append(window) }
  if let app = NSWorkspace.shared.frontmostApplication, app.processIdentifier != front {
    front = app.processIdentifier
    let name = "\(app.localizedName ?? "?") (pid \(app.processIdentifier))"
    frontChanges.append(name)
    if tree.contains(app.processIdentifier) { focusTakers.append(name) }
  }
}

print("window watch: frontmost app at start \(frontAtStart?.localizedName ?? "none"); changes: \(frontChanges.isEmpty ? "none" : frontChanges.joined(separator: ", "))")
for window in seen { print("window watch: visible \(window.text)") }
for app in focusTakers { print("window watch: took the keyboard: \(app)") }
print("window watch: \(seen.count) visible windows, \(focusTakers.count) focus takes")
if process.terminationStatus != 0 { exit(process.terminationStatus) }
exit(seen.isEmpty && focusTakers.isEmpty ? 0 : 1)
