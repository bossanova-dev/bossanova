import BossClient
import Dependencies
import Testing

@testable import BossApp
@testable import BossUI

@MainActor @Suite struct HonestErrorsTests {
  @Test("A change that could not be made says why, and one that was made says nothing @settings.AC545601")
  func aChangeThatFailsSaysWhy() async {
    await withDependencies { $0.backend = BackendRouter(FakeBackend.preview()) } operation: {
      let model = AppModel()
      await model.attempt {}
      #expect(model.banner == nil)
      await model.attempt { throw BackendError(.failed, "The computer is offline.") }
      #expect(model.banner?.text == "The computer is offline.")
      #expect(model.banner?.isError == true)
    }
  }

  @Test("Sessions that could not be loaded offer another try, or the sign-in they need @sessions.AC545901")
  func aFailedListOffersAWayOn() {
    withDependencies { $0.backend = BackendRouter(FakeBackend(crossesNetwork: false)) } operation: {
      let model = AppModel()
      let offline = LoadErrorState(error: BackendError(.offline, "Bossanova isn’t answering on this Mac."), model: model)
      #expect(offline.remedy == .tryAgain)
      model.isCloudOnly = true
      #expect(offline.remedy == .signIn)
    }
  }

  @Test func anEmptyListBlamesTheSearchBeforeTheFilters() {
    let none = { NoSessions(search: $0, hidden: 3, snoozed: [], clear: {}, unsnooze: { _ in }) }
    #expect(none(" terminal ").title == "No sessions match “terminal”")
    #expect(none("").title == "No sessions match the selected filters")
  }

  @Test("A session that could not be loaded is not called missing @sessions.AC546701")
  func aSessionThatCouldNotBeLoadedIsNotCalledMissing() {
    withDependencies { $0.backend = BackendRouter(FakeBackend(crossesNetwork: false)) } operation: {
      let model = AppModel()
      let offline = SessionMissing(error: BackendError(.offline, "Bossanova isn’t answering on this Mac."), model: model)
      #expect(offline.title == "The session couldn’t be loaded")
      #expect(offline.message == "Bossanova isn’t answering on this Mac.")
      #expect(SessionMissing(error: BackendError(.notFound, "gone"), model: model).title == "Session not found")
    }
  }

  @Test("A settings list that could not be read says why, and never that it is empty @settings.AC546401")
  func anUnreadListIsNotAnEmptyOne() {
    let note = { EmptyListNote("No repositories yet.", isLoading: $0, error: $1) }
    #expect(note(false, nil).text == "No repositories yet.")
    #expect(note(true, nil).text == "Loading…")
    let failed = note(false, BackendError(.offline, "Bossanova isn’t answering on this Mac."))
    #expect(failed.text == "Bossanova isn’t answering on this Mac.")
    #expect(failed.isUnread)
  }

  @Test("Chats still loading, or that could not be, are not called none @chat.AC546801")
  func chatsThatCouldNotBeLoadedAreNotCalledNone() {
    let why = { NoChat($0, isLoading: $1, error: $2) }
    #expect(why(ChatList(), false, nil) == .none)
    #expect(why(ChatList(), true, nil) == .loading)
    #expect(why(ChatList(), false, BackendError(.offline, "Bossanova isn’t answering on this Mac.")) == .unread("Bossanova isn’t answering on this Mac."))
    #expect(why(ChatList(isDaemonOffline: true), false, nil) == .offline)
    #expect(why(ChatList(), false, nil).picker == "No chats yet")
    #expect(why(ChatList(), true, nil).picker == "Chats")
  }

  @Test("A picker says its choices are loading, or why they could not be, before it says none match")
  func anUnreadPickerDoesNotSayNoneMatch() {
    #expect(OptionsRead.loading.words("pull requests") == "Loading pull requests…")
    #expect(OptionsRead.failed("GitHub is not answering.").words("issues") == "The issues couldn’t be loaded. GitHub is not answering.")
    #expect(OptionsRead.read.words("issues") == nil)
  }
}
