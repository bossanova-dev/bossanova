import BossClient
import BossCore
import Sharing
import SwiftUI

/// The view's filter bar (shared/ui/views/FilterBar.tsx and FilterBar.css): one chip per facet in
/// use, `Facet | is | values | ×`, then Add filter, which opens the Filter menu's panel, and at the
/// right Clear (Reset on a saved view) and Save while the filter is edited. Save names a new view,
/// or on a saved view saves the filter over its own.
struct FilterBar: View {
  @Bindable var model: AppModel
  let sessions: [Session]
  let names: [String: String]
  @SharedReader(.savedViews) var savedViews

  var body: some View {
    HStack(spacing: Scale.sp4) {
      ScrollView(.horizontal, showsIndicators: false) {
        HStack(spacing: Scale.sp4) {
          // The web's facet order, which is SessionFacet's own.
          ForEach(SessionFacet.allCases.filter { model.filter.selection[$0] != nil }) { facet in
            FilterChip(model: model, facet: facet, sessions: sessions, names: names)
          }
          FilterMenu(model: model, sessions: sessions, names: names, title: "Add filter", icon: .plus, iconSize: Scale.iconMd, opensOnKey: false)
            .buttonStyle(AddFilterStyle())
            .labelStyle(.iconOnly)
        }
      }
      if let reset = model.filterResetLabel {
        Button(reset) { model.resetFilter() }.buttonStyle(FilterBarActionStyle(isSave: false))
        Button("Save", action: save).buttonStyle(FilterBarActionStyle(isSave: true)).padding(.leading, -Scale.sp4)
      }
    }
    // `.ui-fbar`: a box on `--bg-4`, ringed in `--border-panel`, 8pt in from the pane.
    .padding(Scale.sp10 + Scale.strokeHair)
    .background(
      RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.bg4)
        .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.borderPanel, lineWidth: Scale.strokeHair)))
    .padding(.horizontal, Scale.sp8)
    .padding(.bottom, Scale.sp8)
  }

  func save() {
    guard let id = model.savedViewID else {
      model.isNamingView = true
      return
    }
    let filter = model.filter
    Task {
      do {
        let v = try await model.router.current.updateSavedViewFilter(id: id, filter: filter)
        try? await $savedViews.load()
        model.open(v)
        model.banner = AppModel.Banner(text: "View saved · \(v.name)", isError: false)
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
    }
  }
}

/// One facet's chip (`.ui-fchip`): its name, the operator, the values and a remove button, each a
/// segment on `--btn` split by hairlines inside one ringed box.
struct FilterChip: View {
  @Bindable var model: AppModel
  let facet: SessionFacet
  let sessions: [Session]
  let names: [String: String]

  /// The picked values in the menu's order.
  var values: [String] {
    let picked = model.filter.selection[facet] ?? []
    let order = facet.options(in: sessions, names: names)
    return order.filter(picked.contains) + picked.subtracting(order).sorted()
  }

  var body: some View {
    let values = values
    let negated = model.filter.negated.contains(facet)
    let op = SessionFacet.operatorText(valueCount: values.count, negated: negated)
    let labels = values.map { facet.valueLabel($0, names: names) }
    HStack(spacing: 0) {
      Text(facet.label).foregroundStyle(Palette.body).chipSegment()
      separator
      if facet.isNegatable {
        Button(op) { model.filter.flip(facet) }
          .buttonStyle(ChipSegmentStyle())
          .help(negated ? "Show sessions with these values" : "Hide sessions with these values")
      } else {
        Text(op).foregroundStyle(Palette.secondary).chipSegment()
      }
      separator
      FacetValuesButton(model: model, facet: facet, sessions: sessions, names: names) {
        HStack(spacing: Scale.sp4) {
          ForEach(values.prefix(values.count > 1 ? 3 : 1), id: \.self) { v in
            ValueGlyph(facet: facet, value: v, sessions: sessions, statusSize: Scale.iconSm)
          }
          Text(labels.count == 1 ? labels[0] : "\(labels.count) \(facet.plural)")
        }
      }
      .buttonStyle(ChipSegmentStyle(ink: Palette.body))
      .help(labels.joined(separator: ", "))
      separator
      Button {
        model.filter.clear(facet)
      } label: {
        Image(web: .x, size: Scale.iconSm)
      }
      .buttonStyle(ChipSegmentStyle())
      .help("Remove the \(facet.label) filter")
      .accessibilityLabel("Remove \(facet.label) filter")
    }
    .font(.system(size: Scale.fsMini))
    .lineLimit(1)
    // Width alone is fixed, so each segment fills the chip's height as a flex item does.
    .fixedSize(horizontal: true, vertical: false)
    // `.ui-fchip` clips its segments inside its border, so the ring sits on the bar behind it.
    .frame(height: Scale.hCtlSm - 2 * Scale.strokeHair)
    .clipShape(RoundedRectangle(cornerRadius: Scale.rControl - Scale.strokeHair))
    .padding(Scale.strokeHair)
    .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
  }

  var separator: some View { Rectangle().fill(Token.chipSep).frame(width: Scale.strokeHair) }
}

extension View {
  /// A chip segment's box: 6pt either side, the chip's height, on `--btn`; the chip's clip rounds
  /// the end segments' corners.
  fileprivate func chipSegment(isLit: Bool = false) -> some View {
    padding(.horizontal, Scale.sp6)
      .frame(maxHeight: .infinity)
      .background(isLit ? Token.btnHover : Token.btn)
  }
}

/// A chip's operator, values or remove button (`.ui-fchip button`): `--btn`, and `--btn-hover`
/// with `--text-2` under the pointer.
struct ChipSegmentStyle: ButtonStyle {
  var ink = Palette.secondary

  func makeBody(configuration: Configuration) -> some View { ChipSegmentBody(configuration: configuration, ink: ink) }
}

struct ChipSegmentBody: View {
  let configuration: ButtonStyleConfiguration
  let ink: Color
  @State var isHovered = false

  var body: some View {
    let lit = isHovered || configuration.isPressed
    configuration.label
      .foregroundStyle(lit ? Palette.body : ink)
      .chipSegment(isLit: lit)
      .contentShape(Rectangle())
      .onHover { isHovered = $0 }
  }
}

/// Add filter (`.ui-fbar-add`): a 24pt round button holding the plus, filled on hover.
struct AddFilterStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View { AddFilterBody(configuration: configuration) }
}

struct AddFilterBody: View {
  let configuration: ButtonStyleConfiguration
  @State var isHovered = false

  var body: some View {
    let lit = isHovered || configuration.isPressed
    configuration.label
      .foregroundStyle(lit ? Token.text : Palette.secondary)
      .frame(width: Scale.hCtlSm, height: Scale.hCtlSm)
      .background(Circle().fill(lit ? Token.hover : Color.clear))
      .contentShape(Circle())
      .modifier(Pressed(isPressed: configuration.isPressed))
      .onHover { isHovered = $0 }
  }
}

/// Clear, Reset and Save (`.ui-fbar-act`): 24pt pills of 12pt words; Save sits raised on `--btn`.
struct FilterBarActionStyle: ButtonStyle {
  let isSave: Bool

  func makeBody(configuration: Configuration) -> some View {
    FilterBarActionBody(configuration: configuration, isSave: isSave)
  }
}

struct FilterBarActionBody: View {
  let configuration: ButtonStyleConfiguration
  let isSave: Bool
  @State var isHovered = false

  var body: some View {
    let lit = isHovered || configuration.isPressed
    configuration.label
      .font(.system(size: Scale.fsMini, weight: .medium))
      .foregroundStyle(lit && !isSave ? Token.text : Palette.body)
      .padding(.horizontal, Scale.sp8)
      .frame(height: Scale.hCtlSm)
      .background {
        if isSave {
          Capsule().fill(lit ? Token.btnHover : Token.btn)
            .shadow(color: Palette.cardShadow, radius: 1, y: 0.5)
            .overlay(Capsule().strokeBorder(lit ? Token.ringStrong : Token.ring, lineWidth: Scale.strokeHair))
        }
      }
      .contentShape(Capsule())
      .modifier(Pressed(isPressed: configuration.isPressed))
      .onHover { isHovered = $0 }
  }
}
