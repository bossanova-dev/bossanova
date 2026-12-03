import Testing

@testable import BossCore

// The web's connectionIndicator.test.ts cases for the one connection state the menu bar panel
// tells, folded from the sessions read and the supervisor that keeps bossd running.

private let readDown = "sessions read unreachable"
private let daemonDown = "bossd is not running. Start it with `boss daemon start`."

@Suite struct ConnectionStateTests {
  @Test func isReconnectingWhileAFailedReadRetriesBehindRowsOnScreen() {
    #expect(ConnectionState(daemon: .running, readError: readDown, hasRows: true) == .reconnecting)
    #expect(ConnectionState(daemon: nil, readError: readDown, hasRows: true) == .reconnecting)
    #expect(ConnectionState(daemon: .running, readError: nil, hasRows: true) == .connected)
    #expect(ConnectionState.reconnecting.tone == .warn)
  }

  @Test func givesUpWithTheReadsErrorWhenNothingIsOnScreen() {
    #expect(ConnectionState(daemon: .running, readError: readDown, hasRows: false) == .failed(readDown))
    #expect(ConnectionState(daemon: nil, readError: nil, hasRows: false) == .connected)
    #expect(ConnectionState.failed(readDown).tone == .bad)
  }

  @Test func reportsTheSupervisorFirstWhenBossdIsStartingOrDown() {
    // A starting or stopped bossd is why the read fails, in words the read's error cannot say.
    #expect(ConnectionState(daemon: .starting, readError: readDown, hasRows: true) == .starting)
    #expect(ConnectionState(daemon: .starting, readError: nil, hasRows: false) == .starting)
    #expect(ConnectionState(daemon: .stopped(daemonDown), readError: readDown, hasRows: false) == .failed(daemonDown))
    #expect(ConnectionState.starting.tone == .warn)
    #expect(ConnectionState.starting.text(host: "delta") != ConnectionState.connected.text(host: "delta"))
  }

  @Test func namesTheHostOnlyWhenConnected() {
    #expect(ConnectionState.connected.text(host: "delta").contains("delta"))
    #expect(ConnectionState.connected.tone == .on)
    #expect(ConnectionState.failed(daemonDown).text(host: "delta") == daemonDown)
  }

  /// Settings › Daemons tells a starting bossd as starting, never as down, and gives a reason
  /// only for one that is down.
  @Test func theDaemonStatusSaysStartingWhileTheSupervisorStartsBossd() {
    #expect(DaemonPhase.starting.status == "Starting…")
    #expect(DaemonPhase.starting.whyStopped == nil)
    #expect(DaemonPhase.running.status == "Running")
    #expect(DaemonPhase.running.whyStopped == nil)
    #expect(DaemonPhase.stopped(daemonDown).status == "Not running")
    #expect(DaemonPhase.stopped(daemonDown).whyStopped == daemonDown)
  }
}
