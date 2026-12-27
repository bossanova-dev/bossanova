import BossClient
import BossCore
import BossCrypto
import Foundation
import Observation
import SwiftUI

/// Setting up a recovery phrase on this Mac: shows a new phrase once, asks for its last group, and
/// sends only the public key to bossd. The first run shows it as a step; later launches show it as
/// a sheet until the roster has a recovery key.
@MainActor
@Observable
public final class RecoveryPhraseSetupModel {
  public enum Phase: Equatable, Sendable {
    case offer
    case show
    case saving
    case done
    case failed(String)
  }

  public private(set) var phase: Phase = .offer
  public var typed = ""
  public private(set) var mismatch = false
  @ObservationIgnored private var phrase: RecoveryPhrase?
  @ObservationIgnored private let machine: any RecoveryPhraseSetup
  @ObservationIgnored private let generate: () throws -> RecoveryPhrase

  public init(machine: any RecoveryPhraseSetup, generate: @escaping () throws -> RecoveryPhrase = RecoveryPhrase.generate) {
    self.machine = machine
    self.generate = generate
  }

  /// The phrase to write down, while it is on screen; nil once saved or abandoned.
  public var shownPhrase: String? { phase == .show ? phrase?.text : nil }

  public func start() {
    do {
      phrase = try generate()
      typed = ""
      mismatch = false
      phase = .show
    } catch {
      phase = .failed("Could not create a recovery phrase.")
    }
  }

  public func confirm() async {
    guard phase == .show, let phrase else { return }
    guard phrase.confirms(typed) else {
      mismatch = true
      return
    }
    phase = .saving
    do {
      try await machine.setRecoveryKey(publicKey: phrase.publicKey)
      phase = .done
    } catch {
      phase = .failed(
        "The recovery key may have changed despite this error. Keep the phrase you wrote down and check with boss devices recovery verify. \(error.localizedDescription)"
      )
    }
    forget()
  }

  /// Drops the phrase, as Later and closing do.
  public func forget() {
    phrase = nil
    typed = ""
  }
}

/// The recovery phrase steps, without buttons to leave: the first run and the sheet add their own.
struct RecoveryPhraseSetupView: View {
  @Bindable var setup: RecoveryPhraseSetupModel

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Set up a recovery phrase").font(.title.bold())
      switch setup.phase {
      case .offer:
        Text(
          "If you lose every device, a recovery phrase is the only way back into your encrypted sessions. It takes a minute."
        )
        .foregroundStyle(Palette.secondary)
        .fixedSize(horizontal: false, vertical: true)
        Button("Set Up Recovery Phrase") { setup.start() }
          .pillButton(.accent, small: true)
          .keyboardShortcut(.defaultAction)
      case .show:
        Text(
          "Write this phrase down and keep it somewhere safe, away from your devices. Anyone with it can add a device. It is shown only once."
        )
        .foregroundStyle(Palette.secondary)
        .fixedSize(horizontal: false, vertical: true)
        Text(setup.shownPhrase ?? "")
          .font(Typography.mono)
          .padding(12)
          .frame(maxWidth: .infinity, alignment: .leading)
          .background(RoundedRectangle(cornerRadius: 8).fill(Palette.secondary.opacity(0.08)))
        Text("Type the last group to confirm you saved it.").foregroundStyle(Palette.secondary)
        HStack {
          TextField("Last group", text: $setup.typed)
            .textFieldStyle(.roundedBorder)
            .font(Typography.mono)
            .frame(width: 160)
            .onSubmit { Task { await setup.confirm() } }
          Button("Confirm") { Task { await setup.confirm() } }
            .pillButton(.accent, small: true)
            .keyboardShortcut(.defaultAction)
        }
        if setup.mismatch {
          Text("That is not the last group. Check what you wrote down and try again.")
            .foregroundStyle(Color.bossDanger)
        }
      case .saving:
        ProgressView().controlSize(.small)
      case .done:
        Label("Recovery phrase set. Keep it safe; you need it only if you lose every device.", web: .check)
          .foregroundStyle(Color.bossSuccess)
      case .failed(let message):
        Text(message).foregroundStyle(Color.bossDanger).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
      }
    }
  }
}

/// The recovery phrase as its own sheet, for launches after the first run while no phrase is set.
struct RecoveryPhraseSheet: View {
  let model: AppModel
  @State var setup: RecoveryPhraseSetupModel
  @Environment(\.dismiss) var dismiss

  init(model: AppModel) {
    self.model = model
    _setup = State(initialValue: RecoveryPhraseSetupModel(machine: model.thisMachine))
  }

  var body: some View {
    VStack(spacing: 0) {
      RecoveryPhraseSetupView(setup: setup)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .padding(32)
      Divider()
      HStack {
        Spacer()
        switch setup.phase {
        case .done, .failed: Button("Close") { close() }.keyboardShortcut(.cancelAction)
        case .saving: EmptyView()
        case .offer, .show: Button("Later") { close() }.keyboardShortcut(.cancelAction)
        }
      }
      .padding(16)
    }
    .frame(width: 560)
  }

  func close() {
    setup.forget()
    dismiss()
  }
}
