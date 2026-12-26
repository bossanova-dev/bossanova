import BossCore
import BossProto
import Foundation

// The web's saved display (services/web/src/features/sessions/lib/displayStore.ts). Both messages
// that hold it are stored whole, so a change here reads what is stored and sets only its own
// fields. That keeps the other fields, and a value a newer app wrote that this one has no name
// for, exactly as they were.

extension ListGrouping {
  /// Nil for unspecified and for a value this app does not know.
  init?(wire: Bossanova_V1_ViewGrouping) {
    switch wire {
    case .status: self = .status
    case .needs: self = .needs
    case .repository: self = .repository
    case .parent: self = .parent
    case .machine: self = .machine
    case .none: self = .ungrouped
    case .unspecified, .UNRECOGNIZED: return nil
    }
  }

  var wire: Bossanova_V1_ViewGrouping {
    switch self {
    case .status: .status
    case .needs: .needs
    case .repository: .repository
    case .parent: .parent
    case .machine: .machine
    case .ungrouped: Bossanova_V1_ViewGrouping.none
    }
  }
}

extension SubSessions {
  init?(wire: Bossanova_V1_ViewSubSessions) {
    switch wire {
    case .nested: self = .nested
    case .flat: self = .flat
    case .hidden: self = .hidden
    case .unspecified, .UNRECOGNIZED: return nil
    }
  }

  var wire: Bossanova_V1_ViewSubSessions {
    switch self {
    case .nested: .nested
    case .flat: .flat
    case .hidden: .hidden
    }
  }
}

extension ViewDisplayOptions {
  init(_ wire: Bossanova_V1_ViewDisplay) {
    self.init(grouping: ListGrouping(wire: wire.grouping), subSessions: SubSessions(wire: wire.subSessions))
  }
}

extension Bossanova_V1_ViewDisplay {
  /// Sets what `change` holds; a part neither it nor this holds takes `fallback`'s, so a saved
  /// view keeps both, as on the web.
  func applying(_ change: ViewDisplayOptions, fallback: ViewDisplayOptions) -> Self {
    var out = self
    if let g = change.grouping ?? (out.grouping == .unspecified ? fallback.grouping : nil) { out.grouping = g.wire }
    if let s = change.subSessions ?? (out.subSessions == .unspecified ? fallback.subSessions : nil) { out.subSessions = s.wire }
    return out
  }
}

extension Bossanova_V1_SessionsDisplay {
  /// Sets `grouping` and `subSessions` where given. The server refuses a display with no grouping
  /// or ordering, so one that was never stored takes the web's defaults.
  func applying(grouping: ListGrouping?, subSessions: SubSessions?, hadStored: Bool) -> Self {
    var out = self
    if !hadStored { out.properties = RowProperty.defaults.map(\.rawValue) }
    if out.grouping == .unspecified { out.grouping = .status }
    if out.ordering == .unspecified { out.ordering = .quickestCall }
    if let grouping { out.grouping = grouping.wire }
    if let subSessions { out.subSessions = subSessions.wire }
    return out
  }
}
