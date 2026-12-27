import BossApp
import BossCore
import SwiftUI
import UniformTypeIdentifiers

/// Draws on a picture: lines with a finger, numbered pins, and a note for each. It is dark whatever
/// the theme, so the picture is the brightest thing on it.
struct MarkupScreen: View {
  let marked: MarkedPicture
  let done: (MarkedPicture) -> Void
  @Environment(\.dismiss) private var dismiss
  @State private var picture: UIImage?
  @State private var markup: Markup
  @State private var isPinning = false
  /// Counts the pins as they land, each of them felt.
  @State private var pins = 0
  @State private var stroke: [Markup.Spot] = []
  /// The mark whose note is in the field, counting from 1.
  @State private var noting = 0
  @State private var note = ""
  @State private var isAskingToDiscard = false
  @FocusState private var isWriting: Bool

  init(marked: MarkedPicture, done: @escaping (MarkedPicture) -> Void) {
    self.marked = marked
    self.done = done
    _markup = State(initialValue: marked.markup)
  }

  var body: some View {
    VStack(spacing: Scale.sp16) {
      bar
      Spacer(minLength: 0)
      if let picture { canvas(picture) }
      if picture != nil { tools }
      Spacer(minLength: 0)
      // Always there, so the picture stays put as the first mark is drawn.
      noteField.opacity(noting > 0 ? 1 : 0).disabled(noting == 0).accessibilityHidden(noting == 0).overlay {
        if noting == 0 {
          Text("Draw on the picture, or drop a numbered pin").font(Face.small).foregroundStyle(Palette.secondary)
        }
      }
    }
    .padding(.horizontal, Scale.sp10)
    .padding(.vertical, Scale.sp8)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background {
      // Around the picture, where a finger does not draw, a pull down closes it.
      Palette.content.ignoresSafeArea().contentShape(Rectangle())
        .gesture(DragGesture(minimumDistance: 20).onEnded { if $0.translation.height > 80, $0.translation.height > abs($0.translation.width) { close() } })
    }
    .environment(\.colorScheme, .dark)
    .preferredColorScheme(.dark)
    .task {
      picture = MarkupDrawing.picture(marked.picture.data)
      note(on: markup.marks.count)
    }
    .alert("Discard these marks?", isPresented: $isAskingToDiscard) {
      Button("Discard", role: .destructive) { dismiss() }
      Button("Keep marking", role: .cancel) {}
    }
    .interactiveDismissDisabled()
    .sensoryFeedback(.impact(weight: .light), trigger: pins)
  }

  func close() { if markup == marked.markup { dismiss() } else { isAskingToDiscard = true } }

  var bar: some View {
    HStack {
      GlassIconButton(icon: .x, label: "Close", action: close)
      Spacer()
      Button("Add") { add() }.buttonStyle(.pillPrimary).disabled(markup.isEmpty || picture == nil)
    }
    .overlay { Text("Mark up").font(Face.body.weight(.semibold)).foregroundStyle(Palette.title).accessibilityAddTraits(.isHeader) }
  }

  func canvas(_ picture: UIImage) -> some View {
    Image(uiImage: picture).resizable().aspectRatio(contentMode: .fit)
      .overlay {
        GeometryReader { geo in
          let size = geo.size
          let shown = stroke.isEmpty ? markup : adding(stroke)
          Canvas { context, size in
            for line in shown.marks.flatMap(\.strokes) {
              context.stroke(MarkupDrawing.path(line, in: size), with: .color(Token.red), style: MarkupDrawing.style(size))
            }
          }
          ForEach(Array(shown.marks.enumerated()), id: \.offset) { i, mark in
            let r = MarkupDrawing.badge(size)
            MarkNumber(number: i + 1, size: r * 2).position(MarkupDrawing.place(mark.badge, in: size))
          }
          Color.clear.contentShape(Rectangle()).gesture(
            DragGesture(minimumDistance: 0).onChanged { v in if !isPinning { stroke.append(spot(v.location, size)) } }
              .onEnded { v in ended(v, size) })
        }
      }
      .clipShape(.rect(cornerRadius: Scale.rXl))
      .accessibilityLabel(marked.picture.caption.isEmpty ? "The picture" : marked.picture.caption)
      .accessibilityValue(markup.isEmpty ? "No marks" : "\(markup.marks.count) marks")
  }

  var tools: some View {
    HStack(spacing: Scale.sp10) {
      GlassIconButton(icon: .pencil, label: "Draw", isOn: !isPinning) { isPinning = false }
      GlassIconButton(icon: .numbered, label: "Drop a pin", isOn: isPinning) { isPinning = true }
      GlassIconButton(icon: .undo, label: "Undo") {
        markup.undo()
        note(on: markup.marks.count)
      }
      .disabled(markup.isEmpty)
    }
  }

  var noteField: some View {
    HStack(spacing: Scale.sp8) {
      MarkNumber(number: noting, size: 24)
      TextField("Note \(noting)", text: $note, prompt: Text("What should change here?").foregroundStyle(Palette.secondary), axis: .vertical)
        .font(.body)
        .foregroundStyle(Palette.title)
        .lineLimit(1...4)
        .focused($isWriting)
        .onChange(of: note) { markup.setNote(noting, note) }
      if isWriting {
        Button { isWriting = false } label: {
          Image(web: .check, size: Scale.fs18).foregroundStyle(Token.onAccent).frame(width: 36, height: 36).background(Circle().fill(Token.accent))
            .frame(width: Phone.target, height: Phone.target).contentShape(Circle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Done with this note")
      }
    }
    .padding(.leading, Scale.sp12)
    .padding(.trailing, Scale.sp4)
    .frame(minHeight: Phone.target + Scale.sp8)
    .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 26))
  }

  func spot(_ at: CGPoint, _ size: CGSize) -> Markup.Spot { Markup.Spot(x: at.x / max(size.width, 1), y: at.y / max(size.height, 1)) }

  func adding(_ stroke: [Markup.Spot]) -> Markup {
    var m = markup
    m.draw(stroke)
    return m
  }

  func ended(_ v: DragGesture.Value, _ size: CGSize) {
    let line = stroke
    stroke = []
    if hypot(v.translation.width, v.translation.height) < 6 {
      // A tap on a number opens its note, whichever tool is in hand.
      if let i = markup.marks.firstIndex(where: { mark in
        let at = MarkupDrawing.place(mark.badge, in: size)
        return hypot(at.x - v.location.x, at.y - v.location.y) < Phone.target / 2
      }) {
        note(on: i + 1)
        isWriting = true
        return
      }
      guard isPinning else { return }
    }
    if isPinning {
      markup.drop(at: spot(v.location, size))
      pins += 1
    } else {
      markup.draw(line)
    }
    note(on: markup.marks.count)
    // Drawing can take several lines, so only a pin brings up the keyboard.
    if isPinning { isWriting = true }
  }

  func note(on number: Int) {
    noting = number
    note = number > 0 ? markup.marks[number - 1].note : ""
    if number == 0 { isWriting = false }
  }

  func add() {
    guard let picture, let file = MarkupDrawing.write(picture, markup) else { return }
    done(MarkedPicture(id: marked.id, picture: marked.picture, markup: markup, file: file))
    dismiss()
  }
}

/// A mark's number as the picture has it.
struct MarkNumber: View {
  let number: Int
  var size: CGFloat = 20

  var body: some View {
    Text("\(number)").font(.system(size: size * 0.55, weight: .bold)).foregroundStyle(Token.onAccent).monospacedDigit()
      // White, which is what reads on the red in either theme.
      .environment(\.colorScheme, .light)
      .frame(width: size, height: size)
      .background(Circle().fill(Token.red))
      .accessibilityLabel("Mark \(number)")
  }
}

/// How marks look, the same on the screen and in the picture that is sent.
@MainActor
enum MarkupDrawing {
  static let maxSide: CGFloat = 2400

  static func style(_ size: CGSize) -> StrokeStyle { StrokeStyle(lineWidth: max(size.width, size.height) * 0.009, lineCap: .round, lineJoin: .round) }

  static func badge(_ size: CGSize) -> CGFloat { max(size.width, size.height) * 0.03 }

  /// Where a number is drawn, wholly inside the picture.
  static func place(_ spot: Markup.Spot, in size: CGSize) -> CGPoint {
    let r = badge(size)
    return CGPoint(x: min(max(spot.x * size.width, r), size.width - r), y: min(max(spot.y * size.height, r), size.height - r))
  }

  /// The line through a finger's points, rounded at each.
  static func path(_ spots: [Markup.Spot], in size: CGSize) -> Path {
    let at = spots.map { CGPoint(x: $0.x * size.width, y: $0.y * size.height) }
    return Path { p in
      guard let first = at.first, let last = at.last else { return }
      p.move(to: first)
      for (a, b) in zip(at, at.dropFirst()) { p.addQuadCurve(to: CGPoint(x: (a.x + b.x) / 2, y: (a.y + b.y) / 2), control: a) }
      p.addLine(to: last)
    }
  }

  /// The picture upright and no larger than an agent needs.
  static func picture(_ data: Data) -> UIImage? {
    guard let image = UIImage(data: data) else { return nil }
    let size = CGSize(width: image.size.width * image.scale, height: image.size.height * image.scale)
    let side = max(size.width, size.height)
    guard side > maxSide else { return image }
    return image.preparingThumbnail(of: CGSize(width: size.width * maxSide / side, height: size.height * maxSide / side))
  }

  /// The picture with the marks drawn in, as a file of its own.
  static func write(_ picture: UIImage, _ markup: Markup) -> URL? {
    let size = CGSize(width: picture.size.width * picture.scale, height: picture.size.height * picture.scale)
    let format = UIGraphicsImageRendererFormat()
    format.scale = 1
    format.opaque = true
    let ink = UIColor(Token.red).resolvedColor(with: UITraitCollection(userInterfaceStyle: .dark))
    let onInk = UIColor(Token.onAccent).resolvedColor(with: UITraitCollection(userInterfaceStyle: .light))
    let png = UIGraphicsImageRenderer(size: size, format: format).pngData { context in
      picture.draw(in: CGRect(origin: .zero, size: size))
      let c = context.cgContext
      let style = style(size)
      c.setStrokeColor(ink.cgColor)
      c.setLineWidth(style.lineWidth)
      c.setLineCap(style.lineCap)
      c.setLineJoin(style.lineJoin)
      for line in markup.marks.flatMap(\.strokes) {
        c.addPath(path(line, in: size).cgPath)
        c.strokePath()
      }
      let r = badge(size)
      for (i, mark) in markup.marks.enumerated() {
        let at = place(mark.badge, in: size)
        c.setFillColor(ink.cgColor)
        c.fillEllipse(in: CGRect(x: at.x - r, y: at.y - r, width: r * 2, height: r * 2))
        let words = NSAttributedString(
          string: "\(i + 1)", attributes: [.font: UIFont.systemFont(ofSize: r * 1.1, weight: .bold), .foregroundColor: onInk])
        let box = words.size()
        words.draw(at: CGPoint(x: at.x - box.width / 2, y: at.y - box.height / 2))
      }
    }
    let folder = FileManager.default.temporaryDirectory.appendingPathComponent("attachments/\(UUID().uuidString)", isDirectory: true)
    let file = folder.appendingPathComponent("markup-\(ProofReply.nonce().prefix(4)).png")
    do {
      try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
      try png.write(to: file)
      return file
    } catch { return nil }
  }

  static func isPicture(_ url: URL) -> Bool { UTType(filenameExtension: url.pathExtension)?.conforms(to: .image) == true }
}

/// A marked picture waiting to go with the next Send: the picture, its notes, and a way to change it.
struct MarkedPictureCard: View {
  let marked: MarkedPicture
  let edit: () -> Void
  let remove: () -> Void
  @State private var thumbnail: UIImage?

  var body: some View {
    HStack(alignment: .top, spacing: Scale.sp12) {
      Button(action: edit) {
        Group {
          if let thumbnail { Image(uiImage: thumbnail).resizable().aspectRatio(contentMode: .fit) } else { Token.chipFill }
        }
        .frame(width: 110)
        .frame(minHeight: 60, maxHeight: 150)
        .clipShape(.rect(cornerRadius: Scale.rMd))
      }
      .buttonStyle(.plain)
      .accessibilityLabel("The marked picture")
      VStack(alignment: .leading, spacing: Scale.sp6) {
        ForEach(marked.markup.notes, id: \.number) { n in
          HStack(alignment: .firstTextBaseline, spacing: Scale.sp6) {
            MarkNumber(number: n.number)
            Text(verbatim: n.text).font(Face.small).foregroundStyle(Palette.title).lineLimit(4)
          }
        }
        if marked.markup.notes.isEmpty { Text("No notes").font(Face.small).foregroundStyle(Palette.secondary) }
        HStack(spacing: Scale.sp18) {
          Button("Edit", action: edit)
          Button("Remove", action: remove)
        }
        .buttonStyle(.plain)
        .font(Face.smallMedium.weight(.semibold))
        .foregroundStyle(Token.link)
        .frame(minHeight: Phone.target)
      }
      .frame(maxWidth: .infinity, alignment: .leading)
    }
    .padding(Scale.sp12)
    .card()
    .task(id: marked.file) { thumbnail = await UIImage(contentsOfFile: marked.file.path)?.byPreparingThumbnail(ofSize: CGSize(width: 440, height: 600)) }
  }
}
