import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

// What Bossanova offers over the sessions, as on the web: PlanLeftCard.tsx, LookAfterOffer.tsx.

struct SessionOffers: View {
  let model: AppModel
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @SharedReader(.planLeft) var planLeft
  @Dependency(\.date) var date

  var body: some View {
    let left = planLeft.isEmpty ? [] : model.planLeftOffers(planLeft, now: date.now)
    let lookAfter = model.lookAfterOffer(repositories, on: machines)
    if !left.isEmpty || lookAfter != nil {
      VStack(spacing: Scale.sp10) {
        ForEach(left) { PlanLeftCard(offer: $0, model: model, now: date.now, isShort: true).card() }
        if let lookAfter { LookAfterCard(offer: lookAfter, model: model).card() }
      }
      .listLine(top: Scale.sp6, bottom: Scale.sp6)
    }
  }
}

/// The words of an offer over its details and buttons.
struct OfferWords: View {
  let title: String
  let words: String

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Text(title).font(Face.bodyMedium).foregroundStyle(Palette.title)
      Text(words).font(Face.small).foregroundStyle(Palette.body)
    }
    .fixedSize(horizontal: false, vertical: true)
    .accessibilityElement(children: .combine)
  }
}

/// Offers, once for each repository, to look after pull requests other tools opened.
struct LookAfterCard: View {
  let offer: LookAfterOffer
  let model: AppModel
  @State private var isChoosing = false
  @State private var isBusy = false

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      OfferWords(title: offer.title, words: LookAfterOffer.words)
      Flow(spacing: Scale.sp8) {
        Button("Look after them") { answer(.all) }.buttonStyle(.pillPrimary)
        Button("Choose which") { isChoosing = true }.buttonStyle(.pill)
        Button("No thanks") { answer(.none) }.buttonStyle(.pill)
      }
      .disabled(isBusy)
    }
    .padding(Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
    .phoneSheet(isPresented: $isChoosing, detents: [.medium, .large]) { LookAfterChoiceSheet(offer: offer, model: model) }
  }

  func answer(_ choice: LookAfter.Choice) {
    isBusy = true
    Task {
      _ = await model.answer(offer, choice)
      isBusy = false
    }
  }
}

/// Picks which of the waiting pull requests Bossanova looks after (LookAfterDialog.tsx).
struct LookAfterChoiceSheet: View {
  let offer: LookAfterOffer
  let model: AppModel
  @State private var pullRequests: [PullRequestOption]?
  @State private var chosen: Set<Int> = []
  @State private var error: String?
  @State private var isBusy = false
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SheetFrame(title: "Pull requests in \(offer.repository.displayName)") {
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp14) {
          Text(LookAfterOffer.choosingWords).foregroundStyle(Palette.secondary)
          if let pullRequests {
            CardRows { ForEach(pullRequests) { row($0) } }
          } else if let error {
            Text(error).foregroundStyle(Palette.body)
          } else {
            ProgressView().frame(maxWidth: .infinity).accessibilityLabel("Loading pull requests")
          }
          Button(chosen.isEmpty ? "Look after them" : "Look after \(chosen.count)", action: save)
            .buttonStyle(.widePrimary)
            .disabled(isBusy || chosen.isEmpty)
        }
        .font(Face.body)
        .fixedSize(horizontal: false, vertical: true)
        .padding(Phone.gutter)
      }
    }
    .task {
      do {
        pullRequests = try await model.router.current.waitingPullRequests(offer.repository, machineID: offer.machineIDs[0])
      } catch { self.error = error.localizedDescription }
    }
  }

  func row(_ pr: PullRequestOption) -> some View {
    let isOn = chosen.contains(pr.number)
    return Button {
      if isOn { chosen.remove(pr.number) } else { chosen.insert(pr.number) }
    } label: {
      HStack(spacing: Scale.sp10) {
        Text("\(Text(verbatim: "#\(pr.number)").foregroundStyle(Palette.secondary)) \(pr.title)")
          .foregroundStyle(Palette.title).multilineTextAlignment(.leading)
        Spacer(minLength: 0)
        Image(web: .check, size: Scale.iconLg).foregroundStyle(Token.link).opacity(isOn ? 1 : 0)
      }
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp10)
      .frame(minHeight: Phone.target)
      .contentShape(Rectangle())
    }
    .buttonStyle(.row)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }

  func save() {
    isBusy = true
    Task {
      if await model.answer(offer, .chosen, numbers: chosen.sorted()) { dismiss() }
      isBusy = false
    }
  }
}

/// What a weekly limit would lose at its reset, and the planned tickets it could build instead. The
/// short form leaves the tickets to the Agent accounts page.
struct PlanLeftCard: View {
  let offer: PlanLeftOffer
  let model: AppModel
  let now: Date
  var isShort = false
  var answered: () -> Void = {}
  @State private var isBusy = false

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      OfferWords(title: offer.title(now: now), words: offer.words(now: now))
      if !isShort {
        if !offer.left.isAccepted { meter }
        tickets
      }
      Flow(spacing: Scale.sp8) {
        if offer.left.isAccepted {
          if offer.canStopStarting { Button("Start no more") { answer(false) }.buttonStyle(.pill) }
        } else {
          Button(offer.buildWords) { answer(true) }.buttonStyle(.pillPrimary)
          if isShort { Button("See which") { model.requestedSettingsPage = .agentAccounts }.buttonStyle(.pill) }
          Button("Not this week") { answer(false) }.buttonStyle(.pill)
        }
      }
      .disabled(isBusy)
    }
    .padding(isShort ? Scale.sp16 : Scale.sp4)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  func answer(_ shouldBuild: Bool) {
    isBusy = true
    Task {
      if await model.answer(offer, shouldBuild: shouldBuild) { answered() }
      isBusy = false
    }
  }

  var meter: some View {
    let left = offer.left
    return VStack(spacing: Scale.sp4) {
      PlanLeftMeter(left: left).frame(height: Scale.sp6)
      Across(gap: Scale.sp12) {
        Text("\(PlanLeft.percent(left.usedShare)) used, \(PlanLeft.percent(left.ticketShare)) for tickets")
      } trailing: {
        Text("\(PlanLeft.percent(left.keptShare)) kept")
      }
      .font(Face.mini)
      .foregroundStyle(Palette.secondary)
    }
    .accessibilityElement(children: .combine)
  }

  var tickets: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      ForEach(offer.left.tickets) { ticket in
        HStack(alignment: .firstTextBaseline, spacing: Scale.sp10) {
          let name = ticket.name + (offer.left.hasSeveralRepos ? " · \(ticket.repoName)" : "")
          Group {
            if ticket.sessionID.isEmpty {
              Text(name).foregroundStyle(ticket.isOff ? Palette.secondary : Palette.title)
            } else {
              Button(name) { model.open(sessionID: ticket.sessionID) }.buttonStyle(.plain).foregroundStyle(Token.link).multilineTextAlignment(.leading)
            }
          }
          .fixedSize(horizontal: false, vertical: true)
          .frame(maxWidth: .infinity, alignment: .leading)
          Text(ticket.words(resetsAt: offer.left.resetsAt)).monospacedDigit().foregroundStyle(Palette.secondary)
        }
      }
    }
    .font(Face.small)
  }
}

/// The last card of a pass: a merge rule the person's own merges suggest (RuleCard.tsx).
struct RuleCard: View {
  let offer: RuleOffer
  let model: AppModel
  let now: Date
  @State private var isOpen = false
  @State private var isBusy = false

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp14) {
        VStack(alignment: .leading, spacing: Scale.sp6) {
          HStack(spacing: Scale.sp6) {
            Image(web: .star, size: Scale.iconLg).foregroundStyle(Token.accent)
            Text("Suggestion").font(Face.miniMedium).foregroundStyle(Palette.body)
          }
          Text(offer.title).font(.title2.weight(.semibold)).foregroundStyle(Palette.title)
          Text(offer.repository.displayName).font(Face.small).foregroundStyle(Palette.secondary)
        }
        Text(offer.reason).foregroundStyle(Palette.body)
        VStack(alignment: .leading, spacing: Scale.sp10) {
          if isOpen {
            ForEach(offer.suggestion.mergedPRs) { pr in
              line(pr.mergedAt.map { MergeRules.monthDay($0, now: now) } ?? "") {
                Button("\(pr.title) #\(String(pr.number))") { if let url = URL(string: pr.url), isSafeProseLink(url) { model.openExternal(url) } }
                  .buttonStyle(.plain).foregroundStyle(Token.link).multilineTextAlignment(.leading)
              }
            }
          } else {
            ForEach(offer.evidence, id: \.what) { fact in line(fact.much) { Text(fact.what) } }
          }
        }
        .foregroundStyle(Palette.body)
        Flow(spacing: Scale.sp8) {
          Button(offer.toggleWords(isOpen: isOpen)) { isOpen.toggle() }.buttonStyle(.pill)
          Button(RuleOffer.dismissWords) { answer(false) }.buttonStyle(.pill).disabled(isBusy)
        }
      }
      .font(Face.body)
      .fixedSize(horizontal: false, vertical: true)
      .padding(.horizontal, Phone.gutter)
      .padding(.vertical, Scale.sp10)
      .frame(maxWidth: Scale.panelWChat)
      .frame(maxWidth: .infinity)
    }
    .safeAreaBar(edge: .bottom, spacing: 0) {
      Button(RuleOffer.acceptWords) { answer(true) }
        .buttonStyle(.widePrimary)
        .disabled(isBusy)
        .padding(.horizontal, Phone.gutter)
        .padding(.vertical, Scale.sp10)
    }
  }

  func line(_ much: String, @ViewBuilder _ what: () -> some View) -> some View {
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp12) {
      what().frame(maxWidth: .infinity, alignment: .leading)
      Text(much).monospacedDigit().foregroundStyle(Palette.secondary)
    }
  }

  func answer(_ isYes: Bool) {
    isBusy = true
    Task {
      await model.answer(offer, isYes: isYes)
      isBusy = false
    }
  }
}
