import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// A sheet's frame: its title and close button on glass over the web's ground.
struct SheetFrame<Content: View>: View {
  let title: String
  @ViewBuilder let content: Content
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    NavigationStack {
      content
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Palette.content.ignoresSafeArea())
        .navigationTitle(title)
        .toolbarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .cancellationAction) { CloseButton { dismiss() } } }
    }
    .tint(Token.accent)
  }
}

/// Send back: the operator's note for the repair agent.
struct SendBackSheet: View {
  let session: Session
  let model: AppModel
  @State private var note = ""
  @FocusState private var isFocused: Bool
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SheetFrame(title: session.prNumber.map { "Send #\($0) back" } ?? "Send back") {
      VStack(alignment: .leading, spacing: Scale.sp14) {
        Text("A repair agent picks it up in a new chat with your note. You can undo for a few seconds after sending.")
          .font(Face.body).foregroundStyle(Palette.secondary)
        TextField("What should change?", text: $note, axis: .vertical)
          .font(.body).lineLimit(4...10).focused($isFocused)
          .padding(Scale.sp16)
          .frame(maxWidth: .infinity, minHeight: 110, alignment: .topLeading)
          .card()
        Spacer(minLength: 0)
        Button("Send back") {
          model.sendBack(session, note: note)
          dismiss()
        }
        .buttonStyle(.widePrimary)
        .disabled(note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
      }
      .padding(Phone.gutter)
      .onAppear { isFocused = true }
    }
  }
}

/// The session's history, as its timeline steps.
struct HistorySheet: View {
  let session: Session
  let model: AppModel
  @State private var steps: [TimelineStep]?
  @State private var error: String?

  var body: some View {
    SheetFrame(title: "History") {
      if !model.hasFullMachineContent {
        NotVerifiedNote(model: model, session: session)
      } else if let steps, !steps.isEmpty {
        ScrollView {
          VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(steps.enumerated()), id: \.element.id) { i, step in row(step, isLast: i == steps.count - 1) }
          }
          .padding(Phone.gutter)
        }
      } else if let error {
        EmptyNote(title: "History could not be loaded", message: error, isDanger: true)
      } else if steps != nil {
        EmptyNote(title: "No history yet", icon: .clock)
      } else {
        ProgressView()
      }
    }
    .task {
      guard model.hasFullMachineContent else { return }
      do { steps = try await model.router.current.timeline(sessionID: session.id) } catch {
        self.error = error.localizedDescription
      }
    }
  }

  func row(_ step: TimelineStep, isLast: Bool) -> some View {
    HStack(alignment: .top, spacing: Scale.sp14) {
      Image(web: icon(step.state), size: Scale.iconLg)
        .foregroundStyle(color(step.state))
        .frame(width: 30, height: 30)
        .background(Circle().fill(color(step.state).opacity(0.13)))
        .background(alignment: .top) {
          if !isLast { Rectangle().fill(Palette.hairline).frame(width: 1, height: 400).padding(.top, 30) }
        }
      VStack(alignment: .leading, spacing: Scale.sp2) {
        Text(step.title).font(Face.bodyMedium).foregroundStyle(Palette.title)
        if !step.detail.isEmpty { Text(step.detail).font(Face.small).foregroundStyle(Palette.secondary) }
        if let at = step.at { Text(at.formatted(date: .abbreviated, time: .shortened)).font(Face.mini).foregroundStyle(Palette.tertiary) }
      }
      .padding(.top, Scale.sp4)
      .padding(.bottom, Scale.sp20)
      Spacer(minLength: 0)
    }
    .clipped()
    .accessibilityElement(children: .combine)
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
    case .done: Token.green
    case .current: Token.accentTint
    case .failed: Token.red
    case .pending: Palette.secondary
    }
  }
}

/// The session's deleted chats, each with Restore: one waits here until it is restored or its
/// session is deleted.
struct ChatTrashSheet: View {
  let session: Session
  let model: AppModel
  @State private var chats: [Chat]?
  @State private var error: String?
  @State private var restoring: String?

  var body: some View {
    SheetFrame(title: "Deleted chats") {
      if !model.capabilities.contains(.machineContent) {
        NotVerifiedNote(model: model, session: session)
      } else if let error {
        EmptyNote(title: "Couldn’t load deleted chats", message: error, isDanger: true)
      } else if let chats, chats.isEmpty {
        EmptyNote(title: "No deleted chats", message: "Chats you delete from this session wait here.", icon: .trash)
      } else if let chats {
        ScrollView {
          VStack(alignment: .leading, spacing: Scale.sp10) {
            CardRows {
              ForEach(chats) { chat in
                HStack {
                  Text(name(chat)).font(Face.body).foregroundStyle(Palette.title).lineLimit(1)
                  Spacer(minLength: Scale.sp8)
                  Button(restoring == chat.id ? "Restoring…" : "Restore") { restore(chat) }.buttonStyle(.pill).disabled(restoring != nil)
                }
                .padding(.horizontal, Scale.sp16)
                .frame(minHeight: 56)
              }
            }
            Text("Deleted chats are removed for good when the session is deleted.")
              .font(Face.mini).foregroundStyle(Palette.secondary).padding(.horizontal, Scale.sp16)
          }
          .padding(Phone.gutter)
        }
      } else {
        ProgressView()
      }
    }
    .task {
      guard model.capabilities.contains(.machineContent) else { return }
      do { chats = try await model.router.current.trashedChats(sessionID: session.id) } catch { self.error = error.localizedDescription }
    }
  }

  func name(_ chat: Chat) -> String { chat.title.isEmpty ? "Chat" : chat.title }

  func restore(_ chat: Chat) {
    restoring = chat.id
    Task {
      do {
        try await model.router.current.restoreChat(sessionID: session.id, chatID: chat.id)
        chats?.removeAll { $0.id == chat.id }
        model.banner = AppModel.Banner(text: "Restored “\(name(chat))”", isError: false)
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
      restoring = nil
    }
  }
}

/// The machine's labels with their ticks, the attached ones first. A name no label has offers to
/// create it in one of the web's colours.
struct LabelSheet: View {
  let session: Session
  let model: AppModel
  @State private var all: [SessionLabel] = []
  @State private var attached: Set<String> = []
  @State private var first: Set<String> = []
  @State private var query = ""
  @State private var naming: String?
  @State private var writes = SerialWrites()

  var machineID: String { AgentOptions.machineID(session) }

  var body: some View {
    SheetFrame(title: naming.map { "Color for “\($0)”" } ?? "Labels") {
      if model.applies(.labels, to: session) { list } else { NotVerifiedNote(model: model, session: session) }
    }
    .task {
      attached = Set(session.labels.map(\.id))
      first = attached
      all = (try? await model.router.current.labels(machineID: machineID)) ?? session.labels
    }
  }

  var list: some View {
    List {
      Group {
        if let name = naming {
          ForEach(LabelPicker.colors, id: \.hex) { color in
            Button { create(name, color.hex) } label: { dot(color.hex, color.name) }
          }
          Button("Back") { naming = nil }.foregroundStyle(Token.link)
        } else {
          let rows = LabelPicker.rows(all: all, attached: attached, first: first, query: query)
          ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
            switch row {
            case .label(let label, let isOn):
              Button { toggle(label) } label: {
                HStack {
                  dot(label.color, label.name)
                  if isOn { Image(web: .check, size: Scale.fs18).foregroundStyle(Token.accentTint) }
                }
              }
              .accessibilityAddTraits(isOn ? .isSelected : [])
            case .create(let name):
              Button { naming = name } label: { Label(menu: "Create new label “\(name)”", .plus) }
            }
          }
          if rows.isEmpty { Text("No labels yet. Type a name to create one.").foregroundStyle(Palette.secondary) }
        }
      }
      .font(Face.body)
      .foregroundStyle(Palette.title)
      .listRowBackground(Palette.card)
    }
    .tokenGround()
    .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Change or add labels…")
  }

  func dot(_ hex: String, _ name: String) -> some View {
    HStack(spacing: Scale.sp12) {
      Circle().fill(Color(webHex: hex) ?? Palette.secondary).frame(width: Scale.sp10, height: Scale.sp10)
      Text(name)
      Spacer()
    }
    .contentShape(Rectangle())
  }

  func toggle(_ label: SessionLabel) {
    attached = LabelPicker.toggled(attached, label.id)
    save(attached)
  }

  func create(_ name: String, _ color: String) {
    let backend = model.router.current
    Task {
      do {
        let label = try await backend.createLabel(machineID: machineID, name: name, color: color)
        all.append(label)
        attached.insert(label.id)
        save(attached)
        naming = nil
        query = ""
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
    }
  }

  /// Each write replaces the whole set, so they run in the order the ticks were made.
  func save(_ ids: Set<String>) {
    let backend = model.router.current
    let id = session.id
    writes.enqueue {
      do { try await backend.setLabels(sessionID: id, labelIDs: Array(ids)) } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
    }
  }
}
