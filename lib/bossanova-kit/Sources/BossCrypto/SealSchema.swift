import Foundation

/// Errors thrown when loading or parsing a protobuf `FileDescriptorSet`.
public enum SealSchemaError: Error, Equatable, Sendable {
  case missingBundledDescriptorSet
  case malformedDescriptorSet(ProtoWireError)
  case invalidDescriptorField
}

/// Mirror of `bossanova.v1.SealPart` from `proto/bossanova/v1/seal.proto`.
public enum SealPart: UInt32, Equatable, Hashable, Sendable {
  case unspecified = 0
  case header = 1
  case body = 2
}

/// Mirror of `bossanova.v1.SealScope` from `proto/bossanova/v1/seal.proto`.
public enum SealScope: UInt32, Equatable, Hashable, Sendable {
  case unspecified = 0
  case organization = 1
  case user = 2
}

/// Mirror of `google.protobuf.FieldDescriptorProto.Label`.
public enum ProtoFieldLabel: UInt32, Equatable, Hashable, Sendable {
  case optional = 1
  case required = 2
  case repeated = 3
}

/// Mirror of `google.protobuf.FieldDescriptorProto.Type`.
public enum ProtoFieldType: UInt32, Equatable, Hashable, Sendable {
  case double = 1
  case float = 2
  case int64 = 3
  case uint64 = 4
  case int32 = 5
  case fixed64 = 6
  case fixed32 = 7
  case bool = 8
  case string = 9
  case group = 10
  case message = 11
  case bytes = 12
  case uint32 = 13
  case `enum` = 14
  case sfixed32 = 15
  case sfixed64 = 16
  case sint32 = 17
  case sint64 = 18

  /// Canonical protobuf wire type for a single element of this field type.
  public var expectedWireType: ProtoWireType? {
    switch self {
    case .int64, .uint64, .int32, .bool, .uint32, .enum, .sint32, .sint64:
      return .varint
    case .double, .fixed64, .sfixed64:
      return .fixed64
    case .float, .fixed32, .sfixed32:
      return .fixed32
    case .string, .message, .bytes:
      return .lengthDelimited
    case .group:
      return nil
    }
  }

  /// Whether repeated fields of this type can use packed wire encoding.
  public var isPackableScalar: Bool {
    switch self {
    case .double, .float, .int64, .uint64, .int32, .fixed64, .fixed32,
         .bool, .uint32, .enum, .sfixed32, .sfixed64, .sint32, .sint64:
      return true
    case .string, .group, .message, .bytes:
      return false
    }
  }
}

/// Indexed metadata for a single field on a protobuf message descriptor.
public struct SealFieldDescriptor: Equatable, Hashable, Sendable {
  public static let sealedBodyFieldName = "sealed_body"
  public static let sealedBodyTypeName = "bossanova.v1.SealedBody"

  public let number: UInt32
  public let name: String
  public let label: ProtoFieldLabel
  public let type: ProtoFieldType
  /// Normalized full type name without leading `.`, for message and enum fields.
  public let typeName: String?
  /// Raw `oneof_index` from `FieldDescriptorProto`, or `nil` if not part of any oneof.
  public let oneofIndex: Int32?
  /// True when the field is a proto3 `optional` field carrying a synthetic oneof.
  public let isProto3Optional: Bool
  /// Raw `(bossanova.v1.seal)` option value (`.unspecified` when unmarked).
  public let rawSealPart: SealPart
  /// True when this repeated message field references a synthetic `map_entry` message.
  public let isMap: Bool
  /// True when repeated packable scalar encoding should emit packed wire bytes.
  public let isPacked: Bool
  /// True when explicit presence is tracked (proto2, proto3 `optional`, real oneof, or message).
  public let tracksPresence: Bool

  /// Effective seal part: fail-closed, so unmarked or unspecified fields are `.body`.
  public var sealPart: SealPart {
    rawSealPart == .header ? .header : .body
  }

  /// True when this field is a member of a real (non-synthetic) oneof.
  public var isRealOneofMember: Bool {
    oneofIndex != nil && !isProto3Optional
  }

  /// Oneof index for real oneof members, `nil` for non-oneof and proto3 synthetic optional fields.
  public var realOneofIndex: Int32? {
    isRealOneofMember ? oneofIndex : nil
  }

  /// True for repeated non-map fields.
  public var isRepeated: Bool {
    label == .repeated && !isMap
  }

  /// True when the field's protobuf type is `TYPE_MESSAGE`.
  public var isMessage: Bool {
    type == .message
  }

  /// True when this field is the singular `sealed_body` field of type `bossanova.v1.SealedBody`.
  public var isSealedBody: Bool {
    !isRepeated && !isMap && name == Self.sealedBodyFieldName
      && type == .message && typeName == Self.sealedBodyTypeName
  }
}

/// Indexed metadata for a protobuf message descriptor.
public struct SealMessageDescriptor: Equatable, Sendable {
  public let fullName: String
  public let isMapEntry: Bool
  /// Raw `(bossanova.v1.seal_scope)` message option value.
  public let rawSealScope: SealScope
  /// All fields sorted by ascending field number.
  public let fields: [SealFieldDescriptor]
  public let fieldsByNumber: [UInt32: SealFieldDescriptor]
  public let fieldsByName: [String: SealFieldDescriptor]
  /// The message's singular `sealed_body` field if it is a sealed root.
  public let sealedBodyField: SealFieldDescriptor?

  /// Effective seal scope: unset or `.unspecified` defaults to `.organization`.
  public var sealScope: SealScope {
    rawSealScope == .user ? .user : .organization
  }

  /// True when the message is not a synthetic map entry and declares `sealed_body` of type `bossanova.v1.SealedBody`.
  public var isSealedRoot: Bool {
    !isMapEntry && sealedBodyField != nil
  }

  /// True for `google.protobuf.*` well-known types, which are treated as atomic.
  public var isWellKnown: Bool {
    fullName.hasPrefix("google.protobuf.")
  }

  public func field(named name: String) -> SealFieldDescriptor? {
    fieldsByName[name]
  }

  public func field(number: UInt32) -> SealFieldDescriptor? {
    fieldsByNumber[number]
  }

  /// Map entry `key` field (field number 1) when `isMapEntry` is true.
  public var mapKeyField: SealFieldDescriptor? {
    isMapEntry ? fieldsByNumber[1] : nil
  }

  /// Map entry `value` field (field number 2) when `isMapEntry` is true.
  public var mapValueField: SealFieldDescriptor? {
    isMapEntry ? fieldsByNumber[2] : nil
  }
}

/// Runtime index of protobuf descriptors and `(bossanova.v1.seal)` / `(bossanova.v1.seal_scope)` marks
/// parsed directly from the bundled `bossanova.binpb` `FileDescriptorSet`.
public struct SealSchema: Sendable {
  private static let sealOptionFieldNumber: UInt32 = 51010
  private static let sealScopeOptionFieldNumber: UInt32 = 51011

  public let messages: [String: SealMessageDescriptor]

  /// Bundled descriptor index loaded once from `Bundle.module`'s `bossanova.binpb`.
  public static let bundled: SealSchema = {
    guard let url = Bundle.module.url(forResource: "bossanova", withExtension: "binpb") else {
      preconditionFailure("BossCrypto: missing bundled Resources/bossanova.binpb")
    }
    do {
      let data = try Data(contentsOf: url)
      return try SealSchema(descriptorSetData: data)
    } catch {
      preconditionFailure("BossCrypto: failed to parse bundled bossanova.binpb: \(error)")
    }
  }()

  public init(descriptorSetData: Data) throws {
    let rawMessages = try Self.parseFileDescriptorSet(descriptorSetData)
    var indexed: [String: SealMessageDescriptor] = [:]
    indexed.reserveCapacity(rawMessages.count)

    for (fullName, raw) in rawMessages {
      let isProto3 = raw.syntax == "proto3"
      var fields: [SealFieldDescriptor] = []
      fields.reserveCapacity(raw.fields.count)

      for rawField in raw.fields {
        let isMap: Bool
        if rawField.label == .repeated, rawField.type == .message, let targetName = rawField.typeName {
          isMap = rawMessages[targetName]?.isMapEntry ?? false
        } else {
          isMap = false
        }
        let isRealOneof = rawField.oneofIndex != nil && !rawField.isProto3Optional
        let tracksPresence =
          !isProto3
          || rawField.isProto3Optional
          || isRealOneof
          || rawField.type == .message
        let isPacked: Bool
        if let explicit = rawField.packed {
          isPacked = explicit
        } else {
          isPacked = isProto3 && rawField.type.isPackableScalar
        }

        fields.append(
          SealFieldDescriptor(
            number: rawField.number,
            name: rawField.name,
            label: rawField.label,
            type: rawField.type,
            typeName: rawField.typeName,
            oneofIndex: rawField.oneofIndex,
            isProto3Optional: rawField.isProto3Optional,
            rawSealPart: rawField.rawSealPart,
            isMap: isMap,
            isPacked: isPacked,
            tracksPresence: tracksPresence
          )
        )
      }

      fields.sort { $0.number < $1.number }
      var byNumber: [UInt32: SealFieldDescriptor] = [:]
      var byName: [String: SealFieldDescriptor] = [:]
      byNumber.reserveCapacity(fields.count)
      byName.reserveCapacity(fields.count)
      var sealedBodyField: SealFieldDescriptor?
      for field in fields {
        byNumber[field.number] = field
        byName[field.name] = field
        if field.isSealedBody {
          sealedBodyField = field
        }
      }

      indexed[fullName] = SealMessageDescriptor(
        fullName: fullName,
        isMapEntry: raw.isMapEntry,
        rawSealScope: raw.rawSealScope,
        fields: fields,
        fieldsByNumber: byNumber,
        fieldsByName: byName,
        sealedBodyField: raw.isMapEntry ? nil : sealedBodyField
      )
    }

    self.messages = indexed
  }

  /// Looks up a message descriptor by full name (accepting an optional leading `.`).
  public func message(named fullName: String) -> SealMessageDescriptor? {
    messages[Self.normalizeTypeName(fullName)]
  }

  /// Returns the synthetic map-entry message descriptor for a map field, or `nil`.
  public func mapEntry(for field: SealFieldDescriptor) -> SealMessageDescriptor? {
    guard field.isMap, let typeName = field.typeName else {
      return nil
    }
    return messages[typeName]
  }

  /// Returns the effective content-key scope for `fullName` (defaulting to `.organization`).
  public func sealScope(for fullName: String) -> SealScope {
    message(named: fullName)?.sealScope ?? .organization
  }

  /// Reports whether `fullName` is a sealed root message in this schema.
  public func isSealedRoot(_ fullName: String) -> Bool {
    message(named: fullName)?.isSealedRoot ?? false
  }

  /// All indexed message descriptors sorted by `fullName`.
  public var allMessages: [SealMessageDescriptor] {
    messages.values.sorted { $0.fullName.utf8.lexicographicallyPrecedes($1.fullName.utf8) }
  }

  static func normalizeTypeName(_ name: String) -> String {
    if name.hasPrefix(".") {
      return String(name.dropFirst())
    }
    return name
  }

  private struct RawField {
    var name: String = ""
    var number: UInt32 = 0
    var label: ProtoFieldLabel = .optional
    var type: ProtoFieldType = .int32
    var typeName: String?
    var oneofIndex: Int32?
    var isProto3Optional: Bool = false
    var rawSealPart: SealPart = .unspecified
    var packed: Bool?
  }

  private struct RawMessage {
    var syntax: String
    var isMapEntry: Bool = false
    var rawSealScope: SealScope = .unspecified
    var fields: [RawField] = []
  }

  private static func parseFileDescriptorSet(_ data: Data) throws -> [String: RawMessage] {
    let fields: [ProtoWireField]
    do {
      fields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealSchemaError.malformedDescriptorSet(error)
    }

    var result: [String: RawMessage] = [:]
    for field in fields where field.number == 1 {
      guard case .lengthDelimited(let fileBytes) = field.value else {
        throw SealSchemaError.invalidDescriptorField
      }
      try parseFileDescriptorProto(fileBytes, into: &result)
    }
    return result
  }

  private static func parseFileDescriptorProto(
    _ data: Data,
    into out: inout [String: RawMessage]
  ) throws {
    let fields: [ProtoWireField]
    do {
      fields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealSchemaError.malformedDescriptorSet(error)
    }

    var packageName = ""
    var syntax = "proto2"
    var messagePayloads: [Data] = []

    for field in fields {
      switch field.number {
      case 2:
        if case .lengthDelimited(let bytes) = field.value {
          packageName = String(decoding: bytes, as: UTF8.self)
        }
      case 4:
        if case .lengthDelimited(let bytes) = field.value {
          messagePayloads.append(bytes)
        }
      case 12:
        if case .lengthDelimited(let bytes) = field.value {
          let parsed = String(decoding: bytes, as: UTF8.self)
          if !parsed.isEmpty {
            syntax = parsed
          }
        }
      default:
        break
      }
    }

    for payload in messagePayloads {
      try parseDescriptorProto(payload, prefix: packageName, syntax: syntax, into: &out)
    }
  }

  private static func parseDescriptorProto(
    _ data: Data,
    prefix: String,
    syntax: String,
    into out: inout [String: RawMessage]
  ) throws {
    let fields: [ProtoWireField]
    do {
      fields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealSchemaError.malformedDescriptorSet(error)
    }

    var name = ""
    var fieldPayloads: [Data] = []
    var nestedPayloads: [Data] = []
    var optionPayloads: [Data] = []

    for field in fields {
      switch field.number {
      case 1:
        if case .lengthDelimited(let bytes) = field.value {
          name = String(decoding: bytes, as: UTF8.self)
        }
      case 2:
        if case .lengthDelimited(let bytes) = field.value {
          fieldPayloads.append(bytes)
        }
      case 3:
        if case .lengthDelimited(let bytes) = field.value {
          nestedPayloads.append(bytes)
        }
      case 7:
        if case .lengthDelimited(let bytes) = field.value {
          optionPayloads.append(bytes)
        }
      default:
        break
      }
    }

    let fullName = prefix.isEmpty ? name : "\(prefix).\(name)"
    var raw = RawMessage(syntax: syntax)

    for optionPayload in optionPayloads {
      try parseMessageOptions(optionPayload, into: &raw)
    }
    for fieldPayload in fieldPayloads {
      raw.fields.append(try parseFieldDescriptorProto(fieldPayload))
    }

    out[fullName] = raw

    for nestedPayload in nestedPayloads {
      try parseDescriptorProto(nestedPayload, prefix: fullName, syntax: syntax, into: &out)
    }
  }

  private static func parseMessageOptions(_ data: Data, into raw: inout RawMessage) throws {
    let fields: [ProtoWireField]
    do {
      fields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealSchemaError.malformedDescriptorSet(error)
    }

    for field in fields {
      switch field.number {
      case 7:
        if case .varint(let v) = field.value {
          raw.isMapEntry = v != 0
        }
      case Self.sealScopeOptionFieldNumber:
        if case .varint(let v) = field.value, let scope = SealScope(rawValue: UInt32(truncatingIfNeeded: v)) {
          raw.rawSealScope = scope
        }
      default:
        break
      }
    }
  }

  private static func parseFieldDescriptorProto(_ data: Data) throws -> RawField {
    let fields: [ProtoWireField]
    do {
      fields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealSchemaError.malformedDescriptorSet(error)
    }

    var raw = RawField()
    for field in fields {
      switch field.number {
      case 1:
        if case .lengthDelimited(let bytes) = field.value {
          raw.name = String(decoding: bytes, as: UTF8.self)
        }
      case 3:
        if case .varint(let v) = field.value {
          raw.number = UInt32(truncatingIfNeeded: v)
        }
      case 4:
        if case .varint(let v) = field.value, let label = ProtoFieldLabel(rawValue: UInt32(truncatingIfNeeded: v)) {
          raw.label = label
        }
      case 5:
        if case .varint(let v) = field.value, let type = ProtoFieldType(rawValue: UInt32(truncatingIfNeeded: v)) {
          raw.type = type
        }
      case 6:
        if case .lengthDelimited(let bytes) = field.value {
          raw.typeName = normalizeTypeName(String(decoding: bytes, as: UTF8.self))
        }
      case 8:
        if case .lengthDelimited(let bytes) = field.value {
          try parseFieldOptions(bytes, into: &raw)
        }
      case 9:
        if case .varint(let v) = field.value {
          raw.oneofIndex = Int32(truncatingIfNeeded: v)
        }
      case 17:
        if case .varint(let v) = field.value {
          raw.isProto3Optional = v != 0
        }
      default:
        break
      }
    }
    return raw
  }

  private static func parseFieldOptions(_ data: Data, into raw: inout RawField) throws {
    let fields: [ProtoWireField]
    do {
      fields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealSchemaError.malformedDescriptorSet(error)
    }

    for field in fields {
      switch field.number {
      case 2:
        if case .varint(let v) = field.value {
          raw.packed = v != 0
        }
      case Self.sealOptionFieldNumber:
        if case .varint(let v) = field.value {
          raw.rawSealPart = SealPart(rawValue: UInt32(truncatingIfNeeded: v)) ?? .unspecified
        }
      default:
        break
      }
    }
  }
}
