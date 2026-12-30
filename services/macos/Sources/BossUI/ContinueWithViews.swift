import BossApp
import BossCore
import SwiftUI

// Another agent goes on with a chat (ContinueWith.tsx, TranscriptBlocks.tsx `.chat-handover`).

/// Over the reply box: the agent is at its limit, so another one can go on, or the chat waits.
struct ContinueOfferView: View {
  let offer: ContinueOffer
  let agentName: String
  let chat: Chat
  let session: Session
  let model: AppModel

  var body: some View {
    if let waiting = offer.waiting {
      Text(waiting).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).padding(.leading, Scale.sp10)
    } else {
      VStack(alignment: .leading, spacing: Scale.sp10) {
        VStack(alignment: .leading, spacing: Scale.sp2) {
          Text(offer.title).font(.system(size: Scale.fs14, weight: .medium)).foregroundStyle(Token.text)
          if !offer.words.isEmpty { Text(offer.words).foregroundStyle(Palette.body) }
        }
        .fixedSize(horizontal: false, vertical: true)
        HStack(spacing: Scale.sp8) {
          if let next = offer.next { Button("Continue with \(next.label)") { go(on: next.agentName) }.primaryButton() }
          if !offer.until.isEmpty { Button("Wait until \(offer.until)") { go(on: agentName) }.secondaryButton() }
        }
        .disabled(!model.canContinueChats || model.continuing[chat.id] != nil)
      }
      .font(.system(size: Scale.fsSmall))
      .padding(.vertical, Scale.sp12)
      .padding(.horizontal, Scale.sp14)
      .frame(maxWidth: .infinity, alignment: .leading)
      .background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(Palette.card))
      .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.border2))
      .accessibilityElement(children: .contain)
      .accessibilityLabel(offer.title)
    }
  }

  func go(on name: String) { model.continueChat(session, chat, from: agentName, with: name) }
}

/// The agent's name in the reply box, which opens the agents that can take the chat over.
struct ContinueChip: View {
  let agentName: String
  let options: [ChatAgentOption]
  let chat: Chat
  let session: Session
  let model: AppModel
  @State var isHovered = false

  var body: some View {
    let starting = model.continuing[chat.id]
    DropdownMenu(minWidth: 220) {
      MenuSectionTitle("Continue with")
      ForEach(options) { option in
        Button { model.continueChat(session, chat, from: agentName, with: option.agentName) } label: {
          HStack(spacing: Scale.sp20) {
            Text(option.label)
            Spacer(minLength: 0)
            Text(option.weekLeft).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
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
        Image(web: .down, size: Scale.iconXs).foregroundStyle(Palette.secondary)
      }
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(isHovered ? Token.text : Palette.body)
      .padding(.horizontal, Scale.sp8)
      .frame(height: Scale.hCtlSm)
      .background(Capsule().fill(isHovered ? Token.hover : .clear))
      .contentShape(Capsule())
    }
    .buttonStyle(.plain)
    .fixedSize()
    .onHover { isHovered = $0 }
    .disabled(starting != nil)
    .help("Continue with another agent")
  }
}

/// Where another agent took the chat over, and what it was given.
struct HandoverCard: View {
  let handover: ChatHandover
  let at: Date?
  let now: Date

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      Text("\(Text(handover.title).fontWeight(.medium).foregroundStyle(Token.text))\(Text(handover.how(at: at, now: now)).foregroundStyle(Palette.secondary))")
      if !handover.facts.isEmpty {
        Grid(alignment: .topLeading, horizontalSpacing: Scale.sp16, verticalSpacing: Scale.sp4) {
          ForEach(handover.facts, id: \.name) { fact in
            GridRow {
              Text(fact.name).foregroundStyle(Palette.secondary).fixedSize()
              Text(fact.text).foregroundStyle(Palette.body).frame(maxWidth: .infinity, alignment: .leading)
            }
          }
        }
      }
    }
    .fixedSize(horizontal: false, vertical: true)
    .padding(.vertical, Scale.sp12)
    .padding(.horizontal, Scale.sp14)
    .frame(maxWidth: .infinity, alignment: .leading)
    .background(RoundedRectangle(cornerRadius: Scale.rGroup).fill(Palette.card))
    .overlay(RoundedRectangle(cornerRadius: Scale.rGroup).strokeBorder(Token.border2))
    .padding(.bottom, Scale.sp18)
    .accessibilityElement(children: .combine)
  }
}
