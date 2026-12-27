import BossClient
import BossCore
import Foundation

extension BossBackend {
  /// Every machine's agent accounts, and a line for each machine that could not be read. Throws
  /// only when cancelled.
  public func accountRows(on machines: [Machine], refresh: Bool = false) async throws -> (rows: [AccountRow], errors: [String]) {
    var rows: [AccountRow] = []
    var errors: [String] = []
    for m in machines {
      do {
        rows += try await agentAccounts(machineID: m.id, refresh: refresh).map { AccountRow(account: $0, machineID: m.id, machineName: m.hostname) }
      } catch is CancellationError {
        throw CancellationError()
      } catch { errors.append("\(m.hostname): \(error.localizedDescription)") }
    }
    return (rows, errors)
  }
}
