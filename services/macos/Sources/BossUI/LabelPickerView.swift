import BossClient
import BossCore
import Sharing
import SwiftUI

/// The label picker (the web's SessionLabelPicker): "Change or add labels…" over the machine's
/// labels with their checkboxes, the attached ones first. Ticking keeps it open. A name no label
/// has offers "Create new label", which asks for one of the web's colours, then creates the label
/// and attaches it.
struct LabelPickerView: View {
  let session: Session
  let model: AppModel
  @State var all: [SessionLabel] = []
  @State var attached: Set<String> = []
  @State var first: Set<String> = []
  @State var query = ""
  @State var naming: String?
  @State var isCreating = false
  @State var highlight = -1
  @State var writes = SerialWrites()
  /// Why the labels could not be read, which is not the same as having none.
  @State var unread: String?
  @State var isRead = false
  @FocusState var isSearchFocused: Bool

  var machineID: String { session.daemonID.isEmpty ? "local" : session.daemonID }

  var rows: [LabelPicker.Row] { LabelPicker.rows(all: all, attached: attached, first: first, query: query) }

  var body: some View {
    if model.applies(.labels, to: session) {
      pickerBody
    } else {
      DeviceNotVerifiedNotice(model: model, session: session)
        .frame(width: 280, height: 260)
    }
  }

  var pickerBody: some View {
    VStack(alignment: .leading, spacing: 0) {
      FilterSearchField(
        placeholder: naming == nil ? "Change or add labels…" : "Pick a color for label", label: "Change or add labels",
        text: $query
      )
      .focused($isSearchFocused)
      .disabled(naming != nil)
      .onChange(of: query) { highlight = -1 }
      .onKeyPress(.downArrow) { move(1) }
      .onKeyPress(.upArrow) { move(-1) }
      .onKeyPress(.return) { pickHighlighted() }
      VStack(spacing: 0) {
        if let name = naming {
          ForEach(LabelPicker.colors, id: \.hex) { color in
            FilterRow(isHighlighted: false, action: { create(name, color.hex) }) {
              Circle().fill(Color(hex: color.hex) ?? Palette.secondary).frame(width: Scale.icon2xs, height: Scale.icon2xs)
              Text(color.name)
              Spacer(minLength: Scale.sp16)
            }
          }
        } else {
          ForEach(Array(rows.enumerated()), id: \.offset) { i, row in
            switch row {
            case .label(let label, let checked):
              FilterRow(isHighlighted: i == highlight, action: { toggle(label) }) {
                FilterCheckbox(isOn: checked)
                Circle().fill(Color(hex: label.color) ?? Palette.secondary).frame(width: Scale.icon2xs, height: Scale.icon2xs)
                Text(label.name)
                Spacer(minLength: Scale.sp16)
              }
              .accessibilityAddTraits(checked ? .isSelected : [])
            case .create(let name):
              FilterRow(isHighlighted: i == highlight, action: { naming = name }) {
                Image(web: .plus, size: Scale.iconMd).foregroundStyle(Palette.secondary)
                Text("Create new label “\(name)”")
                Spacer(minLength: Scale.sp16)
              }
            }
          }
          if let unread {
            Text("The labels couldn’t be loaded. \(unread)")
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Token.red)
              .fixedSize(horizontal: false, vertical: true)
              .padding(.horizontal, Scale.sp12)
              .padding(.vertical, Scale.sp6)
          } else if rows.isEmpty {
            Text(isRead ? "No labels yet. Type a name to create one." : "Loading labels…")
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.secondary)
              .padding(.horizontal, Scale.sp12)
              .padding(.vertical, Scale.sp6)
          }
        }
      }
      .padding(.vertical, Scale.sp6)
    }
    .frame(width: 260)
    .background(Palette.menu)
    .task {
      attached = Set(session.labels.map(\.id))
      first = attached
      isSearchFocused = true
      do { all = try await model.router.current.labels(machineID: machineID) } catch {
        all = session.labels
        unread = error.localizedDescription
      }
      isRead = true
    }
  }

  func move(_ step: Int) -> KeyPress.Result {
    guard !rows.isEmpty, naming == nil else { return .ignored }
    highlight = highlight < 0 ? (step > 0 ? 0 : rows.count - 1) : (highlight + step + rows.count) % rows.count
    return .handled
  }

  func pickHighlighted() -> KeyPress.Result {
    let at = highlight >= 0 ? highlight : 0
    guard naming == nil, rows.indices.contains(at) else { return .ignored }
    switch rows[at] {
    case .label(let label, _): toggle(label)
    case .create(let name): naming = name
    }
    return .handled
  }

  func toggle(_ label: SessionLabel) {
    let next = LabelPicker.toggled(attached, label.id)
    attached = next
    save(next)
  }

  func create(_ name: String, _ color: String) {
    guard !isCreating else { return }
    let backend = model.router.current
    isCreating = true
    Task {
      defer { isCreating = false }
      do {
        let label = try await backend.createLabel(machineID: machineID, name: name, color: color)
        all.append(label)
        let next = attached.union([label.id])
        attached = next
        save(next)
        naming = nil
        query = ""
        model.labelPickerSessionID = nil
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
    }
  }

  /// Each write replaces the session's whole set, so they run one after another in the order the
  /// ticks were made, as the web serialises its picker's writes: the last tick is the set that
  /// stays, whichever write the network would have finished first.
  func save(_ ids: Set<String>) {
    let backend = model.router.current
    let id = session.id
    writes.enqueue {
      do {
        try await backend.setLabels(sessionID: id, labelIDs: Array(ids))
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
    }
  }
}
