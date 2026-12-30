import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Takes the files dropped on what it lies over. SwiftUI's `dropDestination` loses to a text field
/// that holds the keyboard: AppKit gives the drag to the field's editor, which types the file's
/// path. This view is in front of the editor for drags and nowhere for the mouse, and dragged words
/// still reach the text.
struct FileDrop: NSViewRepresentable {
  @Binding var isTargeted: Bool
  let take: ([URL]) -> Void

  func makeNSView(context: Context) -> FileDropView { FileDropView() }

  func updateNSView(_ view: FileDropView, context: Context) {
    view.target = { isTargeted = $0 }
    view.take = take
  }
}

final class FileDropView: NSView {
  var target: (Bool) -> Void = { _ in }
  var take: ([URL]) -> Void = { _ in }

  override init(frame: NSRect) {
    super.init(frame: frame)
    registerForDraggedTypes([.fileURL, .png, .tiff] + NSFilePromiseReceiver.readableDraggedTypes.map { NSPasteboard.PasteboardType($0) })
  }

  @available(*, unavailable) required init?(coder: NSCoder) { nil }

  override func hitTest(_ point: NSPoint) -> NSView? { nil }

  override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation {
    target(true)
    return .copy
  }

  override func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation { .copy }
  override func draggingExited(_ sender: NSDraggingInfo?) { target(false) }
  override func draggingEnded(_ sender: NSDraggingInfo) { target(false) }

  override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
    let dragged = sender.draggingPasteboard
    if let urls = dragged.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
      take(urls.map(Self.lasting))
      return true
    }
    if let promises = dragged.readObjects(forClasses: [NSFilePromiseReceiver.self]) as? [NSFilePromiseReceiver], !promises.isEmpty,
      let folder = Self.newFolder()
    {
      let take = take
      for promise in promises {
        promise.receivePromisedFiles(atDestination: folder, operationQueue: .main) { url, error in
          if error == nil { MainActor.assumeIsolated { take([url]) } }
        }
      }
      return true
    }
    guard let picture = Self.png(dragged), let file = Self.newFolder()?.appendingPathComponent("Image.png"),
      (try? picture.write(to: file)) != nil
    else { return false }
    take([file])
    return true
  }

  private static func png(_ dragged: NSPasteboard) -> Data? {
    dragged.data(forType: .png)
      ?? dragged.data(forType: .tiff).flatMap { NSBitmapImageRep(data: $0)?.representation(using: .png, properties: [:]) }
  }

  /// A file of its own for one that goes away after the drag, as a new screenshot's does.
  private static func lasting(_ url: URL) -> URL {
    guard url.path.contains("/TemporaryItems/"), let copy = newFolder()?.appendingPathComponent(url.lastPathComponent),
      (try? FileManager.default.copyItem(at: url, to: copy)) != nil
    else { return url }
    return copy
  }

  private static func newFolder() -> URL? {
    let folder = FileManager.default.temporaryDirectory.appendingPathComponent("dropped-\(UUID().uuidString)")
    return (try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)) == nil ? nil : folder
  }
}
