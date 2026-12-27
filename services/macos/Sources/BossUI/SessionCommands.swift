import AppKit
import BossCore
import Carbon.HIToolbox
import Sharing
import SwiftUI

/// What can be done to a session, in the Session menu: the open one, else the list's highlighted.
struct SessionCommandItems: View {
  let model: AppModel?
  @SharedReader(.sessions) var list

  var session: Session? {
    guard let model, !model.isTrashShown || model.selectedSessionID != nil,
      let id = model.selectedSessionID ?? model.highlightedSessionID, !model.leaving.contains(id)
    else { return nil }
    return list.sessions.first { $0.id == id }
  }

  var body: some View {
    let s = session
    item("Merge…", .merge, s) { m, s in m.askMerge(s) }
      .keyboardShortcut("m", modifiers: [.command, .shift])
      .disabled(s.map { $0.isMerging || model?.merges[$0.id] != nil } ?? true)
    item("Send Back…", .sendback, s) { m, s in m.sendBackSession = s }
    item("Not Now", .snooze, s) { m, s in m.snooze(s) }
    Button("Next That Needs You") { model?.step(\.next, in: list.sessions) }
      .keyboardShortcut(.downArrow, modifiers: [.command, .option])
      .disabled(model?.queue(list.sessions).next == nil)
    Button("Previous That Needs You") { model?.step(\.previous, in: list.sessions) }
      .keyboardShortcut(.upArrow, modifiers: [.command, .option])
      .disabled(model?.queue(list.sessions).previous == nil)
    Divider()
    item("Archive", .archive, s) { m, s in m.archive(s) }
      .keyboardShortcut(.delete, modifiers: .command)
      .disabled(s?.archivePending == true)
  }

  func item(_ title: String, _ action: SessionAction, _ s: Session?, run: @escaping (AppModel, Session) -> Void) -> some View {
    Button(title) { if let model, let s { run(model, s) } }
      .disabled(s.map { model?.applies(action, to: $0) != true } ?? true)
  }
}

/// ⌘⌫ in a text box deletes the line, as everywhere on the Mac. The menu bar hears a key before the
/// box does, so without this it would archive the session being written to.
struct DeleteStaysInText: ViewModifier {
  @State private var monitor: Any?

  func body(content: Content) -> some View {
    content
      .onAppear {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
          MainActor.assumeIsolated { Self.take(event) } ? nil : event
        }
      }
      .onDisappear {
        monitor.map(NSEvent.removeMonitor)
        monitor = nil
      }
  }

  static func take(_ event: NSEvent) -> Bool {
    let modifiers = event.modifierFlags.intersection([.command, .control, .option, .shift])
    guard event.keyCode == kVK_Delete, modifiers == .command, let responder = event.window?.firstResponder,
      AppModel.isTextEntry(responder)
    else { return false }
    responder.keyDown(with: event)
    return true
  }
}

/// The Dock icon's menu and leaving the app, which only an app delegate hears of.
@MainActor
public final class BossAppDelegate: NSObject, NSApplicationDelegate {
  public weak var model: AppModel?
  /// Opens the main window, or brings it forward.
  public var showMain: () -> Void = {}
  /// The last thing before the app is gone, when a waiting update goes in.
  public var willTerminate: () -> Void = {}
  /// Read once the app's backend is set.
  private lazy var list = SharedReader(.sessions)

  /// How many of the sessions that need the person the Dock's menu names.
  static let named = 3

  public func applicationDockMenu(_ sender: NSApplication) -> NSMenu? {
    model.map { dockMenu(list.wrappedValue.sessions, model: $0) }
  }

  func dockMenu(_ sessions: [Session], model: AppModel) -> NSMenu {
    let waiting = SessionGrouping.sorted(model.staying(sessions).filter(\.needsPerson), by: .quickest)
    let menu = NSMenu()
    for s in waiting.prefix(Self.named) {
      menu.addItem(item([s.need?.label, s.displayTitle].compactMap(\.self).joined(separator: ": "), #selector(openSession), id: s.id))
    }
    if waiting.count > Self.named { menu.addItem(item("\(waiting.count - Self.named) more…", #selector(openNeedsYou))) }
    if !waiting.isEmpty { menu.addItem(.separator()) }
    if model.capabilities.contains(.machineContent) { menu.addItem(item("New Session…", #selector(newSession))) }
    return menu
  }

  private func item(_ title: String, _ action: Selector, id: String? = nil) -> NSMenuItem {
    let item = NSMenuItem(title: title, action: action, keyEquivalent: "")
    item.target = self
    item.representedObject = id
    return item
  }

  @objc func openSession(_ item: NSMenuItem) {
    guard let id = item.representedObject as? String else { return }
    model?.isTrashShown = false
    model?.selectedSessionID = id
    comeForward()
  }

  @objc func openNeedsYou(_ item: NSMenuItem) {
    model?.show(.view(.needs))
    comeForward()
  }

  @objc func newSession(_ item: NSMenuItem) {
    model?.isNewSessionShown = true
    comeForward()
  }

  private func comeForward() {
    showMain()
    NSApp?.activate()
  }

  public func applicationWillTerminate(_ notification: Notification) { willTerminate() }

  /// What waits for Undo goes now, or it would never go.
  public func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
    guard let model, !model.leaving.isEmpty else { return .terminateNow }
    Task {
      let done = Task { await model.finishLeaving() }
      // A computer that does not answer must not keep the app open.
      let limit = Task {
        try await Task.sleep(for: .seconds(4))
        sender.reply(toApplicationShouldTerminate: true)
      }
      await done.value
      limit.cancel()
      sender.reply(toApplicationShouldTerminate: true)
    }
    return .terminateLater
  }
}
