import Foundation

/// Marks drawn on a picture, each with a number and a note. Places are shares of the picture's
/// width and height, so they hold at any size.
public struct Markup: Sendable, Equatable {
  public struct Spot: Sendable, Equatable {
    public var x: Double
    public var y: Double

    public init(x: Double, y: Double) {
      self.x = min(max(x, 0), 1)
      self.y = min(max(y, 0), 1)
    }
  }

  public struct Mark: Sendable, Equatable {
    public var strokes: [[Spot]] = []
    public var pin: Spot?
    public var note = ""

    /// Where its number goes: on its pin, or at the top left of the first line drawn.
    public var badge: Spot {
      if let pin { return pin }
      let first = strokes.first ?? []
      return Spot(x: first.map(\.x).min() ?? 0, y: first.map(\.y).min() ?? 0)
    }
  }

  public private(set) var marks: [Mark] = []

  public init() {}

  public var isEmpty: Bool { marks.isEmpty }

  /// The last mark takes more until it has a note, so an arrow drawn in three lines is one mark.
  var isLastOpen: Bool { marks.last?.note.isEmpty == true }

  public mutating func draw(_ stroke: [Spot]) {
    guard !stroke.isEmpty else { return }
    if !isLastOpen { marks.append(Mark()) }
    marks[marks.count - 1].strokes.append(stroke)
  }

  /// A pin with no note yet moves, and one goes on a drawing with no note yet.
  public mutating func drop(at spot: Spot) {
    if !isLastOpen { marks.append(Mark()) }
    marks[marks.count - 1].pin = spot
  }

  /// Takes back the last line or pin, and the note of a mark that has nothing left.
  public mutating func undo() {
    guard var last = marks.popLast() else { return }
    if last.strokes.popLast() == nil { last.pin = nil }
    if last.pin != nil || !last.strokes.isEmpty { marks.append(last) }
  }

  /// Sets the note of the mark numbered `number`, counting from 1.
  public mutating func setNote(_ number: Int, _ text: String) {
    guard marks.indices.contains(number - 1) else { return }
    marks[number - 1].note = text.trimmingCharacters(in: .whitespacesAndNewlines)
  }

  /// The noted marks by number, as the picture shows them.
  public var notes: [(number: Int, text: String)] {
    marks.enumerated().filter { !$0.element.note.isEmpty }.map { ($0.offset + 1, $0.element.note) }
  }

  /// What the agent reads beside the picture sent as `file`.
  public func words(file: String) -> String {
    let notes = notes
    guard !notes.isEmpty else { return "Marked up in the attached \(file)." }
    return (["Marked up in the attached \(file). By number:"] + notes.map { "\($0.number). \($0.text)" }).joined(separator: "\n")
  }
}

/// A picture on the review page that the reader asked to mark up.
public struct ProofPicture: Sendable, Equatable {
  public var data: Data
  public var caption: String
  /// The heading it sits under.
  public var anchor: String

  public init(data: Data, caption: String = "", anchor: String = "") {
    self.data = data
    self.caption = caption
    self.anchor = anchor
  }

  /// As base64, about 24 MB of picture.
  static let maxEncoded = 32 << 20
}

/// A picture with the marks on it. Editing starts again from the picture as it was.
public struct MarkedPicture: Sendable, Equatable, Identifiable {
  public let id: UUID
  public let picture: ProofPicture
  public var markup: Markup
  /// The picture with the marks drawn in, which is what the agent gets.
  public var file: URL

  public init(id: UUID = UUID(), picture: ProofPicture, markup: Markup, file: URL) {
    self.id = id
    self.picture = picture
    self.markup = markup
    self.file = file
  }

  public var words: String { markup.words(file: file.lastPathComponent) }

  /// The picture as a quote from the page with its notes as the reply, so its caption, which the
  /// page wrote, stays inside the quote's tags.
  public var quote: ProofQuote {
    ProofQuote(
      id: id.uuidString, text: picture.caption.isEmpty ? "[Picture]" : "[Picture] \(picture.caption)",
      anchor: picture.anchor.isEmpty ? "Review page" : picture.anchor, reply: words)
  }
}
