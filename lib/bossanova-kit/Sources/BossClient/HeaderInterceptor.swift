import Connect
import Foundation

/// Adds headers to every unary and streaming request. The values come from an async provider, so
/// a backend can refresh an access token before a call goes out. A header the call sets itself wins.
public final class HeaderInterceptor: UnaryInterceptor, StreamInterceptor, Sendable {
  public typealias Provider = @Sendable () async throws -> [String: String]
  let provider: Provider

  public init(_ provider: @escaping Provider) {
    self.provider = provider
  }

  public static func factory(_ provider: @escaping Provider) -> InterceptorFactory {
    InterceptorFactory { _ in HeaderInterceptor(provider) }
  }

  private func apply<T>(
    _ request: HTTPRequest<T>, _ proceed: @escaping @Sendable (Result<HTTPRequest<T>, ConnectError>) -> Void
  ) where T: Sendable {
    let provider = self.provider
    Task {
      do {
        var headers = request.headers
        for (name, value) in try await provider() where headers[name] == nil { headers[name] = [value] }
        proceed(
          .success(
            HTTPRequest(
              url: request.url, headers: headers, message: request.message, method: request.method,
              trailers: request.trailers, idempotencyLevel: request.idempotencyLevel)))
      } catch let e as ConnectError {
        proceed(.failure(e))
      } catch let e where EnrolledDeviceCustody.isTransientTransportError(e) {
        // The request waits on these headers, so nothing of it has left.
        let unsent = BackendError(.offline, e.localizedDescription, neverLeft: true)
        proceed(.failure(ConnectError(code: .unavailable, message: unsent.message, exception: unsent)))
      } catch {
        proceed(.failure(ConnectError(code: .unauthenticated, message: error.localizedDescription, exception: error)))
      }
    }
  }

  @Sendable
  public func handleUnaryRequest<Message: ProtobufMessage>(
    _ request: HTTPRequest<Message>,
    proceed: @escaping @Sendable (Result<HTTPRequest<Message>, ConnectError>) -> Void
  ) {
    apply(request, proceed)
  }

  @Sendable
  public func handleStreamStart(
    _ request: HTTPRequest<Void>,
    proceed: @escaping @Sendable (Result<HTTPRequest<Void>, ConnectError>) -> Void
  ) {
    apply(request, proceed)
  }
}
