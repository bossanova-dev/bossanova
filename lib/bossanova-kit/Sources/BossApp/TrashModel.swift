import BossClient
import BossCore
import Dependencies
import Foundation
import Observation
import Sharing

/// The Trash's state and actions (services/web/src/features/sessions/hooks/useSessionTrash.ts):
/// the caller's own archived sessions, with restore, delete and empty. A failed action reports in
/// the window's banner, as the web's toast does.
@MainActor
@Observable
public final class TrashModel {
  /// Newest first; nil while loading.
  public var sessions: [Session]?
  /// Organizations whose sessions or machines could not be read, so the list may leave out
  /// archived sessions that Empty trash would still delete.
  public var unread: [OrganizationReadFailure] = []
  public var error: String?
  /// The session a restore or delete runs on, or `all` while emptying.
  public var busy: String?
  @ObservationIgnored public let app: AppModel
  @ObservationIgnored @Dependency(\.backend) public var router
  @ObservationIgnored @SharedReader(.sessions) public var list

  public init(app: AppModel) { self.app = app }

  public func load() async {
    do {
      let t = try await router.current.trashedSessions()
      (sessions, unread, error) = (t.sessions, t.unread, nil)
    } catch {
      (sessions, unread, self.error) = ([], [], error.localizedDescription)
    }
  }

  /// Runs an action under `key`, reporting its failure; nil when it failed.
  public func run<T>(_ key: String, _ body: (any BossBackend) async throws -> T) async -> T? {
    busy = key
    defer { busy = nil }
    do {
      return try await body(router.current)
    } catch {
      app.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      return nil
    }
  }

  /// Brings the session back and opens it, as the web goes to its page.
  public func restore(_ s: Session) async {
    guard let r = await run(s.id, { try await $0.restoreSession(id: s.id) }) else { return }
    sessions?.removeAll { $0.id == s.id }
    let name = SessionTrash.name(r.session)
    let text = r.setupError.isEmpty ? "Restored “\(name)”" : "Restored “\(name)”, but its setup script failed: \(r.setupError)"
    // Opening the sessions list again, below, is felt already.
    app.banner = AppModel.Banner(text: text, isError: !r.setupError.isEmpty, feel: r.setupError.isEmpty ? AppModel.Banner.Feel.none : .error)
    try? await $list.load()
    app.sidebarSelection = .view(.all)
    app.open(sessionID: r.session.id)
  }

  public func askDelete(_ s: Session) {
    let name = SessionTrash.name(s)
    app.confirm = AppModel.Confirmation(
      title: "Delete “\(name)” for good?",
      message:
        "This removes the session and its chats. Its local branch is deleted too, unless it holds commits that are not anywhere else. It cannot be restored.",
      actionTitle: "Delete", isDestructive: true
    ) { [weak self] in
      guard let self, await self.run(s.id, { try await $0.deleteSession(id: s.id) }) != nil else { return }
      self.sessions?.removeAll { $0.id == s.id }
      self.app.banner = AppModel.Banner(text: "Deleted “\(name)”", isError: false)
    }
  }

  public func askEmpty() {
    let n = sessions?.count ?? 0
    app.confirm = AppModel.Confirmation(
      title: "Empty the trash?",
      message: n == 1
        ? "This deletes \(SessionTrash.count(n)) and its chats. Its local branch is deleted too, unless it holds commits that are not anywhere else. It cannot be restored."
        : "This deletes all \(SessionTrash.count(n)) and their chats. Their local branches are deleted too, unless they hold commits that are not anywhere else. They cannot be restored.",
      actionTitle: "Empty trash", isDestructive: true
    ) { [weak self] in
      guard let self, let deleted = await self.run("all", { try await $0.emptyTrash() }) else { return }
      // Emptying skips a machine that is offline, whose sessions stay archived: read the trash
      // again rather than assume it is empty, so they keep their Restore and Delete.
      await self.load()
      self.app.banner = AppModel.Banner(text: "Deleted \(SessionTrash.count(deleted))", isError: false)
    }
  }
}
