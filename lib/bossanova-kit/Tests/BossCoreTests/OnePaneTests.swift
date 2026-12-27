import Foundation
import Testing

@testable import BossCore

// The web's phoneScreen.test.ts cases for the one-pane window's screens, its back arrow, its
// pressed button and where Chats goes.

private func chat(_ id: String, _ status: ChatStatus) -> Chat { Chat(id: id, sessionID: "s", title: id, status: status) }

private let idle = [chat("build", .idle), chat("fix", .working)]
private let asking = idle + [chat("ask", .question)]

@Suite struct OnePaneScreenTests {
  @Test func opensOnTheReviewPageWhereItApplies() {
    #expect(OnePaneScreen(.proof, proofApplies: true, chats: idle) == .proof)
    #expect(OnePaneScreen(.proof, proofApplies: false, chats: idle) == .chat("fix"))
  }

  @Test func opensSeveralChatsWithNoneAskingOnTheirList() {
    #expect(OnePaneScreen(.chats, proofApplies: false, chats: idle) == .chatList)
    #expect(OnePaneScreen(.chats, proofApplies: false, chats: []) == .chatList)
  }

  @Test func opensTheChatAskingAndALoneChatFullScreen() {
    #expect(OnePaneScreen(.chats, proofApplies: false, chats: asking) == .chat("ask"))
    #expect(OnePaneScreen(.chats, proofApplies: false, chats: Array(idle.prefix(1))) == .chat("build"))
  }

  @Test func showsDetailsAndTheChatListWhereThePlaceNamesThem() {
    #expect(OnePaneScreen(.details, proofApplies: true, chats: idle) == .details)
    #expect(OnePaneScreen(.chatList, proofApplies: true, chats: asking) == .chatList)
  }

  @Test func aTerminalShowsTheChatItNamesElseTheOneTheSessionOpensOn() {
    #expect(OnePaneScreen(.terminal(chatID: "build"), proofApplies: false, chats: asking) == .terminal(chatID: "build"))
    #expect(OnePaneScreen(.terminal(chatID: nil), proofApplies: false, chats: asking) == .terminal(chatID: "ask"))
  }
}

@Suite struct OnePaneBackTests {
  @Test func goesUpOneLevelAChatToItsListTheListToTheSessions() {
    #expect(OnePaneScreen.chat("build").back(chatCount: 2) == .chatList)
    #expect(OnePaneScreen.chatList.back(chatCount: 2) == nil)
  }

  @Test func takesALoneChatStraightToTheSessions() {
    #expect(OnePaneScreen.chat("build").back(chatCount: 1) == nil)
  }

  @Test func takesTheReviewPageDetailsAndTheTerminalToTheSessions() {
    for screen in [OnePaneScreen.proof, .details, .terminal(chatID: "build")] {
      #expect(screen.back(chatCount: 3) == nil)
    }
  }
}

@Suite struct OnePaneStepTests {
  private let page = OnePaneStep.page(sessionID: "s")
  private let build = OnePaneStep.chat(sessionID: "s", chatID: "build")

  @Test func aChatStandsOverItsListAndATerminalOverItsChat() {
    #expect(OnePaneScreen.chat("build").steps(sessionID: "s", chatCount: 2) == [page, build])
    let terminal = OnePaneScreen.terminal(chatID: "build")
    let steps = terminal.steps(sessionID: "s", chatCount: 2)
    #expect(steps == [page, build, .terminal(sessionID: "s", chatID: "build")])
    #expect(steps.map { terminal.shown(at: $0, of: steps) } == [.chatList, .chat("build"), terminal])
  }

  @Test func aLoneChatHasNoListUnderIt() {
    #expect(OnePaneScreen.chat("build").steps(sessionID: "s", chatCount: 1) == [page])
    let terminal = OnePaneScreen.terminal(chatID: "build")
    let steps = terminal.steps(sessionID: "s", chatCount: 1)
    #expect(steps.map { terminal.shown(at: $0, of: steps) } == [.chat("build"), terminal])
  }

  @Test func pagesBesideEachOtherAreOneStep() {
    for screen in [OnePaneScreen.proof, .details, .chatList] {
      let steps = screen.steps(sessionID: "s", chatCount: 3)
      #expect(steps == [page])
      #expect(screen.shown(at: page, of: steps) == screen)
    }
  }
}

@Suite struct OnePaneTabTests {
  @Test func pressesChatsForTheListAndAnyChatInItAndNothingForTheTerminal() {
    #expect(OnePaneScreen.chatList.tab == .chats)
    #expect(OnePaneScreen.chat(nil).tab == .chats)
    #expect(OnePaneScreen.details.tab == .details)
    #expect(OnePaneScreen.proof.tab == .proof)
    #expect(OnePaneScreen.terminal(chatID: nil).tab == nil)
  }
}

@Suite struct OnePaneChatsTests {
  let shown = OnePaneScreen.chat("build")

  @Test func moreOpensTheListWhenThereIsAChoiceOrNothingYetAndALoneChatItself() {
    #expect(shown.chats(idle) == .chatList)
    #expect(shown.chats([]) == .chatList)
    #expect(shown.chats(Array(idle.prefix(1))) == .chat("build"))
  }

  @Test func moreReturnsATerminalToTheChatItShowsWhateverTheChoice() {
    #expect(OnePaneScreen.terminal(chatID: "review").chats(idle) == .chat("review"))
    #expect(OnePaneScreen.terminal(chatID: nil).chats(idle) == .chatList)
  }

  @Test func theButtonOpensTheListExceptFromATerminalWhichItReturnsToItsChat() {
    #expect(OnePaneScreen.details.chatsButton == .chatList)
    #expect(shown.chatsButton == .chatList)
    #expect(OnePaneScreen.terminal(chatID: "review").chatsButton == .chat("review"))
  }
}
