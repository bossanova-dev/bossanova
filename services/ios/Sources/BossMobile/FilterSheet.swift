import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// The Filter menu as a sheet: the facets, and each one's values with their glyph and count.
/// Typing finds a value in any facet, as the web's field does.
struct FilterSheet: View {
  @Bindable var model: AppModel
  let sessions: [Session]
  let names: [String: String]
  @State private var query = ""
  @Environment(\.dismiss) private var dismiss

  var facets: [SessionFacet] { SessionFacet.menuOrder.filter { !$0.options(in: sessions, names: names).isEmpty } }

  var found: [(facet: SessionFacet, value: String)] {
    facets.flatMap { f in
      f.options(in: sessions, names: names).filter { f.valueLabel($0, names: names).localizedCaseInsensitiveContains(query) }.map { (f, $0) }
    }
  }

  var body: some View {
    NavigationStack {
      List {
        if query.isEmpty {
          ForEach(facets) { f in
            NavigationLink(value: f) {
              HStack {
                Text(f.label).foregroundStyle(Palette.title)
                Spacer()
                let on = model.filter.selection[f]?.count ?? 0
                if on > 0 { Text("\(on)").font(Face.small).foregroundStyle(Token.link) }
              }
            }
          }
          .listRowBackground(Palette.card)
        } else {
          ForEach(found, id: \.value) { row in FacetValueRow(model: model, facet: row.facet, value: row.value, sessions: sessions, names: names, showsFacet: true) }
            .listRowBackground(Palette.card)
        }
      }
      .contentMargins(.top, Scale.sp8, for: .scrollContent)
      .tokenGround()
      .navigationTitle("Filter")
      .toolbarTitleDisplayMode(.inline)
      .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Add filter")
      .navigationDestination(for: SessionFacet.self) { FacetValues(model: model, facet: $0, sessions: sessions, names: names) }
      .toolbar {
        ToolbarItem(placement: .topBarLeading) {
          if !model.filter.isEmpty { Button("Clear") { model.clearFilters() } }
        }
        ToolbarItem(placement: .topBarTrailing) { Button("Done", role: .confirm) { dismiss() } }
      }
    }
  }
}

struct FacetValues: View {
  @Bindable var model: AppModel
  let facet: SessionFacet
  let sessions: [Session]
  let names: [String: String]

  var body: some View {
    List {
      if facet.isNegatable, model.filter.selection[facet]?.isEmpty == false {
        Picker("Show sessions that", selection: Binding(
          get: { model.filter.negated.contains(facet) }, set: { model.filter.setNegated(facet, $0) })
        ) {
          Text("Have these").tag(false)
          Text("Don’t").tag(true)
        }
        .pickerStyle(.segmented)
        .listRowBackground(Color.clear)
        .listRowInsets(EdgeInsets())
      }
      Section {
        ForEach(facet.options(in: sessions, names: names), id: \.self) { v in
          FacetValueRow(model: model, facet: facet, value: v, sessions: sessions, names: names)
        }
      }
      .listRowBackground(Palette.card)
    }
    .tokenGround()
    .navigationTitle(facet.label)
    .toolbarTitleDisplayMode(.inline)
  }
}

struct FacetValueRow: View {
  @Bindable var model: AppModel
  let facet: SessionFacet
  let value: String
  let sessions: [Session]
  let names: [String: String]
  var showsFacet = false
  @SharedReader(.repositories) var repositories

  var isOn: Bool { model.filter.selection[facet]?.contains(value) ?? false }

  var body: some View {
    Button { model.filter.toggle(facet, value) } label: {
      HStack(spacing: Scale.sp10) {
        if facet == .status || facet == .needs, let glyph = SessionGroup(rawValue: value)?.glyph ?? SessionNeed(rawValue: value)?.glyph {
          StatusGlyph(kind: glyph)
        }
        if facet == .repository {
          RepoMarkView(
            mark: model.repoMarks(sessions: sessions, repositories: repositories)
              .mark(originURL: value, displayName: facet.valueLabel(value, names: names)))
        }
        if showsFacet { Text(facet.label).foregroundStyle(Palette.secondary) }
        Text(facet.valueLabel(value, names: names)).foregroundStyle(Palette.title).lineLimit(1)
        Spacer(minLength: Scale.sp8)
        let n = facet.count(value, in: sessions)
        if n > 0 { Text("\(n)").font(Face.small).monospacedDigit().foregroundStyle(Palette.secondary) }
        Image(web: .check, size: Scale.fs18).foregroundStyle(Token.accent).opacity(isOn ? 1 : 0)
      }
      .contentShape(Rectangle())
    }
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }
}

/// The filter bar: one chip per facet in use, `Facet is values ×`, then Clear (Reset on a saved
/// view) and Save while the filter is edited.
struct FilterChips: View {
  @Bindable var model: AppModel
  let sessions: [Session]
  let names: [String: String]
  @SharedReader(.savedViews) var savedViews

  var body: some View {
    ScrollView(.horizontal, showsIndicators: false) {
      HStack(spacing: Scale.sp6) {
        ForEach(SessionFacet.allCases.filter { model.filter.selection[$0] != nil }) { chip($0) }
        if let reset = model.filterResetLabel {
          Button(reset) { model.resetFilter() }.font(Face.miniMedium).foregroundStyle(Palette.secondary).padding(.horizontal, Scale.sp6)
          Button("Save", action: save).font(Face.miniMedium.weight(.semibold)).foregroundStyle(Token.link).padding(.horizontal, Scale.sp6)
        }
      }
      .buttonStyle(.plain)
      .padding(.horizontal, Phone.gutter)
      .frame(minHeight: 32)
    }
  }

  func chip(_ f: SessionFacet) -> some View {
    let picked = model.filter.selection[f] ?? []
    let values = f.options(in: sessions, names: names).filter(picked.contains) + picked.subtracting(f.options(in: sessions, names: names)).sorted()
    let isNegated = model.filter.negated.contains(f)
    return HStack(spacing: Scale.sp4) {
      Text(f.label).foregroundStyle(Palette.secondary)
      Button(SessionFacet.operatorText(valueCount: values.count, negated: isNegated)) { model.filter.flip(f) }
        .foregroundStyle(isNegated ? Token.red : Palette.secondary)
        .disabled(!f.isNegatable)
      Button { model.isFilterMenuShown = true } label: {
        Text(values.count == 1 ? f.valueLabel(values[0], names: names) : "\(values.count) \(f.plural)").fontWeight(.medium).foregroundStyle(Palette.title)
      }
      Button { model.filter.clear(f) } label: { Image(web: .x, size: Scale.iconSm).frame(width: 28, height: 32).contentShape(Rectangle()) }
        .foregroundStyle(Palette.secondary)
        .accessibilityLabel("Remove \(f.label) filter")
    }
    .font(Face.mini)
    .lineLimit(1)
    .padding(.leading, Scale.sp12)
    .frame(height: 32)
    .glassEffect(.regular, in: .capsule)
  }

  func save() {
    guard let id = model.savedViewID else { return model.isNamingView = true }
    let filter = model.filter
    Task {
      do {
        let v = try await model.router.current.updateSavedViewFilter(id: id, filter: filter)
        try? await $savedViews.load()
        model.open(v)
        model.banner = AppModel.Banner(text: "View saved · \(v.name)", isError: false)
      } catch { model.banner = AppModel.Banner(text: error.localizedDescription, isError: true) }
    }
  }
}

/// Naming the current filter as a view.
struct NewViewSheet: View {
  let model: AppModel
  @SharedReader(.savedViews) var savedViews
  @State private var name = ""
  @State private var detail = ""
  @FocusState private var isFocused: Bool
  @Environment(\.dismiss) private var dismiss

  var trimmed: String { name.trimmingCharacters(in: .whitespaces) }

  var body: some View {
    NavigationStack {
      Form {
        Section {
          TextField("View name", text: $name).focused($isFocused)
          TextField("Description (optional)", text: $detail)
        } footer: { Text("Saves the current filter and grouping as a tab beside All sessions.") }
        .listRowBackground(Palette.card)
      }
      .tokenForm()
      .navigationTitle("New view")
      .toolbarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) { Button("Cancel", role: .cancel) { dismiss() } }
        ToolbarItem(placement: .confirmationAction) { Button("Create", action: create).disabled(trimmed.isEmpty) }
      }
      .onAppear { isFocused = true }
    }
  }

  func create() {
    let (name, detail, filter) = (trimmed, detail, model.filter)
    let display = ViewDisplayOptions(grouping: model.shownGrouping(savedViews), subSessions: model.shownSubSessions(savedViews))
    Task {
      do {
        let v = try await model.router.current.createSavedView(name: name, description: detail, filter: filter, display: display)
        try? await $savedViews.load()
        model.isNamingView = false
        model.open(v)
        model.banner = AppModel.Banner(text: "View created · \(v.name)", isError: false)
      } catch { model.banner = AppModel.Banner(text: error.localizedDescription, isError: true) }
    }
  }
}
