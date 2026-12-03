import Testing

@testable import BossCore

// Which of the web's member menu items (services/web/src/features/organizations/components/
// MemberMenu.tsx) a row offers, for an owner and for a member.
@Suite struct MemberMenuTests {
  let owner = OrganizationMember(id: "u1", name: "Dave", email: "dave@acme.dev", isOwner: true, userID: "u1")
  let member = OrganizationMember(id: "u2", name: "Emi", email: "emi@acme.dev", userID: "u2")
  let invited = OrganizationMember(id: "i1", name: "", email: "sam@acme.dev", isInvitePending: true, invitationID: "i1")
  let accepted = OrganizationMember(id: "i2", name: "", email: "lee@acme.dev", isInviteAccepted: true, invitationID: "i2")

  func menu(_ m: OrganizationMember, caller: String = "dave@acme.dev", canManage: Bool = true, canLeave: Bool = true, owners: Int = 1)
    -> MemberMenu
  {
    MemberMenu(member: m, isCaller: m.isCaller(email: caller), canManage: canManage, canLeave: canLeave, ownerCount: owners)
  }

  @Test func anOwnerRevokesAPendingInvitationAndSetsNoRoleOnIt() {
    let m = menu(invited)
    #expect(m.exit == .revoke)
    #expect(m.roles.isEmpty)
    #expect(MemberMenu.Exit.revoke.title(organization: "Acme") == "Revoke Invitation")
  }

  @Test func anAcceptedInvitationHasNothingLeftToRevokeOrRemove() {
    #expect(menu(accepted).exit == nil)
    #expect(!accepted.isRevocable)
    #expect(accepted.isInvited)
  }

  @Test func anOwnerSetsAnotherMembersRoleAndRemovesThem() {
    let m = menu(member, owners: 2)
    #expect(m.exit == .remove)
    #expect(m.roles.map(\.title) == ["Owner", "Member"])
    #expect(m.roles.map(\.isCurrent) == [false, true])
    #expect(m.roles.allSatisfy { $0.refusal == nil })
    #expect(MemberMenu.Exit.remove.title(organization: "Acme") == "Remove from Acme…")
  }

  @Test func theLastOwnerCannotBeMadeAMember() {
    let other = OrganizationMember(id: "u3", name: "Kai", email: "kai@acme.dev", isOwner: true)
    #expect(menu(other, owners: 1).roles.first { !$0.isOwner }?.refusal == MemberMenu.lastOwner)
    #expect(menu(other, owners: 2).roles.first { !$0.isOwner }?.refusal == nil)
  }

  @Test func theCallersOwnRowLeavesAndAnotherOwnerChangesItsRole() {
    let m = menu(owner, caller: "DAVE@acme.dev", owners: 2)
    #expect(m.exit == .leave)
    #expect(m.roles.first { !$0.isCurrent }?.refusal == MemberMenu.ownRole)
    #expect(menu(owner, canLeave: false).exit == nil)
    #expect(MemberMenu.Exit.leave.title(organization: "Acme") == "Leave Acme…")
  }

  @Test func aMemberOnlyCopiesAnEmailOnAnotherRow() {
    #expect(menu(invited, canManage: false) == MemberMenu(member: invited, isCaller: false, canManage: false, canLeave: true, ownerCount: 1))
    #expect(menu(invited, canManage: false).exit == nil)
    #expect(menu(member, canManage: false).exit == nil)
    #expect(menu(member, canManage: false).roles.isEmpty)
  }

  @Test func anInvitationIsNeverTheCaller() {
    #expect(!OrganizationMember(id: "i", name: "", email: "dave@acme.dev", isInvitePending: true).isCaller(email: "dave@acme.dev"))
    #expect(OrganizationMember.activeOwnerCount([owner, member, invited, OrganizationMember(id: "x", name: "", email: "x", isOwner: true, isInvitePending: true)]) == 1)
  }
}
