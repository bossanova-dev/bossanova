import BossApp
import BossCore
import SwiftUI

// Another agent goes on with a chat, as on the web (ContinueWith.tsx).

/// Over the reply box: the agent is at its limit, so another one can go on, or the chat waits.
struct ContinueOfferCard: View {
  let offer: ContinueOffer
  let agentName: String
  let chat: Chat
  let session: Session
  let model: AppModel

  var body: some View {
    if let waiting = offer.waiting {
      Text(waiting).font(Face.mini).foregroundStyle(Palette.secondary).padding(.leading, Scale.sp10)
    } else {
      VStack(alignment: .leading, spacing: Scale.sp10) {
        VStack(alignment: .leading, spacing: Scale.sp2) {
          Text(offer.title).font(Face.bodyMedium).foregroundStyle(Palette.title)
          if !offer.words.isEmpty { Text(offer.words).font(Face.small).foregroundStyle(Palette.body) }
        }
        .fixedSize(horizontal: false, vertical: true)
        Flow(spacing: Scale.sp8) {
          if let next = offer.next { Button("Continue with \(next.label)") { go(on: next.agentName) }.buttonStyle(.pillPrimary) }
          if !offer.until.isEmpty { Button("Wait until \(offer.until)") { go(on: agentName) }.buttonStyle(.pill) }
        }
        .disabled(!model.canContinueChats || model.continuing[chat.id] != nil)
      }
      .padding(Scale.sp16)
      .frame(maxWidth: .infinity, alignment: .leading)
      .card()
      .accessibilityElement(children: .contain)
    }
  }

  func go(on name: String) { model.continueChat(session, chat, from: agentName, with: name) }
}

/// The agent's name over the reply being written, which opens the agents that can take the chat over.
struct ContinueChip: View {
  let agentName: String
  let options: [ChatAgentOption]
  let chat: Chat
  let session: Session
  let model: AppModel

  var body: some View {
    let starting = model.continuing[chat.id]
    Menu {
      Section("Continue with") {
        ForEach(options) { option in
          Button { model.continueChat(session, chat, from: agentName, with: option.agentName) } label: {
            Text(option.label)
            if !option.weekLeft.isEmpty { Text(option.weekLeft) }
          }
        }
      }
    } label: {
      HStack(spacing: Scale.sp4) {
        if let starting, starting != agentName {
          Text("\(AgentChoice.agentLabel(starting)) is taking over…")
        } else {
          Text(AgentChoice.agentLabel(agentName))
        }
        Image(web: .caret, size: Scale.iconMd).foregroundStyle(Palette.secondary)
      }
      .font(Face.smallMedium)
      .foregroundStyle(Palette.body)
      .padding(.horizontal, Scale.sp12)
      .frame(minHeight: 34)
      .glassEffect(.regular.interactive(), in: .capsule)
      .reach(5)
    }
    .disabled(starting != nil)
    .accessibilityHint("Continue with another agent")
  }
}

/// Where another agent took the chat over, and what it was given.
struct HandoverCard: View {
  let handover: ChatHandover
  let at: Date?
  let now: Date

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      Text("\(Text(handover.title).fontWeight(.medium).foregroundStyle(Palette.title))\(Text(handover.how(at: at, now: now)).foregroundStyle(Palette.secondary))")
      ForEach(handover.facts, id: \.name) { fact in
        VStack(alignment: .leading, spacing: Scale.sp1) {
          Text(fact.name).font(Face.mini).foregroundStyle(Palette.secondary)
          Text(fact.text).foregroundStyle(Palette.body)
        }
      }
    }
    .font(Face.small)
    .fixedSize(horizontal: false, vertical: true)
    .padding(Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
    .card()
    .padding(.bottom, Scale.sp18)
    .accessibilityElement(children: .combine)
  }
}
