import BossClient
import BossCore
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct DeviceJoinSheetTests {
  private func isolatedModel(machine: any ThisMachine, isActive: Bool = true) -> AppModel {
    let model = AppModel(preferences: UserDefaults(suiteName: "device-join-\(UUID())")!)
    model.thisMachine = machine
    model.isApplicationActive = { isActive }
    return model
  }

  @Test("Own-device sheet displays requester, device, location, map, code and approves once confirmed @device-roster.AC296201")
  func ownDeviceApprovalFlow() async throws {
    let fake = FakeBackend.preview()
    let request = try #require(fake.world.pendingDeviceJoins.first { $0.id == "join-own-ipad" })
    let sheet = DeviceJoinSheetModel(request: request, machine: fake)

    #expect(sheet.title == "Approve a new device?")
    #expect(sheet.whoName == "Dana Whitlock")
    #expect(sheet.whoEmail == "dana@acme.dev")
    #expect(sheet.ownerNotice == nil)
    #expect(sheet.displayDeviceLabel == "Safari on iPad")
    #expect(sheet.displayDeviceKind == "Browser")
    #expect(sheet.locationText == "Near San Francisco, California, US")
    #expect(sheet.networkPrefix == "198.51.100.0/24")
    #expect(sheet.approximateLocationNote == "Approximate, from the network address.")
    #expect(sheet.hasMap)
    #expect(sheet.mapCredit == "Location data: DB-IP")
    #expect(sheet.phase == .idle)
    #expect(sheet.codeStatusText == "Getting the code…")
    #expect(!sheet.canApprove)
    #expect(!fake.calls.contains("beginDeviceJoin join-own-ipad"))

    await sheet.begin()

    #expect(sheet.phase == .ready(code: "482917"))
    #expect(sheet.formattedCode == "482 917")
    #expect(sheet.codePrompt == "Check that Safari on iPad shows the same code.")
    #expect(!sheet.canApprove)

    await sheet.approve()
    #expect(!fake.calls.contains("confirmDeviceJoin join-own-ipad"))
    #expect(sheet.phase == .ready(code: "482917"))

    sheet.isCodeConfirmed = true
    #expect(sheet.canApprove)

    await sheet.approve()
    #expect(sheet.phase == .approved(message: "Approved."))
    #expect(sheet.resultMessage == "Approved.")
    #expect(fake.calls.contains("confirmDeviceJoin join-own-ipad"))
    let remaining = try await fake.pendingDeviceJoins()
    #expect(!remaining.contains { $0.id == "join-own-ipad" })
  }

  @Test("Owner request shows organization owner notice and member approval message @device-roster.AC296201")
  func ownerApprovalFlow() async throws {
    let fake = FakeBackend.preview()
    let request = try #require(fake.world.pendingDeviceJoins.first { $0.id == "join-member-macbook" })
    let sheet = DeviceJoinSheetModel(request: request, machine: fake)

    #expect(sheet.ownerNotice == "You can approve this as an owner of Acme.")
    #expect(sheet.displayDeviceKind == "Daemon")

    var namelessOrgRequest = request
    namelessOrgRequest.organizationName = ""
    let namelessOrgSheet = DeviceJoinSheetModel(request: namelessOrgRequest, machine: fake)
    #expect(namelessOrgSheet.ownerNotice == "You can approve this as an organization owner.")

    await sheet.begin()
    sheet.isCodeConfirmed = true
    await sheet.approve()

    let expected = "Approved. Sam Ortiz's device joins once one of their computers is online."
    #expect(sheet.phase == .approved(message: expected))
    #expect(sheet.resultMessage == expected)
    #expect(fake.calls.contains("confirmDeviceJoin join-member-macbook"))
  }

  @Test("Deny cancels the join request and shows Denied @device-roster.AC296201")
  func denyFlow() async throws {
    let fake = FakeBackend.preview()
    let request = try #require(fake.world.pendingDeviceJoins.first { $0.id == "join-own-ipad" })
    let sheet = DeviceJoinSheetModel(request: request, machine: fake)

    await sheet.begin()
    await sheet.deny()

    #expect(sheet.phase == .denied)
    #expect(sheet.resultMessage == "Denied.")
    #expect(fake.calls.contains("denyDeviceJoin join-own-ipad"))
    let remaining = try await fake.pendingDeviceJoins()
    #expect(!remaining.contains { $0.id == "join-own-ipad" })
  }

  @Test("Later defers the sheet without approving or denying and suppresses re-opening until reopened @device-roster.AC296201")
  func laterDefersRequest() async throws {
    let onlyRequest = PendingDeviceJoin(
      id: "join-only",
      requesterName: "Dana Whitlock",
      requesterEmail: "dana@acme.dev",
      deviceLabel: "Safari on iPad",
      deviceKind: "browser"
    )
    var world = FakeBackend.World()
    world.pendingDeviceJoins = [onlyRequest]
    let fake = FakeBackend(world)
    let model = isolatedModel(machine: fake)

    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoin?.id == "join-only")

    var laterCalled = false
    let sheet = DeviceJoinSheetModel(request: onlyRequest, machine: fake) {
      laterCalled = true
      model.deferDeviceJoin(onlyRequest)
    }

    sheet.later()
    #expect(laterCalled)
    #expect(model.pendingDeviceJoin == nil)
    #expect(!fake.calls.contains("confirmDeviceJoin join-only"))
    #expect(!fake.calls.contains("denyDeviceJoin join-only"))

    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoin == nil)

    model.openDeviceJoin(id: "join-only")
    #expect(model.pendingDeviceJoin?.id == "join-only")
  }

  @Test("Missing location shows Location unknown and hides map @device-roster.AC296201")
  func missingLocationHidesMap() {
    let fake = FakeBackend.preview()
    let noLocation = PendingDeviceJoin(
      id: "join-no-loc",
      requesterName: "Dana Whitlock",
      requesterEmail: "dana@acme.dev",
      deviceLabel: "Chrome on Linux",
      deviceKind: "browser",
      location: nil
    )
    let sheet = DeviceJoinSheetModel(request: noLocation, machine: fake)

    #expect(sheet.locationText == "Location unknown")
    #expect(!sheet.hasMap)
    #expect(sheet.networkPrefix == nil)
    #expect(sheet.approximateLocationNote == nil)

    let cityWithoutCoords = PendingDeviceJoin(
      id: "join-city-only",
      requesterName: "Dana Whitlock",
      requesterEmail: "dana@acme.dev",
      deviceLabel: "Chrome on Linux",
      deviceKind: "browser",
      location: ApproximateLocation(city: "London", countryCode: "GB", latitude: 0, longitude: 0, networkPrefix: "203.0.113.0/24")
    )
    let citySheet = DeviceJoinSheetModel(request: cityWithoutCoords, machine: fake)
    #expect(citySheet.locationText == "Near London, GB")
    #expect(!citySheet.hasMap)
    #expect(citySheet.networkPrefix == "203.0.113.0/24")
    #expect(citySheet.approximateLocationNote == "Approximate, from the network address.")
  }

  @Test("Claimed request shows Another device is handling this request @device-roster.AC296201")
  func handledByAnotherDevice() async throws {
    let fake = FakeBackend.preview()
    let request = try #require(fake.world.pendingDeviceJoins.first { $0.id == "join-own-ipad" })
    let otherApprover = fake.deviceJoinApprover(id: "other-mac")
    _ = try await otherApprover.beginDeviceJoinApproval(id: request.id)

    let sheet = DeviceJoinSheetModel(request: request, machine: fake)
    await sheet.begin()

    #expect(sheet.phase == .handledByAnotherDevice)
    #expect(sheet.resultMessage == "Another device is handling this request.")
    #expect(!sheet.canApprove)

    let second = try #require(fake.world.pendingDeviceJoins.first { $0.id == "join-member-macbook" })
    let secondSheet = DeviceJoinSheetModel(request: second, machine: fake)
    await secondSheet.begin()
    secondSheet.isCodeConfirmed = true
    try await otherApprover.denyDeviceJoin(id: second.id)
    await secondSheet.approve()

    #expect(secondSheet.phase == .handledByAnotherDevice)
    #expect(secondSheet.resultMessage == "Another device is handling this request.")
  }

  @Test("Done on a request handled by another device does not reopen it while it stays live")
  func handledElsewhereDoneDoesNotReopen() async throws {
    let request = PendingDeviceJoin(
      id: "join-claimed",
      requesterName: "Dana Whitlock",
      requesterEmail: "dana@acme.dev",
      deviceLabel: "Safari on iPad",
      deviceKind: "browser"
    )
    var world = FakeBackend.World()
    world.pendingDeviceJoins = [request]
    let fake = FakeBackend(world)
    _ = try await fake.deviceJoinApprover(id: "other-mac").beginDeviceJoinApproval(id: request.id)
    let model = isolatedModel(machine: fake)

    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoin?.id == "join-claimed")

    let sheet = DeviceJoinSheetModel(request: request, model: model)
    await sheet.begin()
    #expect(sheet.phase == .handledByAnotherDevice)
    model.completeDeviceJoin(request)
    #expect(model.pendingDeviceJoin == nil)

    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoins.contains { $0.id == "join-claimed" })
    #expect(model.pendingDeviceJoin == nil)

    model.openDeviceJoin(id: "join-claimed")
    #expect(model.pendingDeviceJoin?.id == "join-claimed")
  }

  @Test("AppModel surfaces oldest unanswered request and DeviceJoinNotifier notifies once per run and opens sheet on click @device-roster.AC296201")
  func pollingOrderAndNotifier() async {
    let now = FakeBackend.previewNow
    let newer = PendingDeviceJoin(
      id: "join-newer",
      requesterName: "Dana Whitlock",
      requesterEmail: "dana@acme.dev",
      deviceLabel: "Safari on iPad",
      deviceKind: "browser",
      expiresAt: now.addingTimeInterval(600)
    )
    let older = PendingDeviceJoin(
      id: "join-older",
      requesterName: "Sam Ortiz",
      requesterEmail: "sam@acme.dev",
      deviceLabel: "MacBook Pro",
      deviceKind: "daemon",
      expiresAt: now.addingTimeInterval(300)
    )
    let unnamed = PendingDeviceJoin(id: "join-unnamed")

    var world = FakeBackend.World()
    world.pendingDeviceJoins = [newer, older]
    let fake = FakeBackend(world)
    let model = isolatedModel(machine: fake)

    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoin?.id == "join-older")

    var deliveries: [DeviceJoinNotifier.Delivery] = []
    let notifier = DeviceJoinNotifier(
      model: model,
      deliver: { deliveries.append($0) },
      requestAuthorization: {}
    )

    notifier.handle(model.pendingDeviceJoins)
    #expect(deliveries.count == 2)
    #expect(deliveries.map(\.title) == [
      "Sam Ortiz (sam@acme.dev) wants to add MacBook Pro",
      "Dana Whitlock (dana@acme.dev) wants to add Safari on iPad",
    ])
    #expect(deliveries.map(\.identifier) == [
      "device-join-join-older",
      "device-join-join-newer",
    ])

    notifier.handle(model.pendingDeviceJoins)
    #expect(deliveries.count == 2)

    notifier.handle([unnamed])
    #expect(deliveries.count == 3)
    #expect(deliveries[2].title == "Someone wants to add a new device")

    var activated = false
    let handled = DeviceJoinNotifier.handleNotification(
      userInfo: [DeviceJoinNotifier.requestIDKey: "join-newer"],
      model: model,
      activate: { activated = true }
    )
    #expect(handled)
    #expect(activated)
    #expect(model.pendingDeviceJoin?.id == "join-newer")

    model.completeDeviceJoin(newer)
    #expect(model.pendingDeviceJoin == nil)
    #expect(!model.pendingDeviceJoins.contains { $0.id == "join-newer" })
  }

  @Test("DeviceJoinNotifier observes live pendingDeviceJoins updates once started @device-roster.AC296201")
  func notifierObservesLiveUpdates() async throws {
    let first = PendingDeviceJoin(
      id: "join-live-1",
      requesterName: "Dana Whitlock",
      deviceLabel: "Safari on iPad"
    )
    let fake = FakeBackend(FakeBackend.World())
    let model = isolatedModel(machine: fake)

    var deliveries: [DeviceJoinNotifier.Delivery] = []
    var authRequested = false
    let notifier = DeviceJoinNotifier(
      model: model,
      deliver: { deliveries.append($0) },
      requestAuthorization: { authRequested = true }
    )
    notifier.start()
    defer { notifier.stop() }

    #expect(authRequested)
    #expect(deliveries.isEmpty)

    fake.update { $0.pendingDeviceJoins = [first] }
    await model.refreshDeviceJoins()

    for _ in 0..<20 where deliveries.isEmpty {
      try await Task.sleep(for: .milliseconds(10))
    }

    #expect(deliveries.count == 1)
    #expect(deliveries.first?.title == "Dana Whitlock wants to add Safari on iPad")
    #expect(deliveries.first?.requestID == "join-live-1")
  }

  @Test("Background poll and other-user requests do not auto-open or claim the SAS slot without user interaction @device-roster.AC296201")
  func backgroundAndOtherUserRequestsDoNotAutoOpenOrClaim() async throws {
    let own = PendingDeviceJoin(
      id: "join-own",
      requesterName: "Dana Whitlock",
      deviceLabel: "Safari on iPad",
      isOtherUser: false
    )
    let member = PendingDeviceJoin(
      id: "join-member",
      requesterName: "Sam Ortiz",
      deviceLabel: "MacBook Pro",
      isOtherUser: true,
      organizationName: "Acme"
    )
    var world = FakeBackend.World()
    world.pendingDeviceJoins = [member, own]
    let fake = FakeBackend(world)

    let backgroundModel = isolatedModel(machine: fake, isActive: false)
    await backgroundModel.refreshDeviceJoins()
    #expect(backgroundModel.pendingDeviceJoins.map(\.id) == ["join-member", "join-own"])
    #expect(backgroundModel.pendingDeviceJoin == nil)
    #expect(!fake.calls.contains { $0.hasPrefix("beginDeviceJoin") })

    let activeModel = isolatedModel(machine: fake, isActive: true)
    await activeModel.refreshDeviceJoins()
    #expect(activeModel.pendingDeviceJoin?.id == "join-own")
    #expect(!fake.calls.contains { $0.hasPrefix("beginDeviceJoin") })

    let sheetView = DeviceJoinSheet(request: own, model: activeModel)
    #expect(!sheetView.autoBegin)

    var memberOnlyWorld = FakeBackend.World()
    memberOnlyWorld.pendingDeviceJoins = [member]
    let memberFake = FakeBackend(memberOnlyWorld)
    let ownerModel = isolatedModel(machine: memberFake, isActive: true)
    await ownerModel.refreshDeviceJoins()
    #expect(ownerModel.pendingDeviceJoins.map(\.id) == ["join-member"])
    #expect(ownerModel.pendingDeviceJoin == nil)
    #expect(!memberFake.calls.contains { $0.hasPrefix("beginDeviceJoin") })

    ownerModel.openDeviceJoin(id: "join-member")
    #expect(ownerModel.pendingDeviceJoin?.id == "join-member")
    #expect(!memberFake.calls.contains { $0.hasPrefix("beginDeviceJoin") })
  }

  @Test("In-flight begin does not overwrite denied or submitting state when Deny is clicked while loading code")
  func inFlightBeginDoesNotClobberDeny() async {
    actor ControlledMachine: DeviceJoinApprovals {
      private var beginContinuation: CheckedContinuation<String, Error>?
      private var beginStartedContinuation: CheckedContinuation<Void, Never>?
      private var denyContinuation: CheckedContinuation<Void, Error>?
      private var denyStartedContinuation: CheckedContinuation<Void, Never>?
      var suspendDeny = false

      func pendingDeviceJoins() async throws -> [PendingDeviceJoin] { [] }

      func beginDeviceJoinApproval(id: String) async throws -> String {
        try await withCheckedThrowingContinuation { continuation in
          beginContinuation = continuation
          beginStartedContinuation?.resume()
          beginStartedContinuation = nil
        }
      }

      func confirmDeviceJoinApproval(id: String) async throws {}

      func denyDeviceJoin(id: String) async throws {
        if !suspendDeny { return }
        try await withCheckedThrowingContinuation { continuation in
          denyContinuation = continuation
          denyStartedContinuation?.resume()
          denyStartedContinuation = nil
        }
      }

      func waitForBegin() async {
        if beginContinuation != nil { return }
        await withCheckedContinuation { beginStartedContinuation = $0 }
      }

      func waitForDeny() async {
        if denyContinuation != nil { return }
        await withCheckedContinuation { denyStartedContinuation = $0 }
      }

      func finishBegin(_ result: Result<String, Error>) {
        beginContinuation?.resume(with: result)
        beginContinuation = nil
      }

      func finishDeny(_ result: Result<Void, Error>) {
        denyContinuation?.resume(with: result)
        denyContinuation = nil
      }

      func setSuspendDeny(_ value: Bool) {
        suspendDeny = value
      }
    }

    let request = PendingDeviceJoin(
      id: "join-race-1",
      requesterName: "Dana Whitlock",
      deviceLabel: "Safari on iPad"
    )

    // Case 1: Deny completes while begin() is still in flight; begin() then fails.
    let machine1 = ControlledMachine()
    let sheet1 = DeviceJoinSheetModel(request: request, machine: machine1)
    let beginTask1 = Task { await sheet1.begin() }
    await machine1.waitForBegin()
    #expect(sheet1.phase == .loadingCode)

    await sheet1.deny()
    #expect(sheet1.phase == .denied)

    await machine1.finishBegin(.failure(BackendError(.failed, "request canceled")))
    await beginTask1.value
    #expect(sheet1.phase == .denied)
    #expect(sheet1.isTerminal)

    // Case 2: begin() succeeds while deny() is still submitting.
    let machine2 = ControlledMachine()
    await machine2.setSuspendDeny(true)
    let sheet2 = DeviceJoinSheetModel(request: request, machine: machine2)
    let beginTask2 = Task { await sheet2.begin() }
    await machine2.waitForBegin()
    #expect(sheet2.phase == .loadingCode)

    let denyTask2 = Task { await sheet2.deny() }
    await machine2.waitForDeny()
    #expect(sheet2.phase == .submitting)

    await machine2.finishBegin(.success("482917"))
    await beginTask2.value
    #expect(sheet2.phase == .submitting)
    #expect(sheet2.code == nil)

    await machine2.finishDeny(.success(()))
    await denyTask2.value
    #expect(sheet2.phase == .denied)
  }

  @Test("Hostile device labels and requester names are sanitized and capped in sheet and notification")
  func sanitizesAndCapsUntrustedDisplayText() {
    let hostileLabel =
      "  Legit\nFake line\r\u{001B}[31m\u{202E}spoof\u{2028}sep\u{2029}para\u{FFFD}"
      + String(repeating: "x", count: 200)
    let hostileName = "Sam\nOrtiz\u{202E}" + String(repeating: "y", count: 150)
    let request = PendingDeviceJoin(
      id: "join-hostile",
      requesterName: hostileName,
      deviceLabel: hostileLabel,
      deviceKind: "browser"
    )
    let sheet = DeviceJoinSheetModel(request: request, machine: FakeBackend.preview())

    #expect(sheet.displayDeviceLabel.unicodeScalars.count == DeviceJoinSheetModel.displayTextMaxScalars)
    #expect(!sheet.displayDeviceLabel.contains("\n"))
    #expect(!sheet.displayDeviceLabel.contains("\r"))
    #expect(!sheet.displayDeviceLabel.contains("\u{001B}"))
    #expect(!sheet.displayDeviceLabel.contains("\u{202E}"))
    #expect(!sheet.displayDeviceLabel.contains("\u{2028}"))
    #expect(!sheet.displayDeviceLabel.contains("\u{2029}"))
    #expect(!sheet.displayDeviceLabel.contains("\u{FFFD}"))
    #expect(sheet.codePrompt == "Check that \(sheet.displayDeviceLabel) shows the same code.")

    let title = DeviceJoinNotifier.notificationTitle(for: request)
    #expect(!title.contains("\n"))
    #expect(!title.contains("\u{202E}"))
    #expect(!title.contains("\u{001B}"))
    #expect(title == "\(sheet.whoName) wants to add \(sheet.displayDeviceLabel)")
    #expect(sheet.whoName.unicodeScalars.count == DeviceJoinSheetModel.displayTextMaxScalars)

    let controlsOnly = PendingDeviceJoin(id: "join-ctrl", deviceLabel: "\n\u{001B}\u{202E}\u{2028}\u{FFFD}")
    let fallbackSheet = DeviceJoinSheetModel(request: controlsOnly, machine: FakeBackend.preview())
    #expect(fallbackSheet.displayDeviceLabel == "this device")
    #expect(DeviceJoinNotifier.notificationTitle(for: controlsOnly) == "Someone wants to add a new device")
  }

  @Test func theNotificationNamesTheRequesterByEmail() {
    let named = PendingDeviceJoin(
      id: "join-named", requesterName: "Dana Whitlock", requesterEmail: "dana@acme.dev", deviceLabel: "Safari on iPhone")
    let namedTitle = DeviceJoinNotifier.notificationTitle(for: named)
    #expect(namedTitle.contains("Dana Whitlock") && namedTitle.contains("dana@acme.dev"))

    let emailOnly = PendingDeviceJoin(id: "join-email", requesterEmail: "sam@acme.dev", deviceLabel: "Safari on iPhone")
    let emailTitle = DeviceJoinNotifier.notificationTitle(for: emailOnly)
    #expect(emailTitle.contains("sam@acme.dev") && !emailTitle.contains("Someone"))

    let hostile = PendingDeviceJoin(id: "join-hostile-email", requesterEmail: "sam@acme.dev\n\u{202E}", deviceLabel: "Mac")
    let hostileTitle = DeviceJoinNotifier.notificationTitle(for: hostile)
    #expect(!hostileTitle.contains("\n") && !hostileTitle.contains("\u{202E}"))
  }

  @Test("Try again retries the action that failed rather than always calling begin")
  func retryRepeatsFailedAction() async {
    actor FlakyMachine: DeviceJoinApprovals {
      var failNextBegin = false
      var failNextConfirm = false
      var failNextDeny = false
      var log: [String] = []

      func pendingDeviceJoins() async throws -> [PendingDeviceJoin] { [] }

      func beginDeviceJoinApproval(id: String) async throws -> String {
        log.append("begin")
        if failNextBegin {
          failNextBegin = false
          throw BackendError(.failed, "begin failed")
        }
        return "482917"
      }

      func confirmDeviceJoinApproval(id: String) async throws {
        log.append("confirm")
        if failNextConfirm {
          failNextConfirm = false
          throw BackendError(.failed, "confirm failed")
        }
      }

      func denyDeviceJoin(id: String) async throws {
        log.append("deny")
        if failNextDeny {
          failNextDeny = false
          throw BackendError(.failed, "deny failed")
        }
      }

      func setFailures(begin: Bool = false, confirm: Bool = false, deny: Bool = false) {
        failNextBegin = begin
        failNextConfirm = confirm
        failNextDeny = deny
      }

      func calls() -> [String] { log }
    }

    let request = PendingDeviceJoin(id: "join-retry", requesterName: "Dana", deviceLabel: "iPad")

    // Failed deny retries deny without invoking begin.
    let denyMachine = FlakyMachine()
    await denyMachine.setFailures(deny: true)
    let denySheet = DeviceJoinSheetModel(request: request, machine: denyMachine)
    await denySheet.deny()
    #expect(denySheet.failedAction == .deny)
    #expect(denySheet.phase == .failed("deny failed"))
    await denySheet.retry()
    #expect(denySheet.phase == .denied)
    #expect(await denyMachine.calls() == ["deny", "deny"])

    // Failed approve retries confirm without re-invoking begin.
    let approveMachine = FlakyMachine()
    await approveMachine.setFailures(confirm: true)
    let approveSheet = DeviceJoinSheetModel(request: request, machine: approveMachine)
    await approveSheet.begin()
    approveSheet.isCodeConfirmed = true
    await approveSheet.approve()
    #expect(approveSheet.failedAction == .approve)
    #expect(approveSheet.phase == .failed("confirm failed"))
    await approveSheet.retry()
    #expect(approveSheet.phase == .approved(message: "Approved."))
    #expect(await approveMachine.calls() == ["begin", "confirm", "confirm"])

    // Failed begin retries begin.
    let beginMachine = FlakyMachine()
    await beginMachine.setFailures(begin: true)
    let beginSheet = DeviceJoinSheetModel(request: request, machine: beginMachine)
    await beginSheet.begin()
    #expect(beginSheet.failedAction == .begin)
    #expect(beginSheet.phase == .failed("begin failed"))
    await beginSheet.retry()
    #expect(beginSheet.phase == .ready(code: "482917"))
    #expect(await beginMachine.calls() == ["begin", "begin"])
  }

  @Test("Notification click does not replace an in-progress approval sheet and queues it until closed")
  func notificationClickQueuesWhileMidApproval() async {
    let now = FakeBackend.previewNow
    let first = PendingDeviceJoin(
      id: "join-first",
      requesterName: "Dana Whitlock",
      deviceLabel: "Safari on iPad",
      expiresAt: now.addingTimeInterval(300)
    )
    let second = PendingDeviceJoin(
      id: "join-second",
      requesterName: "Sam Ortiz",
      deviceLabel: "MacBook Pro",
      expiresAt: now.addingTimeInterval(600)
    )
    var world = FakeBackend.World()
    world.pendingDeviceJoins = [first, second]
    let fake = FakeBackend(world)
    let model = isolatedModel(machine: fake, isActive: true)

    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoin?.id == "join-first")

    let firstSheet = DeviceJoinSheetModel(request: first, model: model)
    await firstSheet.begin()
    #expect(firstSheet.phase == .ready(code: firstSheet.code ?? ""))
    #expect(model.isDeviceJoinInProgress)

    let handled = DeviceJoinNotifier.handleNotification(
      userInfo: [DeviceJoinNotifier.requestIDKey: "join-second"],
      model: model,
      activate: {}
    )
    #expect(handled)
    #expect(model.pendingDeviceJoin?.id == "join-first")

    firstSheet.isCodeConfirmed = true
    await firstSheet.approve()
    #expect(firstSheet.phase == .approved(message: "Approved."))
    model.completeDeviceJoin(first)

    // Dismissing the first sheet clears pendingDeviceJoin before onDismiss opens the queued one,
    // so RootView's binding setter sees nil and does not defer the queued request.
    #expect(model.pendingDeviceJoin == nil)
    #expect(!model.isDeviceJoinInProgress)
    if let current = model.pendingDeviceJoin {
      model.deferDeviceJoin(current)
    }

    // A background refresh before onDismiss does not steal the slot from the queued request.
    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoin == nil)

    model.openQueuedDeviceJoinIfNeeded()
    #expect(model.pendingDeviceJoin?.id == "join-second")
    #expect(!model.isDeviceJoinInProgress)

    // Same dismissal sequence works for Later while a third request is queued.
    let third = PendingDeviceJoin(
      id: "join-third",
      requesterName: "Alex Rivera",
      deviceLabel: "iPhone",
      expiresAt: now.addingTimeInterval(900)
    )
    fake.update { $0.pendingDeviceJoins.append(third) }
    await model.refreshDeviceJoins()

    let secondSheet = DeviceJoinSheetModel(request: second, model: model)
    await secondSheet.begin()
    #expect(model.isDeviceJoinInProgress)

    _ = DeviceJoinNotifier.handleNotification(
      userInfo: [DeviceJoinNotifier.requestIDKey: "join-third"],
      model: model,
      activate: {}
    )
    #expect(model.pendingDeviceJoin?.id == "join-second")

    secondSheet.later()
    #expect(model.pendingDeviceJoin == nil)
    if let current = model.pendingDeviceJoin {
      model.deferDeviceJoin(current)
    }
    model.openQueuedDeviceJoinIfNeeded()
    #expect(model.pendingDeviceJoin?.id == "join-third")
  }

  @Test("Deactivating or deferring a sheet cancels in-flight begin and blocks stale progress updates")
  func dismissedSheetDoesNotMutateInProgressState() async {
    actor StallingMachine: ThisMachine {
      private var pending: [PendingDeviceJoin]
      private var continuations: [String: [CheckedContinuation<String, Error>]] = [:]
      private var waiters: [String: [CheckedContinuation<Void, Never>]] = [:]
      var cancelledCount = 0

      init(pending: [PendingDeviceJoin]) {
        self.pending = pending
      }

      func pendingDeviceJoins() async throws -> [PendingDeviceJoin] { pending }

      func beginDeviceJoinApproval(id: String) async throws -> String {
        try await withTaskCancellationHandler {
          try await withCheckedThrowingContinuation { continuation in
            continuations[id, default: []].append(continuation)
            for waiter in waiters.removeValue(forKey: id) ?? [] {
              waiter.resume()
            }
          }
        } onCancel: {
          Task { await self.recordCancellation() }
        }
      }

      func confirmDeviceJoinApproval(id: String) async throws {}
      func denyDeviceJoin(id: String) async throws {}
      func viewerDeviceStatus() async throws -> ViewerDeviceStatus { throw BackendError(.offline, "unused") }
      func localViewerDevices() async throws -> [LocalViewerDevice] { [] }
      func approveViewerDevice(id: String, fingerprint: String) async throws {}
      func revokeViewerDevice(id: String) async throws {}
      func recoveryPhraseNeeded() async throws -> Bool { false }
      func refusedMachineLimit() async throws -> Int? { nil }
      func setRecoveryKey(publicKey: Data) async throws {}

      private func recordCancellation() {
        cancelledCount += 1
      }

      func waitForBegin(id: String, count: Int = 1) async {
        while (continuations[id]?.count ?? 0) < count {
          await withCheckedContinuation { waiters[id, default: []].append($0) }
        }
      }

      func resumeBegin(id: String, index: Int = 0, result: Result<String, Error>) {
        guard var list = continuations[id], index < list.count else { return }
        let continuation = list.remove(at: index)
        continuations[id] = list
        continuation.resume(with: result)
      }

      func cancellations() -> Int { cancelledCount }
    }

    let first = PendingDeviceJoin(id: "join-stale-1", requesterName: "Dana", deviceLabel: "iPad")
    let second = PendingDeviceJoin(id: "join-stale-2", requesterName: "Sam", deviceLabel: "MacBook")
    let machine = StallingMachine(pending: [first, second])
    let model = isolatedModel(machine: machine, isActive: true)
    await model.refreshDeviceJoins()
    #expect(model.pendingDeviceJoin?.id == "join-stale-1")

    // Case 1: startBegin() is cancelled on later(), and even a non-cooperative success does not
    // re-mark inProgress after the sheet closes.
    let staleSheet = DeviceJoinSheetModel(request: first, model: model)
    staleSheet.startBegin()
    await machine.waitForBegin(id: first.id)
    #expect(model.isDeviceJoinInProgress)

    staleSheet.later()
    #expect(!model.isDeviceJoinInProgress)
    #expect(model.pendingDeviceJoin == nil)

    await machine.resumeBegin(id: first.id, result: .success("482917"))
    await Task.yield()
    await Task.yield()
    #expect(await machine.cancellations() == 1)
    #expect(!model.isDeviceJoinInProgress)
    #expect(staleSheet.phase == .loadingCode)

    // Case 2: Reopening the same request in a fresh sheet cannot have its in-progress state
    // cleared by a stale model's failure or by a direct stale owner callback.
    model.openDeviceJoin(id: first.id)
    #expect(model.pendingDeviceJoin?.id == first.id)
    let staleBeforeReopen = DeviceJoinSheetModel(request: first, model: model)
    let staleTask = Task { await staleBeforeReopen.begin() }
    await machine.waitForBegin(id: first.id)
    staleBeforeReopen.later()

    model.openDeviceJoin(id: first.id)
    let reopenedSheet = DeviceJoinSheetModel(request: first, model: model)
    let reopenedTask = Task { await reopenedSheet.begin() }
    await machine.waitForBegin(id: first.id, count: 2)
    #expect(model.isDeviceJoinInProgress)

    await machine.resumeBegin(id: first.id, index: 0, result: .failure(BackendError(.failed, "stale failure")))
    await staleTask.value
    model.setDeviceJoinInProgress(false, for: first.id, owner: staleBeforeReopen.instanceID)
    #expect(model.isDeviceJoinInProgress)

    await machine.resumeBegin(id: first.id, index: 0, result: .success("123456"))
    await reopenedTask.value
    #expect(reopenedSheet.phase == .ready(code: "123456"))
    #expect(model.isDeviceJoinInProgress)

    // Case 3: AppModel refuses setDeviceJoinInProgress(true) for a request that is not currently open.
    model.completeDeviceJoin(first)
    #expect(!model.isDeviceJoinInProgress)
    model.setDeviceJoinInProgress(true, for: first.id)
    #expect(!model.isDeviceJoinInProgress)
  }

  @Test("Sheet shows the upgrade message when daemon rejects an unknown roster entry kind")
  func sheetDisplaysUpgradeGuidanceOnUnknownRosterEntryKind() async {
    struct OutdatedDaemonMachine: DeviceJoinApprovals {
      let error: Error
      func pendingDeviceJoins() async throws -> [PendingDeviceJoin] { [] }
      func beginDeviceJoinApproval(id: String) async throws -> String { throw error }
      func confirmDeviceJoinApproval(id: String) async throws { throw error }
      func denyDeviceJoin(id: String) async throws {}
    }

    let upgradeMessage =
      "Upgrade Bossanova on this machine: your device roster uses a newer format. Update Bossanova and restart the daemon."
    let request = PendingDeviceJoin(
      id: "join-upgrade",
      requesterName: "Dana Whitlock",
      deviceLabel: "Safari on iPad",
      deviceKind: "browser"
    )
    let sheet = DeviceJoinSheetModel(
      request: request,
      machine: OutdatedDaemonMachine(error: BackendError(.failed, upgradeMessage))
    )

    await sheet.begin()
    #expect(sheet.phase == .failed(upgradeMessage))
    #expect(sheet.errorMessage == upgradeMessage)
  }
}
