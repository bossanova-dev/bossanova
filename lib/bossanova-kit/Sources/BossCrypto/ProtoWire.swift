import Foundation

/// Errors thrown while decoding protobuf wire bytes.
public enum ProtoWireError: Error, Equatable, Sendable {
  case truncatedVarint
  case varintOverflow
  case invalidFieldNumber
  case unsupportedWireType(UInt8)
  case truncatedPayload
  case invalidUTF8
  case recursionLimitExceeded
}

/// Supported protobuf wire types (varint, 64-bit, length-delimited, groups, 32-bit).
public enum ProtoWireType: UInt8, Equatable, Hashable, Sendable {
  case varint = 0
  case fixed64 = 1
  case lengthDelimited = 2
  case startGroup = 3
  case endGroup = 4
  case fixed32 = 5
}

/// Raw value of a single decoded protobuf wire field.
public enum ProtoWireValue: Equatable, Hashable, Sendable {
  case varint(UInt64)
  case fixed64(UInt64)
  case lengthDelimited(Data)
  case group(Data)
  case fixed32(UInt32)

  public var wireType: ProtoWireType {
    switch self {
    case .varint: return .varint
    case .fixed64: return .fixed64
    case .lengthDelimited: return .lengthDelimited
    case .group: return .startGroup
    case .fixed32: return .fixed32
    }
  }
}

/// One field occurrence on the protobuf wire.
public struct ProtoWireField: Equatable, Hashable, Sendable {
  public var number: UInt32
  public var value: ProtoWireValue

  public init(number: UInt32, value: ProtoWireValue) {
    self.number = number
    self.value = value
  }
}

/// Small, portable protobuf wire reader supporting wire types 0, 1, 2, 3/4 (balanced groups) and 5.
public struct ProtoWireReader: Sendable {
  private static let maxFieldNumber: UInt64 = (1 << 29) - 1
  private static let maxGroupDepth = 100

  private let data: Data
  private var offset: Data.Index
  private let end: Data.Index

  public init(_ data: Data) {
    self.data = data
    self.offset = data.startIndex
    self.end = data.endIndex
  }

  public var isAtEnd: Bool {
    offset >= end
  }

  public var remainingCount: Int {
    end - offset
  }

  /// Reads an unsigned base-128 varint (at most 10 bytes, fitting in `UInt64`).
  public mutating func readVarint() throws -> UInt64 {
    var result: UInt64 = 0
    var shift: UInt64 = 0
    while true {
      guard offset < end else {
        throw ProtoWireError.truncatedVarint
      }
      let byte = data[offset]
      offset += 1
      if shift == 63 {
        guard (byte & 0x80) == 0 else {
          throw ProtoWireError.varintOverflow
        }
        result |= UInt64(byte & 0x01) << 63
        return result
      }
      result |= UInt64(byte & 0x7F) << shift
      if (byte & 0x80) == 0 {
        return result
      }
      shift += 7
    }
  }

  /// Reads a 4-byte little-endian fixed32 value.
  public mutating func readFixed32() throws -> UInt32 {
    guard remainingCount >= 4 else {
      throw ProtoWireError.truncatedPayload
    }
    let b0 = UInt32(data[offset])
    let b1 = UInt32(data[offset + 1]) << 8
    let b2 = UInt32(data[offset + 2]) << 16
    let b3 = UInt32(data[offset + 3]) << 24
    offset += 4
    return b0 | b1 | b2 | b3
  }

  /// Reads an 8-byte little-endian fixed64 value.
  public mutating func readFixed64() throws -> UInt64 {
    guard remainingCount >= 8 else {
      throw ProtoWireError.truncatedPayload
    }
    var value: UInt64 = 0
    for i in 0..<8 {
      value |= UInt64(data[offset + i]) << UInt64(i * 8)
    }
    offset += 8
    return value
  }

  /// Reads a varint-length-prefixed byte slice.
  public mutating func readLengthDelimited() throws -> Data {
    let rawLength = try readVarint()
    guard rawLength <= UInt64(remainingCount) else {
      throw ProtoWireError.truncatedPayload
    }
    let length = Int(rawLength)
    let slice = Data(data[offset..<(offset + length)])
    offset += length
    return slice
  }

  /// Reads the next tag + value pair, or `nil` at end of buffer.
  public mutating func readField() throws -> ProtoWireField? {
    guard !isAtEnd else {
      return nil
    }
    let tag = try readVarint()
    let fieldNumber = tag >> 3
    let wireRaw = UInt8(tag & 0x07)
    guard fieldNumber >= 1, fieldNumber <= Self.maxFieldNumber else {
      throw ProtoWireError.invalidFieldNumber
    }
    guard let wireType = ProtoWireType(rawValue: wireRaw) else {
      throw ProtoWireError.unsupportedWireType(wireRaw)
    }
    let value: ProtoWireValue
    switch wireType {
    case .varint:
      value = .varint(try readVarint())
    case .fixed64:
      value = .fixed64(try readFixed64())
    case .lengthDelimited:
      value = .lengthDelimited(try readLengthDelimited())
    case .startGroup:
      value = .group(try readGroup(fieldNumber: UInt32(fieldNumber)))
    case .endGroup:
      throw ProtoWireError.unsupportedWireType(wireRaw)
    case .fixed32:
      value = .fixed32(try readFixed32())
    }
    return ProtoWireField(number: UInt32(fieldNumber), value: value)
  }

  private mutating func readGroup(fieldNumber: UInt32) throws -> Data {
    var stack: [UInt32] = [fieldNumber]
    let bodyStart = offset
    while true {
      let tagStart = offset
      guard !isAtEnd else {
        throw ProtoWireError.truncatedPayload
      }
      let tag = try readVarint()
      let num = tag >> 3
      let wireRaw = UInt8(tag & 0x07)
      guard num >= 1, num <= Self.maxFieldNumber else {
        throw ProtoWireError.invalidFieldNumber
      }
      let num32 = UInt32(num)
      switch wireRaw {
      case ProtoWireType.varint.rawValue:
        _ = try readVarint()
      case ProtoWireType.fixed64.rawValue:
        _ = try readFixed64()
      case ProtoWireType.lengthDelimited.rawValue:
        _ = try readLengthDelimited()
      case ProtoWireType.startGroup.rawValue:
        guard stack.count < Self.maxGroupDepth else {
          throw ProtoWireError.recursionLimitExceeded
        }
        stack.append(num32)
      case ProtoWireType.endGroup.rawValue:
        guard stack.last == num32 else {
          throw ProtoWireError.unsupportedWireType(wireRaw)
        }
        stack.removeLast()
        if stack.isEmpty {
          return Data(data[bodyStart..<tagStart])
        }
      case ProtoWireType.fixed32.rawValue:
        _ = try readFixed32()
      default:
        throw ProtoWireError.unsupportedWireType(wireRaw)
      }
    }
  }

  /// Decodes all wire fields from `data` in wire order.
  public static func decodeFields(_ data: Data) throws -> [ProtoWireField] {
    var reader = ProtoWireReader(data)
    var fields: [ProtoWireField] = []
    while let field = try reader.readField() {
      fields.append(field)
    }
    return fields
  }

  /// Decodes a packed repeated varint buffer.
  public static func decodePackedVarints(_ data: Data) throws -> [UInt64] {
    var reader = ProtoWireReader(data)
    var values: [UInt64] = []
    while !reader.isAtEnd {
      values.append(try reader.readVarint())
    }
    return values
  }

  /// Decodes a packed repeated fixed32 buffer.
  public static func decodePackedFixed32(_ data: Data) throws -> [UInt32] {
    var reader = ProtoWireReader(data)
    var values: [UInt32] = []
    while !reader.isAtEnd {
      values.append(try reader.readFixed32())
    }
    return values
  }

  /// Decodes a packed repeated fixed64 buffer.
  public static func decodePackedFixed64(_ data: Data) throws -> [UInt64] {
    var reader = ProtoWireReader(data)
    var values: [UInt64] = []
    while !reader.isAtEnd {
      values.append(try reader.readFixed64())
    }
    return values
  }
}

/// Small, portable protobuf wire writer matching `ProtoWireReader`.
public struct ProtoWireWriter: Sendable {
  public private(set) var data = Data()

  public init() {}

  public mutating func writeVarint(_ value: UInt64) {
    var v = value
    while v >= 0x80 {
      data.append(UInt8((v & 0x7F) | 0x80))
      v >>= 7
    }
    data.append(UInt8(v))
  }

  public mutating func writeFixed32(_ value: UInt32) {
    var le = value.littleEndian
    Swift.withUnsafeBytes(of: &le) { data.append(contentsOf: $0) }
  }

  public mutating func writeFixed64(_ value: UInt64) {
    var le = value.littleEndian
    Swift.withUnsafeBytes(of: &le) { data.append(contentsOf: $0) }
  }

  public mutating func writeTag(fieldNumber: UInt32, wireType: ProtoWireType) {
    writeVarint((UInt64(fieldNumber) << 3) | UInt64(wireType.rawValue))
  }

  public mutating func writeField(_ field: ProtoWireField) {
    writeTag(fieldNumber: field.number, wireType: field.value.wireType)
    switch field.value {
    case .varint(let v):
      writeVarint(v)
    case .fixed64(let v):
      writeFixed64(v)
    case .lengthDelimited(let bytes):
      writeVarint(UInt64(bytes.count))
      data.append(bytes)
    case .group(let inner):
      data.append(inner)
      writeTag(fieldNumber: field.number, wireType: .endGroup)
    case .fixed32(let v):
      writeFixed32(v)
    }
  }

  public mutating func writeFields(_ fields: [ProtoWireField]) {
    for field in fields {
      writeField(field)
    }
  }

  public mutating func writeVarintField(_ number: UInt32, _ value: UInt64) {
    writeField(ProtoWireField(number: number, value: .varint(value)))
  }

  public mutating func writeInt32Field(_ number: UInt32, _ value: Int32) {
    writeVarintField(number, UInt64(bitPattern: Int64(value)))
  }

  public mutating func writeInt64Field(_ number: UInt32, _ value: Int64) {
    writeVarintField(number, UInt64(bitPattern: value))
  }

  public mutating func writeUInt32Field(_ number: UInt32, _ value: UInt32) {
    writeVarintField(number, UInt64(value))
  }

  public mutating func writeBoolField(_ number: UInt32, _ value: Bool) {
    writeVarintField(number, value ? 1 : 0)
  }

  public mutating func writeFixed64Field(_ number: UInt32, _ value: UInt64) {
    writeField(ProtoWireField(number: number, value: .fixed64(value)))
  }

  public mutating func writeFixed32Field(_ number: UInt32, _ value: UInt32) {
    writeField(ProtoWireField(number: number, value: .fixed32(value)))
  }

  public mutating func writeBytesField(_ number: UInt32, _ value: Data) {
    writeField(ProtoWireField(number: number, value: .lengthDelimited(value)))
  }

  public mutating func writeStringField(_ number: UInt32, _ value: String) {
    writeBytesField(number, Data(value.utf8))
  }

  public mutating func writeMessageField(_ number: UInt32, _ value: Data) {
    writeBytesField(number, value)
  }

  public static func encodeFields(_ fields: [ProtoWireField]) -> Data {
    var writer = ProtoWireWriter()
    writer.writeFields(fields)
    return writer.data
  }
}
