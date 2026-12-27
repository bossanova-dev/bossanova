import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// A file from another app's share sheet. iOS copies it into the app's inbox, where nothing else
/// would remove it.
@MainActor
enum IncomingFile {
  static func take(_ url: URL, _ model: AppModel) {
    guard url.isFileURL else { return }
    let kept = PickedFile.copy(url)
    if url.pathComponents.suffix(2).first == "Inbox" { try? FileManager.default.removeItem(at: url) }
    if let kept { model.incomingFiles.append(kept) } else { model.banner = AppModel.Banner(text: "That file couldn’t be read", isError: true) }
  }
}

/// Where a file from another app goes: a session, then its chat when it has several. Picking one
/// opens the chat with the file in its reply box; nothing is sent.
struct SendToSheet: View {
  let model: AppModel
  @SharedReader(.sessions) var list
  @State private var search = ""
  @State private var openID: String?

  var words: String { search.trimmingCharacters(in: .whitespaces) }
  var sessions: [Session] {
    list.sessions
      .filter { s in words.isEmpty || [s.displayTitle, s.repoDisplayName, s.branchName, s.trackerID ?? ""].contains { $0.localizedStandardContains(words) } }
      .sorted { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) }
  }

  var body: some View {
    SheetFrame(title: "Send to") {
      if model.capabilities.contains(.machineContent) { picker } else { NotVerifiedNote(model: model) }
    }
  }

  var picker: some View {
    let needing = sessions.filter { $0.ask != nil }
    let others = sessions.filter { $0.ask == nil }
    return ScrollView {
      LazyVStack(alignment: .leading, spacing: 0) {
        ForEach(model.incomingFiles, id: \.self) { f in
          FileCard(name: f.lastPathComponent, fileExtension: f.pathExtension, detail: Self.kind(f)).padding(.bottom, Scale.sp6)
        }
        .padding(.horizontal, Phone.gutter)
        group("Needs you", needing)
        group("Recent", others)
        if sessions.isEmpty {
          Group {
            if list.sessions.isEmpty, let error = $list.loadError {
              ErrorNote(error.localizedDescription) { model.router.readAgain() }
            } else if list.isAwaitingAnswer { LoadingNote("Loading sessions…") } else { ListNote(text: words.isEmpty ? "No sessions yet" : "No sessions match “\(words)”") }
          }
          .padding(.vertical, Scale.sp32).frame(maxWidth: .infinity)
        }
      }
      .padding(.vertical, Scale.sp8)
    }
    .searchable(text: $search, placement: .navigationBarDrawer(displayMode: .always), prompt: "Find a session")
    .scrollDismissesKeyboard(.immediately)
  }

  @ViewBuilder func group(_ title: String, _ sessions: [Session]) -> some View {
    if !sessions.isEmpty {
      Text(title).font(Face.miniMedium).foregroundStyle(Palette.secondary)
        .padding(.horizontal, Phone.gutter).padding(.top, Scale.sp14).padding(.bottom, Scale.sp4)
        .accessibilityAddTraits(.isHeader)
      ForEach(sessions) { s in
        VStack(alignment: .leading, spacing: 0) {
          Button { moving { openID = openID == s.id ? nil : s.id } } label: { SendToRow(session: s, isOpen: openID == s.id) }
            .buttonStyle(.row)
          if openID == s.id { SendToChats(session: s, model: model) { choose($0, in: s) } }
        }
      }
    }
  }

  func choose(_ chat: Chat, in session: Session) {
    model.filesForChat[chat.id, default: []] += model.incomingFiles
    model.incomingFiles = []
    model.open(sessionID: session.id, tab: .chats, chatID: chat.id)
  }

  /// "CSV · 48 KB".
  static func kind(_ url: URL) -> String {
    let size = (try? url.resourceValues(forKeys: [.fileSizeKey]))?.fileSize.map { Int64($0).formatted(.byteCount(style: .file)) }
    return [url.pathExtension.uppercased(), size ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
  }
}

/// A session to send to: what it is doing, its title, and how many chats it would ask about.
private struct SendToRow: View {
  let session: Session
  let isOpen: Bool
  @Dependency(\.date.now) var now

  var state: String {
    let agent = AgentChoice.agentLabel(session.agentName)
    switch session.ask?.kind {
    case .question: return "\(agent) has a question"
    case .fix: return "Needs a fix"
    case .review: return "Ready to review"
    case .merge: return "Ready to merge"
    case nil: break
    }
    return session.hasActiveChat ? "\(agent) is working" : "Idle"
  }

  var body: some View {
    HStack(spacing: Scale.sp12) {
      StatusGlyph(kind: session.ask.map { StatusGlyph.Kind($0.kind) } ?? (session.hasActiveChat ? .working : .idle))
      VStack(alignment: .leading, spacing: Scale.sp2) {
        Text(session.displayTitle).font(Face.bodyMedium).foregroundStyle(Palette.title).lineLimit(2)
        Text([session.repoDisplayName, state, RelativeTime.rowAge(session.updatedAt, now: now)].filter { !$0.isEmpty }.joined(separator: " · "))
          .font(Face.mini).foregroundStyle(Palette.secondary).lineLimit(1)
      }
      .multilineTextAlignment(.leading)
      Spacer(minLength: 0)
      if let count = session.chatCount, count > 1 {
        Text("\(count) chats").font(Face.mini).foregroundStyle(Palette.secondary).fixedSize()
        Image(web: .caretR, size: Scale.iconMd).foregroundStyle(Palette.secondary).rotationEffect(.degrees(isOpen ? 90 : 0))
      }
    }
    .lineItem()
    .accessibilityElement(children: .combine)
  }
}

/// The chats of the session tapped. One on its own is the answer already.
private struct SendToChats: View {
  let session: Session
  let model: AppModel
  let choose: (Chat) -> Void
  @SharedReader var list: ChatList

  init(session: Session, model: AppModel, choose: @escaping (Chat) -> Void) {
    self.session = session
    self.model = model
    self.choose = choose
    _list = SharedReader(.chats(session.id))
  }

  var body: some View {
    let labels = list.labels(sessionTitle: session.title)
    VStack(alignment: .leading, spacing: 0) {
      if list.isDaemonOffline {
        note("Its computer is offline")
      } else if list.chats.isEmpty {
        if let error = $list.loadError {
          ErrorNote(error.localizedDescription) { model.router.readAgain() }.padding(Scale.sp12)
        } else if $list.isLoading { LoadingNote("Loading chats…").padding(Scale.sp12) } else { note("It has no chat to send to yet") }
      } else if list.chats.count > 1 {
        ForEach(list.newestFirst) { c in
          Button { choose(c) } label: { ChatRow(chat: c, title: labels[c.id] ?? c.title, isAged: true) }.buttonStyle(.row)
        }
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .overlay(alignment: .leading) { Rectangle().fill(Token.border2).frame(width: 1) }
    .padding(.leading, Scale.sp24)
    .onChange(of: list.chats, initial: true) { if list.chats.count == 1, let only = list.chats.first { choose(only) } }
  }

  func note(_ words: String) -> some View {
    Text(words).font(Face.small).foregroundStyle(Palette.secondary).padding(Scale.sp12)
  }
}
