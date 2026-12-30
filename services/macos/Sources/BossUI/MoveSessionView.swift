import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// Asks which computer a session goes on at, and starts its move there (MoveSessionDialog.tsx).
struct MoveSessionView: View {
  let session: Session
  @State var choice: MoveChoice
  @SharedReader(.machines) var machines
  @SharedReader(.offlineMachines) var offline
  @Environment(\.dismiss) var dismiss

  init(session: Session, model: AppModel) {
    self.session = session
    _choice = State(initialValue: MoveChoice(session, model: model))
  }

  var body: some View {
    let computers = choice.computers(machines, offline: offline.machines)
    let target = choice.target(among: computers)
    VStack(alignment: .leading, spacing: Scale.sp12) {
      Text(MoveChoice.title).font(.title3.bold())
      Text(MoveChoice.explanation).foregroundStyle(Palette.body).fixedSize(horizontal: false, vertical: true)
      Picker("Computer", selection: Binding(get: { target?.id ?? "" }, set: { choice.choose($0) })) {
        ForEach(computers) { machine in
          Text(MoveChoice.name(machine)).tag(machine.id).disabled(!machine.isOnline)
        }
      }
      .pickerStyle(.radioGroup)
      .disabled(choice.isStarting)
      if let note = choice.note(to: target) {
        Text(note).foregroundStyle(Palette.body).fixedSize(horizontal: false, vertical: true)
      }
      HStack {
        Spacer()
        Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
        Button(target.map { "Move to \($0.hostname)" } ?? "Move") {
          Task { if await choice.start(to: target) { dismiss() } }
        }
        .keyboardShortcut(.defaultAction)
        .disabled(!choice.canStart(to: target))
      }
    }
    .padding(Scale.sp20)
    .frame(width: 440)
    .task(id: target?.id) { await choice.check(target) }
  }
}
