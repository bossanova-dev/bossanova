import Testing

@testable import BossCore

struct FreePlanTests {
  let plan = FreePlan(
    maxComputers: 1, maxDevices: 1,
    computers: [.init(id: "a", name: "studio-mac", isIncluded: true), .init(id: "b", name: "build-box", isIncluded: false)])

  @Test func saysWhatFreeCovers() {
    #expect(plan.covers == "One computer, and one phone or browser")
    #expect(plan.devicesTitle == "Free covers one phone or browser")
    #expect(FreePlan(maxComputers: 3, maxDevices: 2).covers == "3 computers, and 2 phones and browsers")
    #expect(FreePlan(maxComputers: 2, maxDevices: 0).covers == "2 computers, and any phone or browser")
  }

  @Test("The notice names the computer that is not shown @billing.AC564302") func namesTheComputerThatIsNotShown() {
    #expect(plan.leftOutNote == "Free now covers one computer. You see studio-mac here. build-box keeps working, but isn’t shown.")
    // Somebody with a seat elsewhere has no limit.
    #expect(FreePlan(maxComputers: 0, maxDevices: 0, computers: plan.computers).leftOutNote == nil)
  }

  @Test("A Mac without a place names the holder and no command @billing.AC564303") func theRefusalNamesTheHolderAndNoCommand() {
    #expect(
      FreePlanRefusal(maxComputers: 1, holder: "studio-mac").detail
        == "Free covers one computer, and studio-mac has the place. Your agents on both keep working.")
    #expect(
      FreePlanRefusal(maxComputers: 2).detail
        == "Free covers 2 computers, and others have the places. Your agents on all of them keep working.")
  }
}
