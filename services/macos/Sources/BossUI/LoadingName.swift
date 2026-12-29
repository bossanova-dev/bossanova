import BossApp
import BossCore
import SwiftUI

/// A soft bar where a name will be (the web's SealedText), while the key to it is on its way to a
/// Mac that has just signed in. Tinted from the text's colour, so it shows on every ground.
struct LoadingName: View {
  /// Varies the width from row to row.
  var seed = ""
  /// A width of its own, for a value whose usual length is known.
  var width: CGFloat?
  var height: CGFloat = Scale.sp12
  @Environment(\.accessibilityReduceMotion) var reduceMotion
  @State private var isDim = false

  static func width(of seed: String) -> CGFloat { 96 + CGFloat(seed.utf8.reduce(0) { ($0 &* 31 &+ Int($1)) & 0xFFFF } % 73) }

  var body: some View {
    RoundedRectangle(cornerRadius: Scale.r3xs)
      .fill(Token.text.opacity(0.09))
      .frame(maxWidth: width ?? Self.width(of: seed))
      .frame(height: height)
      .opacity(isDim ? 0.5 : 1)
      .animation(reduceMotion ? nil : .easeInOut(duration: 0.8).repeatForever(), value: isDim)
      .onAppear { isDim = !reduceMotion }
      .accessibilityElement()
      .accessibilityLabel("Loading")
  }
}

/// "web #41", with a bar for the repository until its name can be read.
struct SessionReference: View {
  let session: Session
  var showsRepository = true

  var body: some View {
    if session.isNameLoading, showsRepository {
      HStack(spacing: Scale.sp6) {
        LoadingName(width: 44)
        if let n = session.prNumber { Text(verbatim: "#\(n)") }
      }
    } else {
      Text(session.reference(showingRepository: showsRepository))
    }
  }
}
