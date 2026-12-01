import Foundation

/// An incremental HTTP/1.1 response parser. Feed it bytes as they arrive; it emits the head once,
/// body bytes as soon as they are complete, and the end of the message. It handles
/// `Content-Length`, chunked transfer encoding, and bodies delimited by the connection closing.
struct HTTP1Parser {
  enum Event: Equatable {
    case head(status: Int, headers: [String: [String]])
    case body(Data)
    case end
  }

  enum ParseError: Error, Equatable {
    case malformedStatusLine
    case malformedChunk
  }

  private enum State {
    case head
    case fixed(remaining: Int)
    case chunkSize
    case chunkData(remaining: Int)
    case chunkDataCRLF
    case trailers
    case untilClose
    case done
  }

  private var state = State.head
  private var buffer = Data()

  var isDone: Bool {
    if case .done = state { return true }
    return false
  }

  /// Parses as much of the buffered input as possible.
  mutating func feed(_ data: Data) throws -> [Event] {
    buffer.append(data)
    var events: [Event] = []
    while true {
      switch state {
      case .head:
        guard let r = buffer.range(of: Data("\r\n\r\n".utf8)) else { return events }
        let head = String(decoding: buffer[buffer.startIndex..<r.lowerBound], as: UTF8.self)
        buffer.removeSubrange(buffer.startIndex..<r.upperBound)
        var lines = head.components(separatedBy: "\r\n")
        let statusLine = lines.removeFirst().split(separator: " ", maxSplits: 2)
        guard statusLine.count >= 2, statusLine[0].hasPrefix("HTTP/1."), let status = Int(statusLine[1]) else {
          throw ParseError.malformedStatusLine
        }
        var headers: [String: [String]] = [:]
        for line in lines {
          guard let colon = line.firstIndex(of: ":") else { continue }
          let name = line[..<colon].trimmingCharacters(in: .whitespaces).lowercased()
          let value = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
          headers[name, default: []].append(value)
        }
        events.append(.head(status: status, headers: headers))
        if headers["transfer-encoding"]?.contains(where: { $0.lowercased().contains("chunked") }) == true {
          state = .chunkSize
        } else if let len = headers["content-length"]?.first.flatMap({ Int($0) }) {
          state = len == 0 ? .done : .fixed(remaining: len)
          if len == 0 { events.append(.end) }
        } else if (100..<200).contains(status) || status == 204 || status == 304 {
          state = .done
          events.append(.end)
        } else {
          state = .untilClose
        }

      case .fixed(let remaining):
        guard !buffer.isEmpty else { return events }
        let n = min(remaining, buffer.count)
        events.append(.body(Data(buffer.prefix(n))))
        buffer.removeFirst(n)
        if n == remaining {
          state = .done
          events.append(.end)
        } else {
          state = .fixed(remaining: remaining - n)
        }

      case .chunkSize:
        guard let r = buffer.range(of: Data("\r\n".utf8)) else { return events }
        let line = String(decoding: buffer[buffer.startIndex..<r.lowerBound], as: UTF8.self)
        buffer.removeSubrange(buffer.startIndex..<r.upperBound)
        let hex = line.split(separator: ";", maxSplits: 1).first.map(String.init) ?? ""
        guard let size = Int(hex.trimmingCharacters(in: .whitespaces), radix: 16) else {
          throw ParseError.malformedChunk
        }
        state = size == 0 ? .trailers : .chunkData(remaining: size)

      case .chunkData(let remaining):
        guard !buffer.isEmpty else { return events }
        let n = min(remaining, buffer.count)
        events.append(.body(Data(buffer.prefix(n))))
        buffer.removeFirst(n)
        state = n == remaining ? .chunkDataCRLF : .chunkData(remaining: remaining - n)

      case .chunkDataCRLF:
        guard buffer.count >= 2 else { return events }
        guard buffer.prefix(2) == Data("\r\n".utf8) else { throw ParseError.malformedChunk }
        buffer.removeFirst(2)
        state = .chunkSize

      case .trailers:
        // Trailer fields end with an empty line; Connect sends none over HTTP/1.1.
        guard let r = buffer.range(of: Data("\r\n".utf8)) else { return events }
        let empty = r.lowerBound == buffer.startIndex
        buffer.removeSubrange(buffer.startIndex..<r.upperBound)
        if empty {
          state = .done
          events.append(.end)
        }

      case .untilClose:
        if !buffer.isEmpty {
          events.append(.body(buffer))
          buffer.removeAll()
        }
        return events

      case .done:
        return events
      }
    }
  }

  /// The connection closed. A close-delimited body ends here; any other unfinished message is
  /// truncated.
  mutating func finish() -> Bool {
    switch state {
    case .untilClose:
      state = .done
      return true
    case .done:
      return true
    default:
      return false
    }
  }
}
