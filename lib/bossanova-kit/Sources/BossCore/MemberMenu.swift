import Foundation

extension OrganizationMember {
  /// In the Invited band: pending, or accepted but not yet signed in.
  public var isInvited: Bool { isInvitePending || isInviteAccepted }

  /// An invitation that can still be revoked; an accepted one has nothing left to revoke.
  public var isRevocable: Bool { isInvited && !isInviteAccepted }

  /// What the row shows: a person's name, an invitation's address.
  public var displayName: String { isInvited || name.isEmpty ? email : name }

  /// The caller's own row. A member carries no flag for the caller, so it is matched by the
  /// signed-in email, case-insensitively, as the web matches it.
  public func isCaller(email callerEmail: String) -> Bool {
    !isInvited && !email.isEmpty && email.lowercased() == callerEmail.lowercased()
  }

  /// Active owners; demoting the last one would leave nobody to administer the organization.
  public static func activeOwnerCount(_ members: [OrganizationMember]) -> Int {
    members.filter { !$0.isInvited && $0.isOwner }.count
  }
}

/// A member row's menu, as the web's MemberMenu offers it: owners set roles and remove people or
/// revoke invitations; everyone can copy an email and leave from their own row.
public struct MemberMenu: Equatable, Sendable {
  /// One of the role items: the role, whether the member holds it, and why it cannot be picked.
  public struct Role: Equatable, Sendable {
    public var isOwner: Bool
    public var isCurrent: Bool
    public var refusal: String?

    public var title: String { isOwner ? "Owner" : "Member" }
  }

  /// The way out of the organization the row offers, if any.
  public enum Exit: Equatable, Sendable {
    case leave, remove, revoke

    /// The item's words, as the web's, in a Mac menu's title case.
    public func title(organization: String) -> String {
      switch self {
      case .leave: "Leave \(organization)…"
      case .remove: "Remove from \(organization)…"
      case .revoke: "Revoke Invitation"
      }
    }
  }

  public static let lastOwner = "An organization needs at least one owner"
  public static let ownRole = "Another owner changes your role"

  /// Empty unless the caller owns the organization and the row is a member, not an invitation.
  public var roles: [Role]
  public var exit: Exit?

  /// - Parameters:
  ///   - canManage: the caller owns the organization.
  ///   - canLeave: false for a personal organization, which nobody can leave.
  public init(member: OrganizationMember, isCaller: Bool, canManage: Bool, canLeave: Bool, ownerCount: Int) {
    roles =
      canManage && !member.isInvited
      ? [true, false].map { owner in
        let isCurrent = member.isOwner == owner
        return Role(isOwner: owner, isCurrent: isCurrent, refusal: isCurrent ? nil : Self.refusal(member, toOwner: owner, isCaller: isCaller, ownerCount: ownerCount))
      } : []
    if isCaller {
      exit = canLeave ? .leave : nil
    } else if canManage && !member.isInviteAccepted {
      exit = member.isInvited ? .revoke : .remove
    } else {
      exit = nil
    }
  }

  /// Why a role cannot be picked, if it cannot: the server refuses both.
  static func refusal(_ member: OrganizationMember, toOwner: Bool, isCaller: Bool, ownerCount: Int) -> String? {
    if isCaller { return ownRole }
    return !toOwner && member.isOwner && ownerCount < 2 ? lastOwner : nil
  }
}
