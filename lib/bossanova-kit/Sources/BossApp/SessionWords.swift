import SwiftUI

/// Words that start with a session's name, which opens it.
public struct SessionWords: View {
  let name: String
  let rest: String
  let sessionID: String?
  let model: AppModel

  public init(_ name: String, _ rest: String, opens sessionID: String?, model: AppModel) {
    (self.name, self.rest, self.sessionID, self.model) = (name, rest, sessionID, model)
  }

  static let scheme = "bossanova-session"

  public var body: some View {
    var linked = AttributedString(name)
    if let sessionID, let url = URL(string: "\(Self.scheme):\(sessionID)") {
      linked.link = url
      linked.foregroundColor = Token.link
    }
    return Text(linked + AttributedString(rest))
      .fixedSize(horizontal: false, vertical: true)
      .environment(\.openURL, OpenURLAction { url in
        if url.scheme == Self.scheme, let sessionID { model.open(sessionID: sessionID) }
        return .handled
      })
  }
}
