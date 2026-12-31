import BossClient
import BossCore
import Dependencies
import SwiftUI

/// Send back: the operator's note for the repair agent.
struct SendBackView: View {
  let session: Session
  let model: AppModel
  @Environment(\.dismiss) var dismiss

  var note: String { model[draft: .sendBack(session.id)] }

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text(verbatim: session.prNumber.map { "Send #\($0) back" } ?? "Send back").font(.title3.bold())
      Text("A repair agent picks it up in a new chat with your note. You can undo for a few seconds after sending.")
        .foregroundStyle(Palette.secondary)
      GrowingField(label: "What should change?", text: model.draft(.sendBack(session.id)), prompt: "What should change?", size: Scale.fsSmall, lines: 4...10)
        .startsLineOnShiftReturn()
        .settingsField(width: nil)
      HStack {
        Spacer()
        Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
        Button("Send back") {
          model.sendBack(session, note: note)
          dismiss()
        }
        .keyboardShortcut(.defaultAction)
        .disabled(note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || model.sendingBack[session.id] != nil)
      }
    }
    .padding(20)
    .frame(width: 460)
  }
}

/// The session's history, as its timeline steps.
struct HistoryView: View {
  let session: Session
  let model: AppModel
  @Dependency(\.backend) var router
  @Environment(\.dismiss) var dismiss
  @State var steps: [TimelineStep]?
  @State var error: String?

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      contentBody
    } else {
      VStack(spacing: 0) {
        DeviceNotVerifiedNotice(model: model, session: session)
        Divider()
        HStack {
          Spacer()
          Button("Done") { dismiss() }.keyboardShortcut(.defaultAction)
        }
        .padding(12)
      }
      .frame(width: 520, height: 320)
    }
  }

  var contentBody: some View {
    VStack(alignment: .leading, spacing: 0) {
      Text("History of \(session.displayTitle)").font(.title3.bold()).lineLimit(1).padding(20)
      Divider()
      Group {
        if let steps, !steps.isEmpty {
          List(steps) { step in
            HStack(alignment: .top, spacing: 10) {
              Image(web: icon(step.state), size: 14).foregroundStyle(color(step.state)).frame(width: 16)
              VStack(alignment: .leading, spacing: 2) {
                Text(step.title)
                if !step.detail.isEmpty { Text(step.detail).font(Typography.rowSecondary).foregroundStyle(Palette.secondary) }
              }
              Spacer()
              if let at = step.at {
                Text(at.formatted(date: .abbreviated, time: .shortened)).font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
              }
            }
            .padding(.vertical, 2)
          }
          .listStyle(.inset)
          .tokenList()
        } else if let error {
          EmptyState(title: "History couldn’t be loaded", message: error, isDanger: true) {
            Button("Try again") { Task { await load() } }.pillButton(small: true)
          }
        } else if steps != nil {
          EmptyState(title: "No history yet")
        } else {
          ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        }
      }
      .frame(height: 360)
      Divider()
      HStack {
        Spacer()
        Button("Done") { dismiss() }.keyboardShortcut(.defaultAction)
      }
      .padding(12)
    }
    .frame(width: 520)
    .task { await load() }
  }

  func load() async {
    do {
      steps = try await router.current.timeline(sessionID: session.id)
      error = nil
    } catch {
      self.error = error.localizedDescription
      steps = []
    }
  }

  func icon(_ s: TimelineStep.State) -> WebIconName {
    switch s {
    case .done: .check
    case .current: .spin
    case .failed: .x
    case .pending: .clock
    }
  }

  func color(_ s: TimelineStep.State) -> Color {
    switch s {
    case .done: .bossSuccess
    case .current: .bossAccent
    case .failed: .bossDanger
    case .pending: Palette.secondary
    }
  }
}

/// The session's deleted chats, each with Restore (ChatTrashDialog.tsx): a deleted chat waits here
/// until it is restored or its session is deleted.
struct ChatTrashView: View {
  let session: Session
  let model: AppModel
  @Dependency(\.backend) var router
  @Environment(\.dismiss) var dismiss
  @State var chats: [Chat]?
  @State var error: String?
  @State var restoring: String?

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      contentBody
    } else {
      VStack(spacing: 0) {
        DeviceNotVerifiedNotice(model: model, session: session)
        HStack {
          Spacer()
          Button("Close") { dismiss() }.secondaryButton().keyboardShortcut(.cancelAction)
        }
        .padding(Scale.sp20)
      }
      .frame(width: 480, height: 300)
    }
  }

  var contentBody: some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      Text("Deleted chats").font(Typography.crumb).foregroundStyle(Token.text)
      Group {
        if let error {
          HStack(spacing: Scale.sp8) {
            Text("Deleted chats couldn’t be loaded. \(error)")
              .foregroundStyle(Token.red)
              .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            Button("Try again") { Task { await load() } }.pillButton(small: true)
          }
        } else if let chats {
          if chats.isEmpty {
            Text("No deleted chats in this session.").foregroundStyle(Palette.secondary)
          } else {
            VStack(spacing: 0) {
              ForEach(chats) { chat in
                HStack(spacing: Scale.sp8) {
                  Text(chat.title.isEmpty ? "Chat" : chat.title).foregroundStyle(Token.text).lineLimit(1)
                  Spacer(minLength: Scale.sp8)
                  Button(restoring == chat.id ? "Restoring…" : "Restore") { restore(chat) }
                    .secondaryButton()
                    .disabled(restoring != nil)
                }
                .frame(minHeight: Scale.hCtlLg + Scale.sp8)
              }
            }
          }
        } else {
          Text("Loading deleted chats…").foregroundStyle(Palette.secondary)
        }
      }
      .font(.system(size: Scale.fsSmall))
      Text("Deleted chats are removed for good when the session is deleted.")
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.secondary)
      HStack {
        Spacer()
        Button("Close") { dismiss() }.secondaryButton().keyboardShortcut(.cancelAction)
      }
    }
    .padding(Scale.sp20)
    .frame(width: 480)
    .task { await load() }
  }

  func load() async {
    do {
      chats = try await router.current.trashedChats(sessionID: session.id)
      error = nil
    } catch {
      self.error = error.localizedDescription
    }
  }

  func restore(_ chat: Chat) {
    restoring = chat.id
    Task {
      do {
        try await router.current.restoreChat(sessionID: session.id, chatID: chat.id)
        chats?.removeAll { $0.id == chat.id }
        model.banner = AppModel.Banner(text: "Restored “\(chat.title.isEmpty ? "Chat" : chat.title)”", isError: false)
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
      restoring = nil
    }
  }
}
