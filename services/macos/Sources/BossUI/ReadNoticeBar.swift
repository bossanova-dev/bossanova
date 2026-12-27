import BossApp
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// The web's ConnectionNotice on the sessions page: while reads fail behind the rows on screen,
/// the connection in the menu bar line's words and tone, then Try again.
struct ReadNoticeBar: View {
  let model: AppModel

  var body: some View {
    let notice = model.sessionsNotice
    if notice.stage != .hidden {
      let state = model.sessionsConnection
      HStack(spacing: Scale.sp12) {
        ConnectionLine(state: state, text: notice.text(state))
        if notice.stage == .retry {
          Button("Try again") { model.router.readAgain() }.linkButton()
        }
        Spacer(minLength: 0)
      }
      .padding(.horizontal, Scale.sp16)
      .padding(.bottom, Scale.sp12)
    }
  }
}

/// Over this Mac's sessions, when the cloud sign-in ended by itself: why other machines are gone,
/// and the way back. It shows the code to approve, since signing in finishes in the browser.
struct SignInExpiredLine: View {
  let account: AccountModel
  let cloud: CloudEnvironment

  var body: some View {
    HStack(spacing: Scale.sp12) {
      if case .waiting(let code, _) = account.state {
        Text("Approve code \(code) in your browser to finish signing in.")
        Button("Cancel") { account.cancel() }.linkButton()
      } else {
        Text(account.error ?? "Your Bossanova Cloud sign-in expired, so these are this Mac’s sessions.")
        Button("Sign in") { account.signIn(cloud) }.linkButton()
        Button("Dismiss") { account.expiredSignIn = nil }.linkButton()
      }
      Spacer(minLength: 0)
    }
    .font(.system(size: Scale.fsSmall))
    .foregroundStyle(Palette.secondary)
    .padding(.horizontal, Scale.sp16)
    .padding(.bottom, Scale.sp12)
  }
}

/// One quiet line above listed sessions, for machines that went offline within the past day.
struct OfflineLine: View {
  let model: AppModel
  let offline: OfflineMachines
  @Dependency(\.date.now) var now

  /// The clock is read only when there is a machine to word.
  var line: String? {
    offline.machines.isEmpty
      ? nil
      : offline.line(isFiltered: model.isFiltered, isNoticeShown: model.sessionsNotice.stage != .hidden, now: now)
  }

  var body: some View {
    if line != nil {
      // Reworded as the time passes.
      TimelineView(.periodic(from: .now, by: 30)) { _ in
        Text(line ?? "")
          .font(.system(size: Scale.fsSmall))
          .foregroundStyle(Palette.secondary)
          .frame(maxWidth: .infinity, alignment: .leading)
          .padding(.horizontal, Scale.sp16)
          .padding(.bottom, Scale.sp12)
      }
    }
  }
}
