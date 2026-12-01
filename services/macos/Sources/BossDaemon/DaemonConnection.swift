import BossClient
import BossProto
import Connect
import Foundation

/// Where bossd listens and how to authenticate to it, resolved the way the CLI resolves it:
/// `BOSS_SOCKET`, then `socket_path` or `app_data_dir` in settings.json, then the default app data
/// directory. The token is the `bossd.token` file next to the socket.
public struct DaemonEndpoint: Sendable, Equatable {
  public var socketPath: String

  public init(socketPath: String) {
    self.socketPath = socketPath
  }

  public static var defaultAppDataDir: URL {
    FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent("Library/Application Support/bossanova", isDirectory: true)
  }

  public static func resolve(environment env: [String: String] = ProcessInfo.processInfo.environment) -> DaemonEndpoint {
    if let s = env["BOSS_SOCKET"], !s.isEmpty { return DaemonEndpoint(socketPath: s) }
    let settingsPath = env["BOSS_SETTINGS_PATH"].flatMap { $0.isEmpty ? nil : $0 }
      ?? defaultAppDataDir.appendingPathComponent("settings.json").path
    struct Settings: Decodable {
      var socket_path: String?
      var app_data_dir: String?
    }
    if let data = FileManager.default.contents(atPath: settingsPath),
      let s = try? JSONDecoder().decode(Settings.self, from: data)
    {
      if let p = s.socket_path, !p.isEmpty { return DaemonEndpoint(socketPath: p) }
      if let d = s.app_data_dir, !d.isEmpty {
        return DaemonEndpoint(socketPath: URL(fileURLWithPath: d).appendingPathComponent("bossd.sock").path)
      }
    }
    return DaemonEndpoint(socketPath: defaultAppDataDir.appendingPathComponent("bossd.sock").path)
  }

  public var tokenPath: String {
    URL(fileURLWithPath: socketPath).deletingLastPathComponent().appendingPathComponent("bossd.token").path
  }

  /// The daemon's 64-hex-character socket token, or nil when the file is missing or malformed.
  public func readToken() -> String? {
    guard let data = FileManager.default.contents(atPath: tokenPath) else { return nil }
    let t = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    guard t.count == 64, t.allSatisfy({ $0.isHexDigit }) else { return nil }
    return t
  }

  public var socketExists: Bool { FileManager.default.fileExists(atPath: socketPath) }

  /// A DaemonService client over this socket. The token is re-read on every call, so a restarted
  /// daemon with a new token keeps working.
  public func client() -> Bossanova_V1_DaemonServiceClient {
    let endpoint = self
    let config = ProtocolClientConfig(
      host: "http://localhost",
      networkProtocol: .connect,
      codec: ProtoCodec(),
      interceptors: [
        HeaderInterceptor.factory {
          guard let token = endpoint.readToken() else {
            throw ConnectError(
              code: .unauthenticated,
              message: "bossd's socket token is missing; start the daemon or check \(endpoint.tokenPath)")
          }
          return ["Authorization": "Bearer \(token)"]
        }
      ])
    return Bossanova_V1_DaemonServiceClient(
      client: ProtocolClient(httpClient: UnixSocketHTTPClient(socketPath: socketPath), config: config))
  }
}
