import BossApp
import BossCore
import Dependencies
import SwiftUI

/// The first picture of a session's review page, which opens the page. Nothing at all where the page
/// has none, so a card without a proof looks as it always has.
struct ProofThumbnail: View {
  let session: Session
  let model: AppModel
  var isLarge = false

  static let size = CGSize(width: 76, height: 56)

  var body: some View {
    ZStack {
      if let picture = model.proofThumbnails.picture(for: session) {
        Button { model.open(sessionID: session.id, tab: .proof) } label: { image(picture) }
          .buttonStyle(.plain)
          .accessibilityLabel("Proof picture")
          .accessibilityHint("Opens the proof")
          .transition(.opacity)
      }
    }
    .animation(.smooth, value: model.proofThumbnails.picture(for: session) == nil)
    .task(id: [session.prProofURL, session.attention.proofURL, session.prProofHeadSHA, session.prProofDigest]) {
      model.proofThumbnails.want(session) { [router = model.router] in try await router.current.proofViewURL($0) }
    }
  }

  /// The top of the picture, where a tall page says what it is.
  @ViewBuilder func image(_ picture: CGImage) -> some View {
    let art = Image(decorative: picture, scale: 1).resizable()
    if isLarge {
      art.scaledToFill()
        .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity, alignment: .top)
        .aspectRatio(max(CGFloat(picture.width) / CGFloat(picture.height), 1.2), contentMode: .fit)
        .modifier(Framed(radius: Scale.sp16))
    } else {
      art.scaledToFill()
        .frame(width: Self.size.width, height: Self.size.height, alignment: .top)
        .modifier(Framed(radius: Scale.sp8))
    }
  }

  private struct Framed: ViewModifier {
    let radius: CGFloat

    func body(content: Content) -> some View {
      let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
      content.clipShape(shape).overlay(shape.strokeBorder(Palette.hairline)).contentShape(shape)
    }
  }
}

/// What a session's agent did last and how long ago, read while the row is on screen.
struct LastStepLine: View {
  let sessionID: String
  let model: AppModel

  var body: some View {
    ZStack(alignment: .leading) {
      if let step = model.lastSteps[sessionID] {
        TimelineView(.periodic(from: .now, by: 10)) { _ in StepWords(step: step) }
      }
    }
    .task(id: sessionID) { await model.followLastStep(of: sessionID) }
  }
}

private struct StepWords: View {
  let step: AgentStep
  @Dependency(\.date.now) var now

  var body: some View {
    HStack(spacing: Scale.sp6) {
      Text(step.text).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail)
      Text(step.age(now: now)).monospacedDigit().foregroundStyle(Palette.tertiary).fixedSize()
    }
    .font(Face.mini)
    .accessibilityElement(children: .combine)
    .accessibilityLabel("Last step: \(step.text), \(step.age(now: now)) ago")
  }
}
