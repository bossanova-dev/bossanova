import BossApp
import BossCore
import Dependencies
import SwiftUI

/// The agent account a session runs on. It starts on Automatic, which leaves the choice to the
/// machine; a chosen account shows how much of its five-hour limit is gone.
struct AccountPill: View {
  /// The chosen account's id on the session's machine; nil is Automatic.
  @Binding var accountID: String?
  let accounts: [AgentAccountInfo]
  let machine: Machine
  @Dependency(\.date.now) var now
  @State private var isShown = false

  var body: some View {
    let account = accounts.first { $0.id == accountID }
    let bar = account?.accountWindows(now: now)?.first
    Button { isShown = true } label: {
      PillLabel(title: account.map { AccountPicker.display($0, machine).name } ?? "Automatic", icon: .user) {
        if let bar {
          UsageTrack(bar: bar).frame(width: 34)
          Text(bar.percent).monospacedDigit().foregroundStyle(Palette.secondary)
        }
      }
    }
    .buttonStyle(.pill)
    .accessibilityLabel("Account, \(account?.label ?? "Automatic")\(bar.map { ", \($0.percent) of its five-hour limit used" } ?? "")")
    .phoneSheet(isPresented: $isShown) { AccountPicker(accountID: $accountID, accounts: accounts, machine: machine) }
  }
}

/// Every account's limits, to choose by. One at its limit says when it can be used again; it can
/// still be chosen, since its limit may lift before the session needs it.
struct AccountPicker: View {
  @Binding var accountID: String?
  let accounts: [AgentAccountInfo]
  let machine: Machine
  @Dependency(\.date.now) var now
  @Environment(\.dismiss) private var dismiss

  static func display(_ a: AgentAccountInfo, _ machine: Machine) -> AccountDisplayRow {
    .local(AccountRow(account: a, machineID: machine.id, machineName: machine.hostname))
  }

  var body: some View {
    SheetFrame(title: "Account") {
      TokenForm {
        Section {
          row(isOn: accountID == nil) { RowWords(title: "Automatic", detail: "Bossanova picks the account") } pick: { accountID = nil }
        }
        Section {
          ForEach(accounts) { a in
            let display = Self.display(a, machine)
            let status = display.status(now: now)
            row(isOn: a.id == accountID) {
              VStack(alignment: .leading, spacing: Scale.sp10) {
                RowWords(title: display.title, detail: status.isActive ? "" : status.text)
                if let windows = a.accountWindows(now: now) {
                  HStack(spacing: Scale.sp16) { ForEach(windows) { UsageMeter(bar: $0) } }
                } else {
                  Text("Usage unavailable").font(Face.mini).foregroundStyle(Palette.tertiary)
                }
              }
              .opacity(a.rateLimitedUntil(now: now) == nil ? 1 : 0.6)
            } pick: { accountID = a.id }
          }
        }
      }
    }
  }

  func row(isOn: Bool, @ViewBuilder words: () -> some View, pick: @escaping () -> Void) -> some View {
    Button {
      pick()
      dismiss()
    } label: {
      HStack(alignment: .top, spacing: Scale.sp10) {
        words().frame(maxWidth: .infinity, alignment: .leading)
        Image(web: .check, size: Scale.iconLg).foregroundStyle(Token.accentTint).opacity(isOn ? 1 : 0)
      }
      .padding(.vertical, Scale.sp4)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }
}
