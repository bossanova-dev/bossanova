import AppKit
import BossClient
import BossCore
import Sharing
import SwiftUI

/// The web's sidebar (services/web/src/app/frame/Sidebar.tsx): the Bossanova menu, Sessions with
/// its needs-you count and Trash, then Orchestrators, Favorites, Organizations, Daemons and Repositories as
/// sections that fold. The last three are quick filters on Sessions that combine; a second click
/// clears one. Sessions and Trash carry the web's icons; the sections' rows are names and counts.
public struct SidebarView: View {
  @Bindable var model: AppModel
  @SharedReader(.sessions) var list
  @SharedReader(.machines) var machines
  @SharedReader(.repositories) var repositories
  @SharedReader(.organizations) var organizations
  @SharedReader(.favorites) var favorites
  @SharedReader(.savedViews) var savedViews
  @AppStorage("sidebar.orchestrators") var orchestratorsOpen = true
  @AppStorage("sidebar.favorites") var favoritesOpen = true
  @AppStorage("sidebar.organizations") var organizationsOpen = true
  @AppStorage("sidebar.daemons") var daemonsOpen = true
  @AppStorage("sidebar.repositories") var repositoriesOpen = true

  public init(model: AppModel) {
    self.model = model
  }

  var names: [String: String] {
    model.facetNames(repositories: repositories, machines: machines, organizations: organizations)
  }

  var orchestrators: [OrchestratorRow] { OrchestratorRow.list(model.staying(list.sessions)) }

  /// Sessions is on while the list shows every session: no view, saved view or pick narrows it, and
  /// the open session is not one with a row of its own.
  var allOn: Bool {
    model.view == .all && model.quick.isEmpty && model.savedViewID == nil && !model.isTrashShown
      && !orchestrators.contains { $0.id == model.selectedSessionID }
  }

  public var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 0) {
        WorkspaceMenu(model: model)
          .frame(height: Scale.hBar)
          .padding(.bottom, Scale.sp8)
        SidebarRow(title: "Sessions", icon: .sessions, count: SessionGrouping.needsYouCount(model.staying(list.sessions)), isSelected: allOn) {
          select(.view(.all))
        }
        .help("Every session; the count is how many need you")
        SidebarRow(title: "Trash", icon: .trash, count: nil, isSelected: model.isTrashShown) { select(.trash) }
          .help("Archived sessions, to restore or delete for good")
        if !orchestrators.isEmpty {
          SidebarSection(title: "Orchestrators", isOpen: $orchestratorsOpen) {
            ForEach(orchestrators) { row in
              SidebarRow(
                title: row.session.displayTitle, isLoading: row.session.isNameLoading, count: row.askCount > 0 ? row.askCount : nil,
                isBusy: row.askCount == 0 && row.isWorking,
                isSelected: model.selectedSessionID == row.id && !model.isTrashShown
              ) {
                model.openCoordinator(of: row.session)
              }
              .help(row.session.isNameLoading ? "" : row.session.displayTitle)
              .accessibilityValue(row.askCount > 0 ? "Needs you" : row.isWorking ? "Working" : "")
            }
          }
        }
        if !favorites.isEmpty {
          SidebarSection(title: "Favorites", isOpen: $favoritesOpen) {
            ForEach(favorites.sortedByName(favoriteName), id: \.self) { target in
              let item = SavedView.id(fromTarget: target).map(SidebarItem.saved) ?? .favorite(target)
              SidebarRow(title: favoriteName(target), count: nil, isSelected: model.sidebarSelection == item) { select(item) }
                .contextMenu {
                  Button("Remove from Favorites") { model.run { try await $0.removeFavorite(target) } }
                }
            }
          }
        }
        if model.capabilities.contains(.organizations), organizations.count > 1 {
          quickSection("Organizations", .organization, isOpen: $organizationsOpen, values: organizations.map { ($0.id, $0.name) })
        }
        if !machines.isEmpty {
          quickSection("Computers", .machine, isOpen: $daemonsOpen, values: machines.map { ($0.id, $0.hostname) })
        }
        if !repositories.isEmpty {
          quickSection("Repositories", .repository, isOpen: $repositoriesOpen, values: repositories.map { ($0.id, $0.displayName) })
        }
      }
      .padding(.top, Scale.sp8)
      .padding(.horizontal, Scale.sp12)
      .padding(.bottom, Scale.sp10)
    }
    .scrollIndicators(.never)
    .safeAreaInset(edge: .bottom, spacing: 0) {
      VStack(spacing: 0) {
        ConnectGitHubRow(model: model, hasSessions: !list.sessions.isEmpty)
        UpdateReadyRow()
      }
    }
    .background(Palette.sidebar)
  }

  /// Selecting a saved view, or a favorite naming one, applies its filter.
  func select(_ item: SidebarItem?) {
    model.selectedSessionID = nil
    switch item {
    case .saved(let id):
      if let v = savedViews.first(where: { $0.id == id }) { model.open(v) }
    case .favorite(let t):
      if let id = SavedView.id(fromTarget: t), let v = savedViews.first(where: { $0.id == id }) {
        model.open(v)
      } else {
        model.sidebarSelection = item
      }
    default:
      model.sidebarSelection = item
    }
  }

  func favoriteName(_ target: String) -> String {
    if let v = BuiltinView(target: target) { return v.label }
    if let id = SavedView.id(fromTarget: target) { return savedViews.first { $0.id == id }?.name ?? "Saved view" }
    if let q = QuickSelection(target: target) { return model.quickName(q, names: names) }
    return "Saved view"
  }

  func current(_ key: AppModel.QuickKey) -> String? {
    switch key {
    case .organization: model.quick.organization
    case .machine: model.quick.machine
    case .repository: model.quick.repository
    }
  }

  /// A section of quick filters. A row stays while it is picked or would show something.
  @ViewBuilder
  func quickSection(_ title: String, _ key: AppModel.QuickKey, isOpen: Binding<Bool>, values: [(String, String)]) -> some View {
    let rows = values.map { ($0, model.quickCount(key, $0.0, sessions: list.sessions)) }
      .filter { $0.1 > 0 || current(key) == $0.0.0 }
    if !rows.isEmpty {
      SidebarSection(title: title, isOpen: isOpen) {
        ForEach(rows, id: \.0.0) { item, count in
          let (id, name) = item
          let picked = current(key) == id
          SidebarRow(title: name, count: count, isSelected: picked) {
            model.toggleQuick(key, id, sessions: list.sessions)
          }
          .help(picked ? "Remove this filter" : "Show only these sessions")
        }
      }
    }
  }
}

/// The menu under the Bossanova name, as the web's workspace menu: Settings, Keyboard shortcuts
/// and Log out, in the app's menu panel.
struct WorkspaceMenu: View {
  let model: AppModel
  @Environment(\.openSettings) var openSettings

  var body: some View {
    DropdownMenu(minWidth: 200) {
      Button("Settings…") { openSettings() }
      Button("Keyboard Shortcuts") { model.isShortcutsShown = true }
      if model.account?.isSignedIn == true {
        MenuSeparator()
        Button("Log Out") { model.account?.signOut() }
      }
    } label: {
      // The web's `.frame-ws-name`: the mark, the name in `--text-2` and an 8pt caret.
      HStack(spacing: Scale.sp6) {
        BrandMark().frame(width: Scale.iconXl, height: Scale.iconXl)
        Text("Bossanova").font(.system(size: Scale.fsSmall, weight: .medium)).foregroundStyle(Palette.body)
        Image(web: .down, size: Scale.icon2xs).foregroundStyle(Palette.body)
      }
      .padding(.leading, Scale.sp5)
      .padding(.trailing, 9)
      .frame(height: Scale.hCtl)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .fixedSize()
    .accessibilityLabel("Bossanova")
  }
}

/// Bossanova's mark, the web's logo path: a square with the "b" and its bowl cut out.
struct BrandMark: View {
  var body: some View {
    BrandShape().fill(Token.accent, style: FillStyle(eoFill: true))
  }
}

struct BrandShape: Shape {
  /// With the square, the logo; without it, the "b" alone, as the app icon draws it.
  var hasSquare = true

  func path(in rect: CGRect) -> Path {
    var p = Path()
    if hasSquare { p.addRect(CGRect(x: 0, y: 0, width: 800, height: 800)) }
    p.addLines([CGPoint(x: 209, y: 154), CGPoint(x: 336, y: 154), CGPoint(x: 336, y: 277), CGPoint(x: 590, y: 277), CGPoint(x: 590, y: 646), CGPoint(x: 209, y: 646)])
    p.closeSubpath()
    p.addRect(CGRect(x: 336, y: 400, width: 127, height: 123))
    let scale = min(rect.width, rect.height) / 800
    return p.applying(CGAffineTransform(scaleX: scale, y: scale).translatedBy(x: rect.minX / scale, y: rect.minY / scale))
  }
}

extension BrandMark {
  /// The logo's "b", its bowl cut out.
  static let letter = BrandShape(hasSquare: false)
}

/// A section title that folds its rows, as the web's: the title, then a caret.
struct SidebarSection<Rows: View>: View {
  let title: String
  @Binding var isOpen: Bool
  @ViewBuilder let rows: Rows
  @State var isHovered = false

  /// The web's `.frame-sec`: a 28pt heading 18pt below the rows above, then its caret.
  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Button {
        isOpen.toggle()
      } label: {
        HStack(spacing: Scale.sp2) {
          Text(title)
          Image(web: isOpen ? .caret : .caretR, size: Scale.iconLg)
        }
        .font(.system(size: Scale.fsMini, weight: .medium))
        .foregroundStyle(isHovered ? Palette.title : Palette.secondary)
        .padding(.leading, Scale.sp4)
        .frame(maxWidth: .infinity, alignment: .leading)
        .frame(height: Scale.hCtl)
        .background(RoundedRectangle(cornerRadius: Scale.rMd).fill(isHovered ? Token.hoverNav : Color.clear))
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .onHover { isHovered = $0 }
      .accessibilityAddTraits(.isHeader)
      .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
      .padding(.leading, Scale.sp5)
      .padding(.top, Scale.sp18)
      .padding(.bottom, Scale.sp3)
      if isOpen { rows }
    }
  }
}

/// One sidebar row (app/frame/Sidebar.css `.frame-nav`): a 28pt row in `--text-3`, its icon
/// first where it has one, its count at the trailing edge, on `--active` while it is the one picked.
struct SidebarRow: View {
  let title: String
  /// Its name is on its way, and a bar stands in for it.
  var isLoading = false
  var icon: WebIconName?
  let count: Int?
  /// Spins at the trailing edge while the row's session works.
  var isBusy = false
  let isSelected: Bool
  let action: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp6) {
        if let icon {
          Image(web: icon, size: Scale.iconMd).foregroundStyle(isSelected ? Palette.title : Palette.secondary)
        }
        if isLoading {
          LoadingName(seed: title)
        } else {
          Text(title)
            .font(.system(size: Scale.fsSmall, weight: .medium))
            .foregroundStyle(isSelected || isHovered ? Palette.title : Palette.secondary)
            .lineLimit(1)
        }
        Spacer(minLength: Scale.sp4)
        if isBusy {
          SpinningIcon(name: .spin, size: Scale.iconXs, color: Palette.secondary)
        }
        if let count, count > 0 {
          Text("\(count)")
            .font(.system(size: Scale.fsMicro))
            .monospacedDigit()
            .foregroundStyle(Palette.secondary)
        }
      }
      .padding(.leading, Scale.sp8)
      .padding(.trailing, count == nil ? Scale.sp8 : Scale.sp7)
      .frame(height: Scale.hCtl)
      .background(
        RoundedRectangle(cornerRadius: Scale.rControl)
          .fill(isSelected ? Palette.selection : isHovered ? Token.hoverNav : Color.clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .padding(.bottom, Scale.sp1)
    .accessibilityAddTraits(isSelected ? .isSelected : [])
  }
}

extension EnvironmentValues {
  /// True when the window draws its columns opaque, without the system's glass.
  @Entry public var opaqueColumns = false
  /// Draws as Increase Contrast does. The screenshot driver sets it, since offscreen windows do
  /// not see the system setting SwiftUI's colorSchemeContrast follows.
  @Entry public var drawsIncreasedContrast = false
}
