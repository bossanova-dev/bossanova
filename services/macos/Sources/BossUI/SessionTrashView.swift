import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The Trash's state and actions (services/web/src/features/sessions/hooks/useSessionTrash.ts):
/// the caller's own archived sessions, with restore, delete and empty. A failed action reports in
/// the window's banner, as the web's toast does.
@MainActor
@Observable
final class TrashModel {
  /// Newest first; nil while loading.
  var sessions: [Session]?
  /// Organizations whose sessions or machines could not be read, so the list may leave out
  /// archived sessions that Empty trash would still delete.
  var unread: [OrganizationReadFailure] = []
  var error: String?
  /// The session a restore or delete runs on, or `all` while emptying.
  var busy: String?
  @ObservationIgnored let app: AppModel
  @ObservationIgnored @Dependency(\.backend) var router
  @ObservationIgnored @SharedReader(.sessions) var list

  init(app: AppModel) { self.app = app }

  func load() async {
    do {
      let t = try await router.current.trashedSessions()
      (sessions, unread, error) = (t.sessions, t.unread, nil)
    } catch {
      (sessions, unread, self.error) = ([], [], error.localizedDescription)
    }
  }

  /// Runs an action under `key`, reporting its failure; nil when it failed.
  func run<T>(_ key: String, _ body: (any BossBackend) async throws -> T) async -> T? {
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
  func restore(_ s: Session) async {
    guard let r = await run(s.id, { try await $0.restoreSession(id: s.id) }) else { return }
    sessions?.removeAll { $0.id == s.id }
    let name = SessionTrash.name(r.session)
    let text = r.setupError.isEmpty ? "Restored “\(name)”" : "Restored “\(name)”, but its setup script failed: \(r.setupError)"
    app.banner = AppModel.Banner(text: text, isError: !r.setupError.isEmpty)
    try? await $list.load()
    app.sidebarSelection = .view(.all)
    app.open(sessionID: r.session.id)
  }

  func askDelete(_ s: Session) {
    let name = SessionTrash.name(s)
    app.confirm = AppModel.Confirmation(
      title: "Delete “\(name)” for good?",
      message: "This removes the session, its chats and its local branch. It cannot be restored.",
      actionTitle: "Delete", isDestructive: true
    ) { [weak self] in
      guard let self, await self.run(s.id, { try await $0.deleteSession(id: s.id) }) != nil else { return }
      self.sessions?.removeAll { $0.id == s.id }
      self.app.banner = AppModel.Banner(text: "Deleted “\(name)”", isError: false)
    }
  }

  func askEmpty() {
    let count = SessionTrash.count(sessions?.count ?? 0)
    app.confirm = AppModel.Confirmation(
      title: "Empty the trash?",
      message: "This deletes all \(count), their chats and their local branches. They cannot be restored.",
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

/// The Trash (services/web/src/features/sessions/pages/SessionTrash.tsx): the header naming the
/// page, then a settings column of the archived sessions, each with Restore and Delete, under
/// Empty trash. Restore brings a session back on its branch with a new worktree; Delete removes
/// it, its chats and its local branch for good.
struct SessionTrashView: View {
  @Bindable var model: AppModel

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      SessionTrashContentView(model: model)
    } else {
      VStack(spacing: 0) {
        FrameHeader {
          SidebarToggle(model: model)
          CrumbRoot(title: "Trash", icon: .trash) {}
          Spacer(minLength: Scale.sp12)
        }
        DeviceNotVerifiedNotice(model: model, webPath: "trash")
      }
      .background(Palette.content)
      .focusable()
      .focusEffectDisabled()
      .onKeyPress("?") {
        model.isShortcutsShown = true
        return .handled
      }
    }
  }
}

private struct SessionTrashContentView: View {
  @Bindable var model: AppModel
  @State var trash: TrashModel
  @Dependency(\.date.now) var now

  init(model: AppModel) {
    self.model = model
    _trash = State(initialValue: TrashModel(app: model))
  }

  var body: some View {
    VStack(spacing: 0) {
      FrameHeader {
        SidebarToggle(model: model)
        CrumbRoot(title: "Trash", icon: .trash) { Task { await trash.load() } }
        Spacer(minLength: Scale.sp12)
      }
      SettingsPage(
        "Trash", lede: "Archived sessions wait here. Restore one to bring it back on its branch with a new worktree.",
        fitsContent: true
      ) {
        if let notice = SessionTrash.notice(trash.unread, subject: "Archived sessions") {
          TrashNotice(lead: notice, detail: SessionTrash.noticeDetail(trash.unread))
        }
        content
      }
      // The web's `.page-main` pads its 32pt over the settings page's own.
      .environment(\.settingsPageTop, Scale.sp32 * 2)
    }
    .background(Palette.content)
    .task { await trash.load() }
    // The web's `?` opens its shortcuts here as on every page; the Trash has no keys of its own.
    .focusable()
    .focusEffectDisabled()
    .onKeyPress("?") {
      model.isShortcutsShown = true
      return .handled
    }
  }

  @ViewBuilder var content: some View {
    if let error = trash.error {
      EmptyState(title: "Couldn’t load the trash", message: error, isDanger: true)
    } else if let sessions = trash.sessions {
      if !sessions.isEmpty {
        list(sessions)
      } else if trash.unread.isEmpty {
        EmptyState(title: "Trash is empty", message: "Sessions you archive show up here.")
      }
    } else {
      Text("Loading archived sessions…").font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
    }
  }

  func list(_ sessions: [Session]) -> some View {
    let isComplete = trash.unread.isEmpty
    return SettingsSection("Archived sessions", note: SessionTrash.count(sessions.count)) {
      Button("Empty trash") { trash.askEmpty() }
        .dangerButton()
        .disabled(!SessionTrash.canEmpty(isBusy: trash.busy != nil, unread: trash.unread))
        .help(isComplete ? "" : "Some organizations could not be read")
    } content: {
      ForEach(sessions) { s in row(s) }
    }
  }

  func row(_ s: Session) -> some View {
    let name = SessionTrash.name(s)
    return SettingsRow(name, description: SessionTrash.description(s, now: now)) {
      HStack(spacing: Scale.sp8) {
        Button(trash.busy == s.id ? "Working…" : "Restore") { Task { await trash.restore(s) } }
          .secondaryButton(.page)
          .accessibilityLabel("Restore \(name)")
        Button("Delete") { trash.askDelete(s) }
          .secondaryButton(.page)
          .accessibilityLabel("Delete \(name)")
      }
      .disabled(trash.busy != nil)
      .fixedSize()
    }
  }
}

/// The partial-list notice (features/organizations OrganizationReadFailureNotice on the web's
/// danger Alert): what could not be loaded, then why.
struct TrashNotice: View {
  let lead: String
  let detail: [String]

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp4) {
      Text(lead)
      ForEach(detail, id: \.self) { Text($0) }
    }
    .font(.system(size: 14))
    .foregroundStyle(Palette.dangerNotice)
    .fixedSize(horizontal: false, vertical: true)
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.vertical, Scale.sp12)
    .padding(.horizontal, Scale.sp16)
    .background(RoundedRectangle(cornerRadius: Scale.rSm).fill(Palette.dangerNoticeGround))
    .accessibilityElement(children: .combine)
  }
}
