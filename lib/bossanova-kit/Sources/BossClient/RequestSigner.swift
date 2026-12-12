import BossCrypto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
#if canImport(Security)
import Security
#endif

public enum RequestSignerError: Error, Equatable, Sendable, LocalizedError {
  case invalidNonceLength(Int)
  case randomGenerationFailed

  public var errorDescription: String? {
    switch self {
    case .invalidNonceLength(let count):
      "Request signature nonce must be \(DeviceSignature.nonceSize) bytes (got \(count))."
    case .randomGenerationFailed:
      "Could not generate random bytes for a request signature nonce."
    }
  }
}

/// Connect interceptor that signs every unary and streaming cloud request with this device's
/// origin-bound Ed25519 signature (`Bossanova-Device-*` headers).
///
/// Unary calls are signed in `handleUnaryRawRequest` over `SHA256(serializedBody)`.
/// Streaming calls are signed in `handleStreamStart` with an empty `bodySHA256`, matching bosso's
/// `DeviceAuthenticator` (`services/bosso/api/auth/device.go`).
public final class RequestSigner: UnaryInterceptor, StreamInterceptor, Sendable {
  let keys: DeviceKeys
  let originResult: Result<String, Error>
  let now: @Sendable () -> Date
  let nonceGenerator: @Sendable () throws -> Data

  public init(
    origin: String,
    keys: DeviceKeys,
    now: @escaping @Sendable () -> Date = Date.init,
    nonceGenerator: @escaping @Sendable () throws -> Data = RequestSigner.generateNonce
  ) {
    self.keys = keys
    self.originResult = Result { try DeviceSignature.canonicalOrigin(origin) }
    self.now = now
    self.nonceGenerator = nonceGenerator
  }

  public convenience init(
    orchestratorURL: URL,
    keys: DeviceKeys,
    now: @escaping @Sendable () -> Date = Date.init,
    nonceGenerator: @escaping @Sendable () throws -> Data = RequestSigner.generateNonce
  ) {
    self.init(
      origin: orchestratorURL.absoluteString,
      keys: keys,
      now: now,
      nonceGenerator: nonceGenerator
    )
  }

  public static func factory(
    orchestratorURL: URL,
    keys: DeviceKeys,
    now: @escaping @Sendable () -> Date = Date.init,
    nonceGenerator: @escaping @Sendable () throws -> Data = RequestSigner.generateNonce
  ) -> InterceptorFactory {
    let signer = RequestSigner(
      orchestratorURL: orchestratorURL,
      keys: keys,
      now: now,
      nonceGenerator: nonceGenerator
    )
    return InterceptorFactory { _ in signer }
  }

  @Sendable
  public func handleUnaryRawRequest(
    _ request: HTTPRequest<Data?>,
    proceed: @escaping @Sendable (Result<HTTPRequest<Data?>, ConnectError>) -> Void
  ) {
    let bodySHA256 = Data(SHA256.hash(data: request.message ?? Data()))
    proceed(sign(request, bodySHA256: bodySHA256))
  }

  @Sendable
  public func handleStreamStart(
    _ request: HTTPRequest<Void>,
    proceed: @escaping @Sendable (Result<HTTPRequest<Void>, ConnectError>) -> Void
  ) {
    proceed(sign(request, bodySHA256: Data()))
  }

  private func sign<T: Sendable>(
    _ request: HTTPRequest<T>,
    bodySHA256: Data
  ) -> Result<HTTPRequest<T>, ConnectError> {
    do {
      let origin = try originResult.get()
      let nonce = try nonceGenerator()
      guard nonce.count == DeviceSignature.nonceSize else {
        throw RequestSignerError.invalidNonceLength(nonce.count)
      }
      let signedAt = Int64(floor(now().timeIntervalSince1970))
      let statement = DeviceSignature.Request(
        origin: origin,
        method: request.method.rawValue,
        procedure: Self.procedure(from: request.url),
        bodySHA256: bodySHA256,
        deviceID: keys.deviceID,
        signedAt: signedAt,
        nonce: nonce
      )
      let signature = try keys.sign(DeviceSignature.message(statement))
      var headers = request.headers
      for (name, value) in DeviceSignature.headers(for: statement, signature: signature) {
        headers[name] = [value]
      }
      return .success(
        HTTPRequest(
          url: request.url,
          headers: headers,
          message: request.message,
          method: request.method,
          trailers: request.trailers,
          idempotencyLevel: request.idempotencyLevel
        )
      )
    } catch let error as ConnectError {
      return .failure(error)
    } catch {
      return .failure(
        ConnectError(code: .internalError, message: error.localizedDescription, exception: error)
      )
    }
  }

  private static func procedure(from url: URL) -> String {
    guard let components = URLComponents(url: url, resolvingAgainstBaseURL: true) else {
      let path = url.path(percentEncoded: true)
      if let query = url.query(percentEncoded: true), !query.isEmpty {
        return "\(path)?\(query)"
      }
      return path
    }
    var result = components.percentEncodedPath
    if let query = components.percentEncodedQuery, !query.isEmpty {
      result += "?\(query)"
    }
    return result
  }

  public static func generateNonce() throws -> Data {
    #if canImport(Security)
    var bytes = Data(count: DeviceSignature.nonceSize)
    let status = bytes.withUnsafeMutableBytes { ptr in
      SecRandomCopyBytes(kSecRandomDefault, DeviceSignature.nonceSize, ptr.baseAddress!)
    }
    guard status == errSecSuccess else {
      throw RequestSignerError.randomGenerationFailed
    }
    return bytes
    #else
    var rng = SystemRandomNumberGenerator()
    var bytes = Data(capacity: DeviceSignature.nonceSize)
    for _ in 0..<DeviceSignature.nonceSize {
      bytes.append(UInt8.random(in: 0...255, using: &rng))
    }
    return bytes
    #endif
  }
}
