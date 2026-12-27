import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The Trash (services/web/src/features/sessions/pages/SessionTrash.tsx): the header naming the
/// page, then a settings column of the archived sessions, each with Restore and Delete, under
/// Empty trash. Restore brings a session back on its branch with a new worktree; Delete removes
/// it and its chats for good, and its local branch unless that holds commits that are not
/// anywhere else.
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
        "Trash", lede: "Archived sessions wait here. Restore one to bring it back on its branch.",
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
      EmptyState(title: "Couldn’t load the trash", message: error, isDanger: true) {
        Button("Try Again") { Task { await trash.load() } }.pillButton(small: true)
      }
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
