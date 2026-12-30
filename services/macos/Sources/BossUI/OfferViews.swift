import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

// What Bossanova offers over the sessions: PlanLeftCard.tsx, LookAfterOffer.tsx.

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
      VStack(spacing: Scale.sp8) {
        ForEach(left) { PlanLeftCard(offer: $0, model: model, now: date.now, isShort: true) }
        if let lookAfter { LookAfterCard(offer: lookAfter, model: model) }
      }
      .padding(.horizontal, Scale.sp16)
      .padding(.vertical, Scale.sp8)
    }
  }
}

/// A card of words with its buttons beside them, or below where they do not fit.
struct OfferCard<Buttons: View, Details: View>: View {
  let title: String
  let words: String
  var isShort = true
  @ViewBuilder var details: Details
  @ViewBuilder var buttons: Buttons

  var body: some View {
    Group {
      if isShort {
        ViewThatFits(in: .horizontal) {
          HStack(spacing: Scale.sp20) {
            text.frame(minWidth: 280, maxWidth: .infinity, alignment: .leading)
            row
          }
          VStack(alignment: .leading, spacing: Scale.sp12) {
            text
            row
          }
          .frame(maxWidth: .infinity, alignment: .leading)
        }
      } else {
        VStack(alignment: .leading, spacing: Scale.sp12) {
          text
          details
          row
        }
        .frame(maxWidth: .infinity, alignment: .leading)
      }
    }
    .padding(.vertical, Scale.sp14)
    .padding(.horizontal, Scale.sp16)
    .background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(Palette.card))
    .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.border2))
    .accessibilityElement(children: .contain)
    .accessibilityLabel(title)
  }

  var text: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Text(title).font(.system(size: Scale.fs14, weight: .medium)).foregroundStyle(Palette.title)
      Text(words).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.body)
    }
    .fixedSize(horizontal: false, vertical: true)
  }

  var row: some View { HStack(spacing: Scale.sp6) { buttons }.fixedSize() }
}

/// Offers, once for each repository, to look after pull requests other tools opened.
struct LookAfterCard: View {
  let offer: LookAfterOffer
  let model: AppModel
  @State var isChoosing = false
  @State var isBusy = false

  var body: some View {
    OfferCard(title: offer.title, words: LookAfterOffer.words) {
    } buttons: {
      Button("Look after them") { answer(.all) }.primaryButton()
      Button("Choose which") { isChoosing = true }.secondaryButton()
      Button("No thanks") { answer(.none) }.plainButton()
    }
    .disabled(isBusy)
    .tokenSheet(isPresented: $isChoosing) { LookAfterChoiceView(offer: offer, model: model) }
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
struct LookAfterChoiceView: View {
  let offer: LookAfterOffer
  let model: AppModel
  @State var pullRequests: [PullRequestOption]?
  @State var chosen: Set<Int> = []
  @State var error: String?
  @State var isBusy = false
  @Environment(\.dismiss) var dismiss

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      Text("Look after pull requests in \(offer.repository.displayName)").font(.title3.bold())
      Text(LookAfterOffer.choosingWords).foregroundStyle(Palette.body).fixedSize(horizontal: false, vertical: true)
      if let pullRequests {
        ScrollView {
          VStack(alignment: .leading, spacing: Scale.sp8) {
            ForEach(pullRequests) { pr in
              Toggle(isOn: Binding(get: { chosen.contains(pr.number) }, set: { if $0 { chosen.insert(pr.number) } else { chosen.remove(pr.number) } })) {
                Text("\(Text(verbatim: "#\(pr.number)").foregroundStyle(Palette.secondary)) \(pr.title)").fixedSize(horizontal: false, vertical: true)
              }
              .toggleStyle(.checkbox)
            }
          }
          .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxHeight: 320)
        .fixedSize(horizontal: false, vertical: true)
      } else if let error {
        Text(error).foregroundStyle(Palette.body)
      } else {
        ProgressView().controlSize(.small).accessibilityLabel("Loading pull requests")
      }
      HStack {
        Spacer()
        Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
        Button(chosen.isEmpty ? "Look after them" : "Look after \(chosen.count)", action: save)
          .keyboardShortcut(.defaultAction)
          .disabled(isBusy || chosen.isEmpty)
      }
    }
    .padding(Scale.sp20)
    .frame(width: 480)
    .task {
      do {
        pullRequests = try await model.router.current.waitingPullRequests(offer.repository, machineID: offer.machineIDs[0])
      } catch { self.error = error.localizedDescription }
    }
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
  @State var isBusy = false

  var body: some View {
    OfferCard(title: offer.title(now: now), words: offer.words(now: now), isShort: isShort) {
      if !offer.left.isAccepted { meter }
      tickets
    } buttons: {
      if offer.left.isAccepted {
        if offer.canStopStarting { Button("Start no more") { answer(false) }.secondaryButton() }
      } else {
        Button(offer.buildWords) { answer(true) }.primaryButton()
        if isShort {
          Button("See which") {
            model.requestedSettingsPage = .agentAccounts
            openSettings()
          }
          .secondaryButton()
        }
        Button("Not this week") { answer(false) }.plainButton()
      }
    }
    .disabled(isBusy)
  }

  @Environment(\.openSettings) var openSettings
  @Environment(\.openWindow) var openWindow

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
      HStack {
        Text("\(PlanLeft.percent(left.usedShare)) used")
        Spacer()
        Text("\(PlanLeft.percent(left.ticketShare)) for tickets")
        Spacer()
        Text("\(PlanLeft.percent(left.keptShare)) kept")
      }
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Palette.secondary)
    }
    .accessibilityElement(children: .combine)
  }

  var tickets: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      ForEach(offer.left.tickets) { ticket in
        HStack(alignment: .firstTextBaseline, spacing: Scale.sp8) {
          let name = ticket.name + (offer.left.hasSeveralRepos ? " · \(ticket.repoName)" : "")
          Group {
            if ticket.sessionID.isEmpty {
              Text(name).foregroundStyle(ticket.isOff ? Palette.secondary : Palette.title)
            } else {
              Button(name) {
                model.open(sessionID: ticket.sessionID)
                openWindow(id: "main")
              }
              .buttonStyle(.link)
            }
          }
          .fixedSize(horizontal: false, vertical: true)
          .frame(maxWidth: .infinity, alignment: .leading)
          Text(ticket.words(resetsAt: offer.left.resetsAt)).monospacedDigit().foregroundStyle(Palette.secondary)
        }
      }
    }
    .font(.system(size: Scale.fsSmall))
  }
}
