import BossApp
import BossCore
import SwiftUI

/// The last card of a pass: a merge rule the person's own merges suggest (RuleCard.tsx).
struct RuleCard: View {
  let offer: RuleOffer
  let model: AppModel
  let keys: CardKeys
  let now: Date
  @State var isOpen = false
  @State var isBusy = false

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp10) {
        HStack(spacing: Scale.sp8) {
          Image(web: .star, size: Scale.iconMd).foregroundStyle(Token.accent)
          Text("Suggestion").foregroundStyle(Palette.body)
          Text(offer.repository.displayName)
        }
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.secondary)
        Text(offer.title).font(.system(size: Scale.fs18, weight: .semibold)).foregroundStyle(Palette.title)
        Text(offer.reason).font(.system(size: Scale.fs14)).foregroundStyle(Palette.body)
        VStack(alignment: .leading, spacing: Scale.sp8) {
          if isOpen {
            ForEach(offer.suggestion.mergedPRs) { pr in
              line(pr.mergedAt.map { MergeRules.monthDay($0, now: now) } ?? "") {
                Button("\(pr.title) #\(String(pr.number))") { if let url = URL(string: pr.url), isSafeProseLink(url) { model.openExternal(url) } }.buttonStyle(.link)
              }
            }
          } else {
            ForEach(offer.evidence, id: \.what) { fact in line(fact.much) { Text(fact.what) } }
          }
        }
        .font(.system(size: Scale.fs14))
        .foregroundStyle(Palette.body)
        .padding(.top, Scale.sp4)
        CardActions(needID: offer.id, actions: actions, keys: keys)
      }
      .fixedSize(horizontal: false, vertical: true)
      .padding(Scale.sp20)
      .frame(maxWidth: .infinity, minHeight: CatchUpPanel.cardHeight, alignment: .topLeading)
    }
    .scrollBounceBehavior(.basedOnSize)
    .fixedSize(horizontal: false, vertical: true)
    .background(Palette.card)
    .accessibilityElement(children: .contain)
    .accessibilityLabel(offer.title)
  }

  func line(_ much: String, @ViewBuilder _ what: () -> some View) -> some View {
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp12) {
      what().frame(maxWidth: .infinity, alignment: .leading)
      Text(much).monospacedDigit().foregroundStyle(Palette.secondary)
    }
  }

  var actions: [CardAction] {
    [
      CardAction(title: RuleOffer.acceptWords, key: CardKeys.enter, isEnabled: !isBusy) { answer(true) },
      CardAction(title: offer.toggleWords(isOpen: isOpen), key: "o") { isOpen.toggle() },
      CardAction(title: RuleOffer.dismissWords, key: "d", isEnabled: !isBusy) { answer(false) },
      CardAction(title: "Skip", key: "j", isEnabled: !isBusy) { model.catchUp?.finish(offer.id, .skipped) },
    ]
  }

  func answer(_ isYes: Bool) {
    isBusy = true
    Task {
      await model.answer(offer, isYes: isYes)
      isBusy = false
    }
  }
}
