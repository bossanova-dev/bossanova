import AppKit
import SwiftUI

/// A column the operator can resize, as the web's ColumnRange
/// (services/web/src/features/sessions/lib/chatListWidth.ts): its bounds and its width until they
/// move it.
struct ColumnRange: Sendable {
  let min: Double
  let max: Double
  let initial: Double

  func clamp(_ width: Double) -> Double { Swift.min(max, Swift.max(min, width)).rounded() }

  /// The web's chat list: 200 to 480, 280 until moved.
  static let chatList = ColumnRange(min: 200, max: 480, initial: 280)
  /// The web's review page replies pane: 300 to 640, 350 until moved.
  static let proofReplies = ColumnRange(min: 300, max: 640, initial: 350)
  /// The details panel: the web's 375, here also resizable.
  static let details = ColumnRange(min: 280, max: 560, initial: 375)
}

/// The line between two columns, which drags to resize the one on `column`'s side and resets it
/// on a double-click, as the web's ResizeHandle.
struct ResizeHandle: View {
  @Binding var width: Double
  let range: ColumnRange
  /// Which side of the line the resized column sits on.
  let column: HorizontalEdge
  let label: String
  /// False where the web draws no line between the columns, as beside its Details panel.
  var showsLine = true
  @State var start: Double?

  var body: some View {
    Rectangle()
      .fill(showsLine ? Palette.hairline : .clear)
      .frame(width: 1)
      .overlay {
        Color.clear
          .frame(width: 9)
          .contentShape(Rectangle())
          .onHover { inside in
            if inside { NSCursor.resizeLeftRight.push() } else { NSCursor.pop() }
          }
          .gesture(
            DragGesture(minimumDistance: 1, coordinateSpace: .global)
              .onChanged { drag in
                let from = start ?? width
                start = from
                let delta = column == .leading ? drag.translation.width : -drag.translation.width
                width = range.clamp(from + delta)
              }
              .onEnded { _ in start = nil }
          )
          .onTapGesture(count: 2) { width = range.initial }
          .help("Drag to resize; double-click to reset")
          .accessibilityElement()
          .accessibilityLabel(label)
          .accessibilityValue("\(Int(width)) points")
          .accessibilityAdjustableAction { direction in
            switch direction {
            case .increment: width = range.clamp(width + 20)
            case .decrement: width = range.clamp(width - 20)
            @unknown default: break
            }
          }
      }
  }
}
