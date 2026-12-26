import BossCore
import BossProto
import Connect
import Dependencies
import Foundation
import Sharing
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossClient

/// The cloud as the presence reads see it, changed by a test between reads.
private final class Cloud: Sendable {
  struct World {
    var connected: [String] = []
    var connecting: [String] = []
    var failedOrganizations: [String] = []
    var registered: [String] = ["laptop"]
    var parked: Set<String> = []
    /// The machines of the listed sessions.
    var sessions: [String] = []
    var isListFailing = false
    var isStatusFailing = false
    var now = Date(timeIntervalSince1970: 1_800_000_000)
  }

  let world = Mutex(World())
  let http: RecordingHTTPClient
  private(set) nonisolated(unsafe) var backend: CloudBackend!

  init() {
    let state = Mutex<Cloud?>(nil)
    http = RecordingHTTPClient(responder: { request in
      state.withLock { $0 }!.answer(request.url.lastPathComponent)
    })
    let claims = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "")
    let tokens = CloudTokens(
      accessToken: "h.\(claims).s", refreshToken: "r", email: "user@example.com", environment: .production)
    var backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: MemoryTokenStore(tokens)), httpClient: http)
    state.withLock { $0 = self }
    backend.now = { [unowned self] in world.withLock { $0.now } }
    self.backend = backend
  }

  func change(_ change: (inout World) -> Void) {
    world.withLock { change(&$0) }
  }

  func reads(_ procedure: String) -> Int {
    http.paths.filter { $0.hasSuffix("/\(procedure)") }.count
  }

  private func answer(_ procedure: String) -> HTTPResponse {
    let w = world.withLock { $0 }
    let failed = HTTPResponse(
      code: .unavailable, headers: [:], message: nil, trailers: [:],
      error: ConnectError(code: .unavailable, message: "down"), tracingInfo: nil)
    switch procedure {
    case "ListDaemons":
      if w.isListFailing { return failed }
      var r = Bossanova_V1_ListDaemonsResponse()
      r.daemons = (w.connected + w.connecting).map { id in
        var d = Bossanova_V1_DaemonInfo()
        d.daemonID = id
        d.online = !w.connecting.contains(id)
        return d
      }
      r.failedOrganizations = w.failedOrganizations.map { id in
        var f = Bossanova_V1_OrganizationDaemonReadFailure()
        f.organizationID = id
        return f
      }
      return RecordingHTTPClient.ok(try! r.serializedBytes())
    case "GetCloudAccessStatus":
      if w.isStatusFailing { return failed }
      var r = Bossanova_V1_GetCloudAccessStatusResponse()
      r.status.daemons = w.registered.map { id in
        var d = Bossanova_V1_OrganizationDaemon()
        d.daemonID = id
        d.hostname = id
        d.isParked = w.parked.contains(id)
        return d
      }
      return RecordingHTTPClient.ok(try! r.serializedBytes())
    case "ProxyListSessions":
      var r = Bossanova_V1_ProxyListSessionsResponse()
      r.sessions = w.sessions.enumerated().map { index, daemonID in
        var s = Bossanova_V1_Session()
        s.id = "s\(index)"
        s.daemonID = daemonID
        return s
      }
      return RecordingHTTPClient.ok(try! r.serializedBytes())
    default: return RecordingHTTPClient.ok()
    }
  }

  /// One machines poll, `seconds` after the last, and what the page is then told.
  func poll(after seconds: TimeInterval = 10) async -> OfflineMachines {
    change { $0.now += seconds }
    var isFailing = false
    do { _ = try await backend.machines() } catch { isFailing = true }
    return await backend.machinePresence(isListFailing: isFailing)
  }
}

@Suite(.timeLimit(.minutes(1))) struct MachinePresenceTests {
  @Test("A registered machine missing from two answers is offline @sessions.AC306205")
  func aMachineMissingTwiceIsOffline() async {
    let cloud = Cloud()
    let first = await cloud.poll()
    #expect(first.machines.isEmpty)
    #expect(first.empty == .noSessions)

    let second = await cloud.poll()
    #expect(second.machines.map(\.id) == ["laptop"])
    #expect(second.empty == .offline)
    #expect(!second.isAnyConnected)
  }

  @Test("A machine back within seconds of a deploy is never offline @sessions.AC306207")
  func aDeployIsNotOffline() async {
    let cloud = Cloud()
    var told = [await cloud.poll()]
    cloud.change { $0.connected = ["laptop"] }
    told.append(await cloud.poll(after: 2))
    told.append(await cloud.poll())
    #expect(told.allSatisfy { $0.machines.isEmpty })
    #expect(told.last?.empty == .firstRun)
    #expect(told.last?.isAnyConnected == true)
  }

  @Test("Two answers close together do not settle a missing machine @sessions.AC306207")
  func answersCloseTogetherDoNotSettle() async {
    let cloud = Cloud()
    _ = await cloud.poll()
    #expect(await cloud.poll(after: 7).empty == .noSessions)
    #expect(await cloud.poll(after: 1).empty == .offline)
  }

  @Test("Nothing is said while the connected machines cannot be read @sessions.AC306207", arguments: [true, false])
  func anUnreadListSaysNothing(isWholeListFailing: Bool) async {
    let cloud = Cloud()
    cloud.change {
      $0.isListFailing = isWholeListFailing
      $0.failedOrganizations = isWholeListFailing ? [] : ["org-other"]
    }
    _ = await cloud.poll()
    let told = await cloud.poll()
    #expect(told.machines.isEmpty)
    #expect(told.empty == .noSessions)
  }

  @Test("A list that starts failing takes back what was said @sessions.AC306207")
  func aListThatStartsFailingSaysNothing() async {
    let cloud = Cloud()
    _ = await cloud.poll()
    #expect(await cloud.poll().empty == .offline)

    cloud.change { $0.isListFailing = true }
    let told = await cloud.poll()
    #expect(told.machines.isEmpty)
    #expect(told.empty == .noSessions)
  }

  @Test("A machine still connecting is not offline, and first run waits for it @sessions.AC306207")
  func aConnectingMachineIsNotOffline() async {
    let cloud = Cloud()
    cloud.change { $0.connecting = ["laptop"] }
    _ = await cloud.poll()
    let told = await cloud.poll()
    #expect(told.machines.isEmpty)
    #expect(told.empty == .noSessions)
  }

  @Test("A machine with listed sessions is not offline, whatever the machine list says @sessions.AC306207")
  func aServingMachineIsNotOffline() async throws {
    let cloud = Cloud()
    cloud.change { $0.sessions = ["laptop"] }
    _ = try await cloud.backend.sessions()
    _ = await cloud.poll()
    #expect(await cloud.poll().machines.isEmpty)
  }

  @Test("Sessions that have just gone wait for the machine list before first run @sessions.AC306207")
  func goneSessionsWaitForTheMachineList() async throws {
    let cloud = Cloud()
    cloud.change {
      $0.sessions = ["laptop"]
      $0.connected = ["laptop"]
    }
    _ = try await cloud.backend.sessions()
    let listed = await cloud.poll()
    cloud.change { $0.sessions = [] }
    let sessions = try await cloud.backend.sessions().sessions

    // What the page holds, and a telling from the machine answer that came before.
    #expect(listed.beside(sessions).empty == .noSessions)
    #expect(await cloud.backend.machinePresence(isListFailing: false).empty == .noSessions)
    // Still connected at the next poll: the sessions were archived, not lost.
    #expect(await cloud.poll().empty == .firstRun)
  }

  @Test("Registered machines that cannot be read leave the page as it was")
  func anUnreadRegistryKeepsFirstRun() async {
    let cloud = Cloud()
    cloud.change { $0.isStatusFailing = true }
    #expect(await cloud.poll().empty == .firstRun)
    #expect(await cloud.poll().empty == .firstRun)
  }

  @Test("A device told of no registered machine, as an unapproved one is, gets first run")
  func noRegisteredMachineKeepsFirstRun() async {
    let cloud = Cloud()
    cloud.change { $0.registered = [] }
    #expect(await cloud.poll().empty == .firstRun)
  }

  @Test("A parked machine is not called offline")
  func aParkedMachineIsNotOffline() async {
    let cloud = Cloud()
    cloud.change { $0.parked = ["laptop"] }
    _ = await cloud.poll()
    #expect(await cloud.poll().empty == .firstRun)
  }

  @Test("The registered machines are read again only when the connected ones change")
  func theRegistryIsReadOnChange() async throws {
    let cloud = Cloud()
    cloud.change { $0.connected = ["laptop"] }
    for _ in 0..<5 { _ = await cloud.poll() }
    #expect(cloud.reads("GetCloudAccessStatus") == 1)

    cloud.change { $0.connected = [] }
    for _ in 0..<5 { _ = await cloud.poll() }
    #expect(cloud.reads("GetCloudAccessStatus") == 2)

    cloud.backend.renewConnections()
    _ = await cloud.poll()
    #expect(cloud.reads("GetCloudAccessStatus") == 3)

    try await cloud.backend.removeMachine(id: "laptop")
    _ = await cloud.poll()
    #expect(cloud.reads("GetCloudAccessStatus") == 4)
  }

  @Test("The sessions page is told from the machines poll, with no list read of its own @sessions.AC306205")
  func theKeySharesTheMachinesPoll() async throws {
    let cloud = Cloud()
    let clock = ManualClock()
    let router = BackendRouter(cloud.backend, resume: ResumeSignal())
    func eventually(_ condition: () -> Bool) async -> Bool {
      let end = ContinuousClock.now.advanced(by: .seconds(30))
      while !condition(), ContinuousClock.now < end { try? await Task.sleep(for: .milliseconds(5)) }
      return condition()
    }
    try await withDependencies {
      $0.backend = router
      $0.readClock = clock
    } operation: {
      @SharedReader(.offlineMachines) var offline
      var answeredAt: Date?
      for poll in 1...3 {
        // Waited for by the answer: a read still in flight leaves a deadline as long as the poll's
        // sleep, and running the clock then would fail it.
        for await health in router.health(of: ResourceID("machines")) where health.lastAnswer != answeredAt {
          answeredAt = health.lastAnswer
          break
        }
        try #require(await eventually { clock.pending == [.seconds(10)] })
        cloud.change { $0.now += 10 }
        if poll < 3 { clock.advance(by: .seconds(10)) }
      }
      #expect(await eventually { offline.machines.map(\.id) == ["laptop"] })
      #expect(cloud.reads("ListDaemons") == 3)
      #expect(cloud.reads("GetCloudAccessStatus") == 1)

      // The poll's next read fails, and what was said is taken back.
      cloud.change { $0.isListFailing = true }
      clock.advance(by: .seconds(10))
      #expect(await eventually { offline.empty == .noSessions })
    }
  }
}
