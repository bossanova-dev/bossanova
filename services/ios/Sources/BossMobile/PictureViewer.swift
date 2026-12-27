import BossApp
import BossCore
import ImageIO
import SwiftUI

/// Pictures full screen, one at a time: a swipe goes to the next, a pinch or a double tap zooms, and
/// pulling down closes it. It grows out of the thumbnail tapped and shrinks back into it, which is
/// what gives it the system's own pull to close.
struct PictureViewer: View {
  struct Picture: Identifiable, Equatable {
    let id: String
    let url: URL
    let name: String
  }

  let pictures: [Picture]
  @State var shown: String
  @State private var hasBars = true
  @Environment(\.dismiss) private var dismiss

  var current: Picture? { pictures.first { $0.id == shown } }

  var body: some View {
    TabView(selection: $shown) {
      ForEach(pictures) { p in
        ZoomablePicture(url: p.url) { withAnimation(.snappy(duration: 0.2)) { hasBars.toggle() } }
          .ignoresSafeArea()
          .accessibilityLabel(p.name)
          .accessibilityAddTraits(.isImage)
          .tag(p.id)
      }
    }
    .tabViewStyle(.page(indexDisplayMode: pictures.count > 1 && hasBars ? .always : .never))
    .ignoresSafeArea()
    .background(Palette.content.ignoresSafeArea())
    .overlay(alignment: .top) { if hasBars { bar.transition(.opacity) } }
    .statusBarHidden(!hasBars)
    .environment(\.colorScheme, .dark)
    .accessibilityAction(.escape) { dismiss() }
  }

  var bar: some View {
    HStack(spacing: Scale.sp8) {
      GlassIconButton(icon: .x, label: "Close") { dismiss() }
      Spacer()
      if let current {
        ShareLink(item: current.url) {
          Image(systemName: "square.and.arrow.up").font(.system(size: Scale.fs18)).foregroundStyle(Palette.title)
            .frame(width: Phone.target, height: Phone.target).contentShape(Circle())
        }
        .glassEffect(.regular.interactive(), in: .circle)
        .accessibilityLabel("Share")
      }
    }
    .padding(.horizontal, Scale.sp10)
    .padding(.vertical, Scale.sp8)
  }
}

/// One picture in a scroll view that zooms. At its own size there is nothing to scroll, so a pull
/// down goes to whatever presented it.
private struct ZoomablePicture: UIViewRepresentable {
  let url: URL
  let tapped: () -> Void

  func makeUIView(context: Context) -> ZoomView {
    let view = ZoomView()
    view.tapped = tapped
    let url = url
    Task {
      guard let image = await Self.read(url) else { return }
      view.show(image)
    }
    return view
  }

  func updateUIView(_ view: ZoomView, context: Context) { view.tapped = tapped }

  /// Large enough to zoom into, and never the whole of a very large photo.
  @concurrent private static func read(_ url: URL) async -> UIImage? {
    guard let source = CGImageSourceCreateWithURL(url as CFURL, nil) else { return nil }
    let options: [CFString: Any] = [
      kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
      kCGImageSourceShouldCacheImmediately: true, kCGImageSourceThumbnailMaxPixelSize: 4096,
    ]
    return CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary).map { UIImage(cgImage: $0) }
  }
}

private final class ZoomView: UIScrollView, UIScrollViewDelegate {
  var tapped: () -> Void = {}
  private let picture = UIImageView()
  private var laidOut = CGSize.zero

  init() {
    super.init(frame: .zero)
    delegate = self
    maximumZoomScale = 5
    showsVerticalScrollIndicator = false
    showsHorizontalScrollIndicator = false
    contentInsetAdjustmentBehavior = .never
    alwaysBounceVertical = false
    alwaysBounceHorizontal = false
    picture.contentMode = .scaleAspectFit
    addSubview(picture)
    let twice = UITapGestureRecognizer(target: self, action: #selector(zoomThere))
    twice.numberOfTapsRequired = 2
    let once = UITapGestureRecognizer(target: self, action: #selector(tap))
    once.require(toFail: twice)
    addGestureRecognizer(twice)
    addGestureRecognizer(once)
    // Nothing to pan until it is zoomed, so the pull down is not swallowed.
    panGestureRecognizer.isEnabled = false
  }

  @available(*, unavailable) required init?(coder: NSCoder) { fatalError("made in code") }

  func show(_ image: UIImage) {
    picture.image = image
    laidOut = .zero
    setNeedsLayout()
  }

  override func layoutSubviews() {
    super.layoutSubviews()
    if bounds.size != laidOut, let size = picture.image?.size, size.width > 0, size.height > 0 {
      laidOut = bounds.size
      zoomScale = 1
      let scale = min(bounds.width / size.width, bounds.height / size.height)
      picture.frame = CGRect(origin: .zero, size: CGSize(width: size.width * scale, height: size.height * scale))
      contentSize = picture.frame.size
    }
    // Centred while it is smaller than the screen.
    contentInset = UIEdgeInsets(
      top: max((bounds.height - picture.frame.height) / 2, 0), left: max((bounds.width - picture.frame.width) / 2, 0), bottom: 0, right: 0)
  }

  func viewForZooming(in _: UIScrollView) -> UIView? { picture }

  func scrollViewDidZoom(_: UIScrollView) {
    panGestureRecognizer.isEnabled = zoomScale > 1.01
    setNeedsLayout()
  }

  @objc private func tap() { tapped() }

  @objc private func zoomThere(_ g: UITapGestureRecognizer) {
    if zoomScale > 1.01 { return setZoomScale(1, animated: true) }
    let at = g.location(in: picture)
    let size = CGSize(width: bounds.width / 2.5, height: bounds.height / 2.5)
    zoom(to: CGRect(x: at.x - size.width / 2, y: at.y - size.height / 2, width: size.width, height: size.height), animated: true)
  }
}
