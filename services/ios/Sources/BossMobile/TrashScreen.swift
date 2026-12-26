import BossApp
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// The Trash: archived sessions, each with Restore and Delete, under Empty trash.
struct TrashScreen: View {
  @Bindable var model: AppModel
  @State private var trash: TrashModel
  @Dependency(\.date.now) var now

  init(model: AppModel) {
    self.model = model
    _trash = State(initialValue: TrashModel(app: model))
  }

  var body: some View {
    Group {
      if model.hasFullMachineContent { content } else { NotVerifiedNote(model: model) }
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Palette.content.ignoresSafeArea())
    .navigationTitle("Trash")
    .toolbarTitleDisplayMode(.inline)
    .toolbar {
      ToolbarItem(placement: .topBarLeading) {
        Button { model.isSidebarPopoverShown = true } label: { Image(web: .menu, size: Scale.iconXl) }.accessibilityLabel("Show sidebar")
      }
      if trash.sessions?.isEmpty == false {
        ToolbarItem(placement: .topBarTrailing) {
          Button("Empty") { trash.askEmpty() }
            .foregroundStyle(Token.red)
            .disabled(!SessionTrash.canEmpty(isBusy: trash.busy != nil, unread: trash.unread))
            .accessibilityLabel("Empty trash")
        }
      }
    }
    .task { if model.hasFullMachineContent { await trash.load() } }
  }

  @ViewBuilder var content: some View {
    if let error = trash.error {
      EmptyNote(title: "Couldn’t load the trash", message: error, isDanger: true) {
        Button("Try again") { Task { await trash.load() } }.buttonStyle(.pillPrimary)
      }
    } else if let sessions = trash.sessions, !sessions.isEmpty || !trash.unread.isEmpty {
      List {
        if let notice = SessionTrash.notice(trash.unread, subject: "Archived sessions") {
          VStack(alignment: .leading, spacing: Scale.sp4) {
            Text(notice)
            ForEach(SessionTrash.noticeDetail(trash.unread), id: \.self) { Text($0).font(Face.mini) }
          }
          .font(Face.small)
          .foregroundStyle(Token.red)
          .listRowBackground(Palette.card)
        }
        if !sessions.isEmpty {
          Section {
            ForEach(sessions) { row($0) }.listRowBackground(Palette.card)
          } header: {
            Text(SessionTrash.count(sessions.count))
          } footer: {
            Text("Restore one to bring it back on its branch with a new worktree.")
          }
        }
      }
      .tokenGround()
      .refreshable { await trash.load() }
    } else if trash.sessions != nil {
      EmptyNote(title: "Trash is empty", message: "Sessions you archive show up here.", icon: .trash)
    } else {
      ProgressView()
    }
  }

  func row(_ s: Session) -> some View {
    let name = SessionTrash.name(s)
    return HStack(spacing: Scale.sp10) {
      VStack(alignment: .leading, spacing: Scale.sp3) {
        Text(name).font(Face.bodyMedium).foregroundStyle(Palette.title).lineLimit(2)
        HStack(alignment: .firstTextBaseline, spacing: Scale.sp6) {
          if let mark = model.repoMark(of: s) { RepoMarkView(mark: mark).alignmentGuide(.firstTextBaseline) { $0.height - Scale.sp3 } }
          Text(SessionTrash.description(s, now: now)).font(Face.mini).foregroundStyle(Palette.secondary)
        }
      }
      Spacer(minLength: Scale.sp4)
      Button(trash.busy == s.id ? "Working…" : "Restore") { Task { await trash.restore(s) } }
        .buttonStyle(.pill)
        .accessibilityLabel("Restore \(name)")
    }
    .padding(.vertical, Scale.sp4)
    .disabled(trash.busy != nil)
    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
      Button("Delete", role: .destructive) { trash.askDelete(s) }.tint(Token.redFill)
    }
    .contextMenu {
      Button { Task { await trash.restore(s) } } label: { Label(menu: "Restore", .up) }
      Button(role: .destructive) { trash.askDelete(s) } label: { Label(menu: "Delete…", .trash) }
    }
  }
}
