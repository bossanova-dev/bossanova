import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// The web's sidebar as a pane of glass that slides over the sessions: Sessions and Trash, then
/// Orchestrators, Favorites, Organizations, Daemons and Repositories, and Settings at its foot. A
/// tap outside or a drag to the left puts it away, and a pull from the screen's left edge brings it
/// in under the finger.
struct Drawer: View {
  @Bindable var model: AppModel
  @Binding var isSettingsShown: Bool
  let pull: DrawerPull
  @State private var drag: CGFloat = 0
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    ZStack(alignment: .leading) {
      if model.isSidebarPopoverShown || pull.x != nil {
        Palette.scrim.ignoresSafeArea()
          .opacity(model.isSidebarPopoverShown ? 1 : min(1, (pull.x ?? 0) / DrawerPull.width))
          .onTapGesture { close() }
          .transition(.opacity)
          .accessibilityLabel("Close sidebar")
          .accessibilityAddTraits(.isButton)
          // Its middle is under the drawer.
          .accessibilityActivationPoint(UnitPoint(x: 0.97, y: 0.5))
        SidebarPane(model: model, isSettingsShown: $isSettingsShown, close: close)
          .frame(width: Phone.drawer)
          .glassEffect(.regular.tint(Palette.sidebar.opacity(0.82)), in: .rect(cornerRadius: 34))
          .padding(.horizontal, Scale.sp8)
          .padding(.vertical, Scale.sp4)
          .offset(x: model.isSidebarPopoverShown ? min(drag, 0) : min(0, (pull.x ?? 0) - DrawerPull.width))
          .transition(reduceMotion ? .opacity : .move(edge: .leading).combined(with: .opacity))
          .accessibilityAddTraits(.isModal)
          .accessibilityAction(.escape) { close() }
      }
    }
    // Only across, so the menu still scrolls, and a row under the finger is not also pressed.
    .gesture(
      SidewaysPan(changed: { drag = $0 }) { _, heading in
        if heading < -120 { close() }
        moving { drag = 0 }
      })
    .animation(.snappy(duration: 0.3), value: model.isSidebarPopoverShown)
  }

  func close() { model.isSidebarPopoverShown = false }
}

extension DrawerPull {
  /// The drawer with the gap either side of it.
  static let width = Phone.drawer + Scale.sp8 * 2

  /// The menu comes the rest of the way in, or goes back. `heading` is where the finger's speed
  /// would have carried it.
  func letGo(_ moved: CGFloat, heading: CGFloat, in model: AppModel) {
    if heading > Self.width / 2 {
      moving(.snappy(duration: 0.3)) {
        model.isSidebarPopoverShown = true
        x = nil
      }
    } else {
      withAnimation(UIAccessibility.isReduceMotionEnabled ? nil : .snappy(duration: 0.25)) { x = 0 } completion: { if self.x == 0 { self.x = nil } }
    }
  }
}

struct SidebarPane: View {
  @Bindable var model: AppModel
  @Binding var isSettingsShown: Bool
  let close: () -> Void
  @SharedReader(.sessions) var list
  @SharedReader(.machines) var machines
  @SharedReader(.repositories) var repositories
  @SharedReader(.organizations) var organizations
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews
  @AppStorage("sidebar.orchestrators") private var orchestratorsOpen = true
  @AppStorage("sidebar.favorites") private var favoritesOpen = true
  @AppStorage("sidebar.organizations") private var organizationsOpen = true
  @AppStorage("sidebar.daemons") private var daemonsOpen = true
  @AppStorage("sidebar.repositories") private var repositoriesOpen = true

  var names: [String: String] { model.facetNames(repositories: repositories, machines: machines, organizations: organizations) }
  var isAllOn: Bool { model.view == .all && model.quick.isEmpty && model.savedViewID == nil && !model.isTrashShown }

  var body: some View {
    VStack(spacing: 0) {
      HStack(spacing: Scale.sp10) {
        BrandMark().frame(width: Scale.sp28, height: Scale.sp28).clipShape(RoundedRectangle(cornerRadius: Scale.rSm, style: .continuous))
        Text("Bossanova").font(Face.heading).foregroundStyle(Palette.title)
        Spacer()
      }
      .padding(.horizontal, Scale.sp20)
      .padding(.top, Scale.sp20)
      .padding(.bottom, Scale.sp10)
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp2) {
          row("Sessions", icon: .sessions, count: SessionGrouping.needsYouCount(list.sessions.filter { !model.leaving.contains($0.id) }), isOn: isAllOn) { select(.view(.all)) }
          row("Trash", icon: .trash, isOn: model.isTrashShown) { select(.trash) }
          let orchestrators = OrchestratorRow.list(list.sessions)
          if !orchestrators.isEmpty {
            section("Orchestrators", $orchestratorsOpen) {
              ForEach(orchestrators) { o in
                row(o.session.displayTitle, count: o.askCount, isBusy: o.askCount == 0 && o.isWorking, isOn: false) {
                  close()
                  model.openCoordinator(of: o.session)
                }
              }
            }
          }
          if !favorites.isEmpty {
            section("Favorites", $favoritesOpen) {
              ForEach(favorites.sortedByName(favoriteName), id: \.self) { t in
                let item = SavedView.id(fromTarget: t).map(SidebarItem.saved) ?? .favorite(t)
                row(favoriteName(t), isOn: model.sidebarSelection == item) { select(item) }
                  .contextMenu {
                    Button("Remove from Favorites", role: .destructive) {
                      model.run { try await $0.removeFavorite(t) }
                      Task { try? await $favorites.load() }
                    }
                  }
              }
            }
          }
          if model.capabilities.contains(.organizations), organizations.count > 1 {
            quick("Organizations", .organization, $organizationsOpen, organizations.map { ($0.id, $0.name) }, model.quick.organization)
          }
          quick("Computers", .machine, $daemonsOpen, machines.map { ($0.id, $0.hostname) }, model.quick.machine)
          quick("Repositories", .repository, $repositoriesOpen, repositories.map { ($0.id, $0.displayName) }, model.quick.repository)
        }
        .padding(.horizontal, Scale.sp10)
        .padding(.bottom, Scale.sp16)
      }
      .scrollIndicators(.never)
      row("Settings", icon: .gear, isOn: false) {
        close()
        isSettingsShown = true
      }
      .padding(.horizontal, Scale.sp10)
      .padding(.bottom, Scale.sp12)
    }
  }

  func select(_ item: SidebarItem) {
    close()
    if case .saved(let id) = item, let v = savedViews.first(where: { $0.id == id }) { return model.open(v) }
    model.sidebarSelection = item
  }

  func favoriteName(_ target: String) -> String {
    if let v = BuiltinView(target: target) { return v.label }
    if let id = SavedView.id(fromTarget: target) { return savedViews.first { $0.id == id }?.name ?? "Saved view" }
    return QuickSelection(target: target).map { model.quickName($0, names: names) } ?? "Saved view"
  }

  /// Quick filters that combine; a second tap clears one. A row stays while it is picked or would
  /// show something.
  @ViewBuilder
  func quick(_ title: String, _ key: AppModel.QuickKey, _ isOpen: Binding<Bool>, _ values: [(String, String)], _ current: String?) -> some View {
    let rows = values.map { (id: $0.0, name: $0.1, count: model.quickCount(key, $0.0, sessions: list.sessions)) }
      .filter { $0.count > 0 || current == $0.id }
    if !rows.isEmpty {
      section(title, isOpen) {
        ForEach(rows, id: \.id) { r in
          row(r.name, count: r.count, isOn: current == r.id) { model.toggleQuick(key, r.id, sessions: list.sessions) }
        }
      }
    }
  }

  @ViewBuilder
  func section<Rows: View>(_ title: String, _ isOpen: Binding<Bool>, @ViewBuilder rows: () -> Rows) -> some View {
    Button { moving { isOpen.wrappedValue.toggle() } } label: {
      HStack(spacing: Scale.sp4) {
        Text(title)
        Image(web: .caret, size: Scale.iconLg).rotationEffect(.degrees(isOpen.wrappedValue ? 0 : -90))
        Spacer(minLength: 0)
      }
      .font(Face.miniMedium)
      .foregroundStyle(Palette.sidebarSecondary)
      .padding(.horizontal, Scale.sp12)
      .frame(minHeight: 36)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .padding(.top, Scale.sp12)
    .accessibilityAddTraits(.isHeader)
    .accessibilityValue(isOpen.wrappedValue ? "Expanded" : "Collapsed")
    if isOpen.wrappedValue { rows() }
  }

  func row(
    _ title: String, icon: WebIconName? = nil, count: Int = 0, isBusy: Bool = false, isOn: Bool, _ action: @escaping () -> Void
  ) -> some View {
    Button(action: action) {
      HStack(spacing: Scale.sp10) {
        if let icon { Image(web: icon, size: Scale.fs18).foregroundStyle(isOn ? Palette.title : Palette.sidebarSecondary) }
        Text(title).font(Face.bodyMedium).foregroundStyle(isOn ? Palette.title : Palette.sidebarText).lineLimit(1)
        Spacer(minLength: Scale.sp4)
        if isBusy { Spinner() }
        if count > 0 { Text("\(count)").font(Face.mini).monospacedDigit().foregroundStyle(Palette.sidebarSecondary).contentTransition(.numericText()) }
      }
      .padding(.horizontal, Scale.sp12)
      .frame(minHeight: Phone.target)
      .background(RoundedRectangle(cornerRadius: 22, style: .continuous).fill(isOn ? Palette.selection : .clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(RowPress(radius: 22))
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }
}
