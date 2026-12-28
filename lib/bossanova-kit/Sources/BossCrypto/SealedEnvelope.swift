import Foundation

/// Errors thrown by `SealedEnvelope` operations (`split`, `headerAAD`, `seal`).
public enum SealedEnvelopeError: Error, Equatable, Sendable {
  case unknownMessageType(String)
  case unsupportedMessageType(String)
  case requiresDedicatedSealer(String)
  case invalidIdentityField(type: String, field: String)
  case invalidWireFormat(ProtoWireError)
  case invalidEnvelope
  case headerShapeMismatch
}

/// Wire-level in-place protobuf envelope sealing and opening, porting Go's `lib/bossalib/kit/envelope`
/// byte authority in the shape of the web's `sealedEnvelope.ts`.
public enum SealedEnvelope {
  public static let encryptedSessionTitle = "Encrypted session"
  public static let encryptedIssueTitle = "Encrypted issue"

  private static let aadDomainTag = "bossanova.envelope.aad.v1"
  private static let triggerTypeName = "bossanova.v1.Trigger"
  private static let timestampTypeName = "google.protobuf.Timestamp"

  /// Sealed request root message types.
  public static let requestRoots: Set<String> = [
    "bossanova.v1.ProxyCreateSessionRequest",
    "bossanova.v1.ProxySendChatMessageRequest",
    "bossanova.v1.ProxyAnswerChatQuestionRequest",
    "bossanova.v1.ProxyAnswerHumanTaskRequest",
    "bossanova.v1.ProxyCreateCronJobRequest",
    "bossanova.v1.ProxyUpdateCronJobRequest",
    "bossanova.v1.CreateSavedViewRequest",
    "bossanova.v1.UpdateSavedViewRequest",
    "bossanova.v1.UpdateUserPreferencesRequest",
    "bossanova.v1.ProxyAddAgentAccountRequest",
    "bossanova.v1.ProxyUpdateAgentAccountRequest",
    "bossanova.v1.ProxySaveAgentRequest",
    "bossanova.v1.CreateOrganizationNoteRequest",
    "bossanova.v1.UpdateOrganizationNoteRequest",
    "bossanova.v1.CreateTriggerRequest",
    "bossanova.v1.UpdateTriggerRequest",
  ]

  /// Request types handled by dedicated sealers (settings/notes) rather than the generic split.
  public static let dedicatedSealerTypes: Set<String> = [
    "bossanova.v1.CreateSavedViewRequest",
    "bossanova.v1.UpdateSavedViewRequest",
    "bossanova.v1.UpdateUserPreferencesRequest",
    "bossanova.v1.CreateOrganizationNoteRequest",
    "bossanova.v1.UpdateOrganizationNoteRequest",
  ]

  /// The title a message shows when its body cannot be opened.
  private static let titlePlaceholders: [String: String] = [
    "bossanova.v1.Session": encryptedSessionTitle,
    "bossanova.v1.AgentChatMetadata": encryptedSessionTitle,
    "bossanova.v1.TrackerIssue": encryptedIssueTitle,
  ]

  /// Body fields that were header fields before, so an older sender still puts them on the header.
  /// Mirrors `lib/bossalib/kit/envelope/legacy.go`.
  private static let legacyHeaderFields: [String: [String]] = [
    "bossanova.v1.TrackerIssue": ["title", "branch_name", "url", "state", "existing_branch"]
  ]

  /// Identity header fields bound into the envelope AAD for each sealed message type.
  public static let identities: [String: [String]] = [
    "bossanova.v1.Session": ["id", "organization_id", "repo_id", "owner_user_id", "created_at"],
    "bossanova.v1.AgentChatMetadata": ["id", "session_id", "agent_session_id", "created_at"],
    "bossanova.v1.AgentChat": ["id", "session_id", "agent_session_id", "created_at"],
    "bossanova.v1.ChatStatusDelta": ["session_id", "agent_session_id"],
    "bossanova.v1.HumanTaskNotice": ["human_task_id", "session_id", "agent_session_id"],
    "bossanova.v1.GitHubCallback": ["id", "target_chat_id"],
    "bossanova.v1.SealedCommandError": ["command_id"],
    "bossanova.v1.SavedView": [],
    "bossanova.v1.UserPreferences": [],
    "bossanova.v1.SyncedAgentAccount": ["provider"],
    "bossanova.v1.SyncedAgentAccountMember": ["local_agent_account_id"],
    "bossanova.v1.AgentAccount": ["id", "provider"],
    "bossanova.v1.AgentSignIn": ["id", "provider"],
    "bossanova.v1.OrganizationNote": ["organization_id"],
    "bossanova.v1.Trigger": ["organization_id"],
    "bossanova.v1.TrackerIssue": ["external_id"],
    "bossanova.v1.CronJob": ["id", "repo_id"],
    "bossanova.v1.Note": ["id", "repo_id"],
    "bossanova.v1.Repo": ["id"],
    "bossanova.v1.RepoSetupField": ["key"],
    "bossanova.v1.PRSummary": ["number"],
    "bossanova.v1.CheckSnapshot": ["head_sha"],
    "bossanova.v1.TimelineStep": [],
    "bossanova.v1.SessionServe": [],
    "bossanova.v1.RepairDoctorCheck": [],
    "bossanova.v1.RepairLogSnapshot": [],
    "bossanova.v1.GetChatTranscriptResponse": [],
    "bossanova.v1.HeldReply": ["id", "agent_session_id"],
    "bossanova.v1.ChatFilePart": ["file_name", "offset"],
    "bossanova.v1.ProxyCreateSessionRequest": ["repo_id"],
    "bossanova.v1.ProxySendChatMessageRequest": ["agent_session_id"],
    "bossanova.v1.ProxyAnswerChatQuestionRequest": ["agent_session_id", "question_id"],
    "bossanova.v1.ProxyAnswerHumanTaskRequest": ["agent_session_id", "human_task_id"],
    "bossanova.v1.ProxyCreateCronJobRequest": ["repo_id"],
    "bossanova.v1.ProxyUpdateCronJobRequest": ["id"],
    "bossanova.v1.CreateSavedViewRequest": [],
    "bossanova.v1.UpdateSavedViewRequest": ["id"],
    "bossanova.v1.UpdateUserPreferencesRequest": [],
    "bossanova.v1.ProxyAddAgentAccountRequest": ["provider"],
    "bossanova.v1.ProxyUpdateAgentAccountRequest": ["id"],
    "bossanova.v1.ProxySaveAgentRequest": ["name"],
    "bossanova.v1.CreateOrganizationNoteRequest": ["organization_id"],
    "bossanova.v1.UpdateOrganizationNoteRequest": ["organization_id"],
    "bossanova.v1.CreateTriggerRequest": ["organization_id"],
    "bossanova.v1.UpdateTriggerRequest": ["organization_id"],
  ]

  /// Reports whether `type` is a sealed request root in `schema`.
  public static func isSealedRequestRoot(_ type: String, schema: SealSchema = .bundled) -> Bool {
    let normalized = SealSchema.normalizeTypeName(type)
    return requestRoots.contains(normalized) && schema.isSealedRoot(normalized)
  }

  /// Returns the effective content-key scope for `type` (`.organization` when unspecified).
  public static func sealScope(for type: String, schema: SealSchema = .bundled) -> SealScope {
    schema.sealScope(for: type)
  }

  /// Splits `message` into a canonical plaintext header and a deterministic protobuf body encoding
  /// matching Go's `envelope.Split`.
  public static func split(
    type: String,
    message: Data,
    schema: SealSchema = .bundled
  ) throws -> (header: Data, body: Data) {
    let normalized = SealSchema.normalizeTypeName(type)
    guard let desc = schema.message(named: normalized) else {
      throw SealedEnvelopeError.unknownMessageType(normalized)
    }
    var header = try decodeMessage(message, desc: desc, schema: schema)
    var body = DecodedMessage(typeName: desc.fullName, isOpaqueWellKnown: desc.isWellKnown)
    splitDecoded(&header, into: &body, desc: desc, keepRootSealedBody: true, schema: schema)
    return (
      header: encodeMessage(header, desc: desc, schema: schema),
      body: encodeMessage(body, desc: desc, schema: schema)
    )
  }

  /// Builds canonical deterministic associated data binding `type` and its configured identity header fields.
  public static func headerAAD(
    type: String,
    header: Data,
    schema: SealSchema = .bundled
  ) throws -> Data {
    let normalized = SealSchema.normalizeTypeName(type)
    guard let identityFields = identities[normalized] else {
      throw SealedEnvelopeError.unsupportedMessageType(normalized)
    }
    return try headerAAD(type: normalized, header: header, identityFields: identityFields, schema: schema)
  }

  /// Builds canonical deterministic associated data binding `type` and explicit `identityFields`.
  public static func headerAAD(
    type: String,
    header: Data,
    identityFields: [String],
    schema: SealSchema = .bundled
  ) throws -> Data {
    let normalized = SealSchema.normalizeTypeName(type)
    guard let desc = schema.message(named: normalized) else {
      throw SealedEnvelopeError.unknownMessageType(normalized)
    }
    let decoded = try decodeMessage(header, desc: desc, schema: schema)
    return try buildHeaderAAD(desc: desc, message: decoded, identityFields: identityFields, schema: schema)
  }

  /// Splits `message`, builds its identity header AAD, encrypts the body with `ContentSeal`,
  /// and returns the serialized header carrying `sealed_body`.
  public static func seal(
    type: String,
    message: Data,
    key: Data,
    ref: KeyRef,
    salt: Data? = nil,
    idempotencyKey: String? = nil,
    schema: SealSchema = .bundled
  ) throws -> Data {
    let normalized = SealSchema.normalizeTypeName(type)
    guard let desc = schema.message(named: normalized) else {
      throw SealedEnvelopeError.unknownMessageType(normalized)
    }
    guard let sealedBodyField = desc.sealedBodyField, desc.isSealedRoot,
      let identityFields = identities[desc.fullName]
    else {
      throw SealedEnvelopeError.unsupportedMessageType(desc.fullName)
    }
    guard !dedicatedSealerTypes.contains(desc.fullName) else {
      throw SealedEnvelopeError.requiresDedicatedSealer(desc.fullName)
    }

    var header = try decodeMessage(message, desc: desc, schema: schema)
    var body = DecodedMessage(typeName: desc.fullName, isOpaqueWellKnown: desc.isWellKnown)
    splitDecoded(&header, into: &body, desc: desc, keepRootSealedBody: true, schema: schema)

    let bodyBytes = encodeMessage(body, desc: desc, schema: schema)
    let aad = try buildHeaderAAD(desc: desc, message: header, identityFields: identityFields, schema: schema)

    let sealed: SealedContent
    if let salt {
      sealed = try ContentSeal.seal(key: key, ref: ref, header: aad, plaintext: bodyBytes, salt: salt)
    } else if let idempotencyKey, !idempotencyKey.isEmpty {
      sealed = try ContentSeal.sealDeterministic(
        key: key,
        ref: ref,
        header: aad,
        plaintext: bodyBytes,
        idempotencyKey: idempotencyKey
      )
    } else {
      sealed = try ContentSeal.seal(key: key, ref: ref, header: aad, plaintext: bodyBytes)
    }

    let wireSealedBodyBytes = encodeSealedBody(sealed, sealedType: desc.fullName)
    let sealedBodyDesc = schema.message(named: SealFieldDescriptor.sealedBodyTypeName)
    let wireSealedBodyMsg: DecodedMessage
    if let sealedBodyDesc {
      wireSealedBodyMsg = try decodeMessage(wireSealedBodyBytes, desc: sealedBodyDesc, schema: schema)
    } else {
      wireSealedBodyMsg = DecodedMessage(
        typeName: SealFieldDescriptor.sealedBodyTypeName,
        isOpaqueWellKnown: true,
        rawBytes: wireSealedBodyBytes
      )
    }
    header.fields[sealedBodyField.number] = .message(wireSealedBodyMsg)
    return encodeMessage(header, desc: desc, schema: schema)
  }

  /// Recursively opens every sealed message inside `message`, failing closed per sealed root
  /// so one bad row never fails sibling rows or the enclosing response.
  public static func open(
    type: String,
    message: Data,
    schema: SealSchema = .bundled,
    lookup: (KeyRef) -> Data?
  ) -> Data {
    let normalized = SealSchema.normalizeTypeName(type)
    guard let desc = schema.message(named: normalized) else {
      return message
    }
    guard var decoded = try? decodeMessage(message, desc: desc, schema: schema) else {
      return Data()
    }
    openDecoded(&decoded, desc: desc, schema: schema, lookup: lookup)
    return encodeMessage(decoded, desc: desc, schema: schema)
  }

  private enum MapKeyValue: Hashable {
    case bool(Bool)
    case int32(Int32)
    case int64(Int64)
    case uint32(UInt32)
    case uint64(UInt64)
    case string(Data)

    static func lessThan(_ lhs: MapKeyValue, _ rhs: MapKeyValue) -> Bool {
      switch (lhs, rhs) {
      case (.bool(let a), .bool(let b)):
        return (a ? 1 : 0) < (b ? 1 : 0)
      case (.int32(let a), .int32(let b)):
        return a < b
      case (.int64(let a), .int64(let b)):
        return a < b
      case (.uint32(let a), .uint32(let b)):
        return a < b
      case (.uint64(let a), .uint64(let b)):
        return a < b
      case (.string(let a), .string(let b)):
        return a.lexicographicallyPrecedes(b)
      default:
        return false
      }
    }
  }

  private enum DecodedFieldValue {
    case scalar(ProtoWireValue)
    case message(DecodedMessage)
    case repeatedScalars([ProtoWireValue])
    case repeatedMessages([DecodedMessage])
    case scalarMap([MapKeyValue: ProtoWireValue])
    case messageMap([MapKeyValue: DecodedMessage])
  }

  private struct DecodedMessage {
    var typeName: String
    var isOpaqueWellKnown: Bool
    var rawBytes: Data = Data()
    var fields: [UInt32: DecodedFieldValue] = [:]
    var unknownFields: [ProtoWireField] = []

    var hasAnyField: Bool {
      if isOpaqueWellKnown {
        return !rawBytes.isEmpty
      }
      return !fields.isEmpty || !unknownFields.isEmpty
    }
  }

  private static func decodeMessage(
    _ data: Data,
    desc: SealMessageDescriptor?,
    typeName: String? = nil,
    schema: SealSchema
  ) throws -> DecodedMessage {
    let resolvedType = desc?.fullName ?? typeName ?? ""
    if resolvedType.hasPrefix("google.protobuf.") || desc == nil {
      do {
        _ = try ProtoWireReader.decodeFields(data)
      } catch let error as ProtoWireError {
        throw SealedEnvelopeError.invalidWireFormat(error)
      }
      return DecodedMessage(typeName: resolvedType, isOpaqueWellKnown: true, rawBytes: data)
    }

    var msg = DecodedMessage(typeName: resolvedType, isOpaqueWellKnown: false)
    try mergeWireBytes(data, into: &msg, desc: desc!, schema: schema)
    return msg
  }

  private static func mergeWireBytes(
    _ data: Data,
    into msg: inout DecodedMessage,
    desc: SealMessageDescriptor,
    schema: SealSchema
  ) throws {
    let wireFields: [ProtoWireField]
    do {
      wireFields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealedEnvelopeError.invalidWireFormat(error)
    }

    for wf in wireFields {
      guard let fd = desc.field(number: wf.number) else {
        msg.unknownFields.append(wf)
        continue
      }

      if fd.isMap {
        guard case .lengthDelimited(let entryBytes) = wf.value,
          let entryDesc = schema.mapEntry(for: fd),
          let keyField = entryDesc.mapKeyField,
          let valField = entryDesc.mapValueField
        else {
          msg.unknownFields.append(wf)
          continue
        }
        try mergeMapEntry(entryBytes, into: &msg, field: fd, keyField: keyField, valField: valField, schema: schema)
        continue
      }

      if fd.isRepeated {
        if fd.isMessage {
          guard case .lengthDelimited(let childBytes) = wf.value else {
            msg.unknownFields.append(wf)
            continue
          }
          let childDesc = fd.typeName.flatMap { schema.message(named: $0) }
          let child = try decodeMessage(childBytes, desc: childDesc, typeName: fd.typeName, schema: schema)
          var list: [DecodedMessage]
          if case .repeatedMessages(let existing) = msg.fields[fd.number] {
            list = existing
          } else {
            list = []
          }
          list.append(child)
          msg.fields[fd.number] = .repeatedMessages(list)
          continue
        }

        if fd.type.isPackableScalar, case .lengthDelimited(let packed) = wf.value {
          let unpacked = try unpackRepeatedScalars(packed, fieldType: fd.type)
          if !unpacked.isEmpty {
            var list: [ProtoWireValue]
            if case .repeatedScalars(let existing) = msg.fields[fd.number] {
              list = existing
            } else {
              list = []
            }
            list.append(contentsOf: unpacked)
            msg.fields[fd.number] = .repeatedScalars(list)
          }
          continue
        }

        if let expected = fd.type.expectedWireType, wf.value.wireType == expected {
          try validateScalarWireValue(wf.value, fieldType: fd.type)
          var list: [ProtoWireValue]
          if case .repeatedScalars(let existing) = msg.fields[fd.number] {
            list = existing
          } else {
            list = []
          }
          list.append(wf.value)
          msg.fields[fd.number] = .repeatedScalars(list)
          continue
        }

        msg.unknownFields.append(wf)
        continue
      }

      guard let expected = fd.type.expectedWireType, wf.value.wireType == expected else {
        msg.unknownFields.append(wf)
        continue
      }

      if let oneofIdx = fd.realOneofIndex {
        clearRealOneof(oneofIdx, except: fd.number, in: &msg, desc: desc)
      }

      if fd.isMessage {
        guard case .lengthDelimited(let childBytes) = wf.value else {
          msg.unknownFields.append(wf)
          continue
        }
        let childDesc = fd.typeName.flatMap { schema.message(named: $0) }
        if case .message(var existing) = msg.fields[fd.number] {
          if existing.isOpaqueWellKnown {
            do {
              _ = try ProtoWireReader.decodeFields(childBytes)
            } catch let error as ProtoWireError {
              throw SealedEnvelopeError.invalidWireFormat(error)
            }
            existing.rawBytes.append(childBytes)
          } else if let childDesc {
            try mergeWireBytes(childBytes, into: &existing, desc: childDesc, schema: schema)
          }
          msg.fields[fd.number] = .message(existing)
        } else {
          let child = try decodeMessage(childBytes, desc: childDesc, typeName: fd.typeName, schema: schema)
          msg.fields[fd.number] = .message(child)
        }
      } else {
        try validateScalarWireValue(wf.value, fieldType: fd.type)
        if !fd.tracksPresence && isDefaultZero(wf.value) {
          msg.fields.removeValue(forKey: fd.number)
        } else {
          msg.fields[fd.number] = .scalar(wf.value)
        }
      }
    }
  }

  private static func mergeMapEntry(
    _ entryBytes: Data,
    into msg: inout DecodedMessage,
    field: SealFieldDescriptor,
    keyField: SealFieldDescriptor,
    valField: SealFieldDescriptor,
    schema: SealSchema
  ) throws {
    let entryFields: [ProtoWireField]
    do {
      entryFields = try ProtoWireReader.decodeFields(entryBytes)
    } catch let error as ProtoWireError {
      throw SealedEnvelopeError.invalidWireFormat(error)
    }

    var keyWire: ProtoWireValue?
    var valScalar: ProtoWireValue?
    var valMessageBytes = Data()

    for ef in entryFields {
      if ef.number == 1, let expected = keyField.type.expectedWireType, ef.value.wireType == expected {
        try validateScalarWireValue(ef.value, fieldType: keyField.type)
        keyWire = ef.value
      } else if ef.number == 2, let expected = valField.type.expectedWireType, ef.value.wireType == expected {
        if valField.isMessage, case .lengthDelimited(let bytes) = ef.value {
          valMessageBytes.append(bytes)
        } else {
          try validateScalarWireValue(ef.value, fieldType: valField.type)
          valScalar = ef.value
        }
      }
    }

    let key = decodeMapKey(keyWire, type: keyField.type)
    if valField.isMessage {
      let valDesc = valField.typeName.flatMap { schema.message(named: $0) }
      let valMsg = try decodeMessage(valMessageBytes, desc: valDesc, typeName: valField.typeName, schema: schema)
      var map: [MapKeyValue: DecodedMessage]
      if case .messageMap(let existing) = msg.fields[field.number] {
        map = existing
      } else {
        map = [:]
      }
      map[key] = valMsg
      msg.fields[field.number] = .messageMap(map)
    } else {
      let value = valScalar ?? defaultZeroValue(for: valField.type)
      var map: [MapKeyValue: ProtoWireValue]
      if case .scalarMap(let existing) = msg.fields[field.number] {
        map = existing
      } else {
        map = [:]
      }
      map[key] = value
      msg.fields[field.number] = .scalarMap(map)
    }
  }

  private static func encodeMessage(
    _ msg: DecodedMessage,
    desc: SealMessageDescriptor?,
    schema: SealSchema
  ) -> Data {
    if msg.isOpaqueWellKnown {
      if msg.typeName == timestampTypeName {
        return canonicalizeTimestamp(msg.rawBytes)
      }
      return msg.rawBytes
    }
    guard let desc else {
      return msg.rawBytes
    }

    var writer = ProtoWireWriter()
    for number in msg.fields.keys.sorted() {
      guard let fd = desc.field(number: number), let value = msg.fields[number] else {
        continue
      }
      switch value {
      case .scalar(let v):
        if fd.tracksPresence || !isDefaultZero(v) {
          writer.writeField(ProtoWireField(number: number, value: v))
        }

      case .message(let child):
        let childDesc = fd.typeName.flatMap { schema.message(named: $0) }
        let childBytes = encodeMessage(child, desc: childDesc, schema: schema)
        writer.writeMessageField(number, childBytes)

      case .repeatedScalars(let list):
        guard !list.isEmpty else { continue }
        if fd.type.isPackableScalar && fd.isPacked {
          var packedWriter = ProtoWireWriter()
          for item in list {
            switch item {
            case .varint(let v): packedWriter.writeVarint(v)
            case .fixed32(let v): packedWriter.writeFixed32(v)
            case .fixed64(let v): packedWriter.writeFixed64(v)
            case .lengthDelimited, .group: break
            }
          }
          writer.writeBytesField(number, packedWriter.data)
        } else {
          for item in list {
            writer.writeField(ProtoWireField(number: number, value: item))
          }
        }

      case .repeatedMessages(let list):
        let childDesc = fd.typeName.flatMap { schema.message(named: $0) }
        for child in list {
          writer.writeMessageField(number, encodeMessage(child, desc: childDesc, schema: schema))
        }

      case .scalarMap(let map):
        guard let entryDesc = schema.mapEntry(for: fd),
          let keyField = entryDesc.mapKeyField
        else { continue }
        for key in map.keys.sorted(by: MapKeyValue.lessThan) {
          guard let val = map[key] else { continue }
          var entryWriter = ProtoWireWriter()
          let keyWire = encodeMapKey(key, type: keyField.type)
          if !isDefaultZero(keyWire) {
            entryWriter.writeField(ProtoWireField(number: 1, value: keyWire))
          }
          if !isDefaultZero(val) {
            entryWriter.writeField(ProtoWireField(number: 2, value: val))
          }
          writer.writeMessageField(number, entryWriter.data)
        }

      case .messageMap(let map):
        guard let entryDesc = schema.mapEntry(for: fd),
          let keyField = entryDesc.mapKeyField,
          let valField = entryDesc.mapValueField
        else { continue }
        let valDesc = valField.typeName.flatMap { schema.message(named: $0) }
        for key in map.keys.sorted(by: MapKeyValue.lessThan) {
          guard let child = map[key] else { continue }
          var entryWriter = ProtoWireWriter()
          let keyWire = encodeMapKey(key, type: keyField.type)
          if !isDefaultZero(keyWire) {
            entryWriter.writeField(ProtoWireField(number: 1, value: keyWire))
          }
          entryWriter.writeMessageField(2, encodeMessage(child, desc: valDesc, schema: schema))
          writer.writeMessageField(number, entryWriter.data)
        }
      }
    }

    writer.writeFields(msg.unknownFields)
    return writer.data
  }

  private static func canonicalizeTimestamp(_ data: Data) -> Data {
    guard !data.isEmpty, let fields = try? ProtoWireReader.decodeFields(data) else {
      return data
    }
    var seconds: UInt64 = 0
    var nanos: UInt64 = 0
    var unknown: [ProtoWireField] = []
    for f in fields {
      switch (f.number, f.value) {
      case (1, .varint(let v)):
        seconds = v
      case (2, .varint(let v)):
        nanos = v
      default:
        unknown.append(f)
      }
    }
    var writer = ProtoWireWriter()
    if seconds != 0 {
      writer.writeVarintField(1, seconds)
    }
    if nanos != 0 {
      writer.writeVarintField(2, nanos)
    }
    writer.writeFields(unknown)
    return writer.data
  }

  private static func splitDecoded(
    _ header: inout DecodedMessage,
    into body: inout DecodedMessage,
    desc: SealMessageDescriptor,
    keepRootSealedBody: Bool,
    schema: SealSchema
  ) {
    if !header.unknownFields.isEmpty {
      body.unknownFields = header.unknownFields
      header.unknownFields.removeAll()
    }
    if desc.isWellKnown || header.isOpaqueWellKnown {
      return
    }

    for fd in desc.fields {
      guard let fieldValue = header.fields[fd.number] else {
        continue
      }
      if fd.isSealedBody {
        if !keepRootSealedBody {
          header.fields.removeValue(forKey: fd.number)
        }
        continue
      }
      if fd.sealPart != .header {
        body.fields[fd.number] = fieldValue
        header.fields.removeValue(forKey: fd.number)
        continue
      }
      splitHeaderField(&header, into: &body, field: fd, schema: schema)
    }
  }

  private static func splitHeaderField(
    _ header: inout DecodedMessage,
    into body: inout DecodedMessage,
    field: SealFieldDescriptor,
    schema: SealSchema
  ) {
    guard let value = header.fields[field.number] else { return }

    switch value {
    case .message(var childHeader):
      guard let targetName = field.typeName,
        !targetName.hasPrefix("google.protobuf."),
        let childDesc = schema.message(named: targetName)
      else { return }
      var childBody = DecodedMessage(typeName: childDesc.fullName, isOpaqueWellKnown: childDesc.isWellKnown)
      splitDecoded(&childHeader, into: &childBody, desc: childDesc, keepRootSealedBody: false, schema: schema)
      header.fields[field.number] = .message(childHeader)
      if childBody.hasAnyField {
        body.fields[field.number] = .message(childBody)
      }

    case .repeatedMessages(var list):
      guard let targetName = field.typeName,
        !targetName.hasPrefix("google.protobuf."),
        let childDesc = schema.message(named: targetName)
      else { return }
      var bodyElements: [DecodedMessage] = []
      bodyElements.reserveCapacity(list.count)
      var anyBody = false
      for i in list.indices {
        var elemBody = DecodedMessage(typeName: childDesc.fullName, isOpaqueWellKnown: childDesc.isWellKnown)
        splitDecoded(&list[i], into: &elemBody, desc: childDesc, keepRootSealedBody: false, schema: schema)
        if elemBody.hasAnyField {
          anyBody = true
        }
        bodyElements.append(elemBody)
      }
      header.fields[field.number] = .repeatedMessages(list)
      if anyBody {
        body.fields[field.number] = .repeatedMessages(bodyElements)
      }

    case .messageMap(var map):
      guard let entryDesc = schema.mapEntry(for: field),
        let valField = entryDesc.mapValueField,
        let valTypeName = valField.typeName,
        !valTypeName.hasPrefix("google.protobuf."),
        let valDesc = schema.message(named: valTypeName)
      else { return }
      var bodyMap: [MapKeyValue: DecodedMessage] = [:]
      for key in map.keys.sorted(by: MapKeyValue.lessThan) {
        guard var valHeader = map[key] else { continue }
        var valBody = DecodedMessage(typeName: valDesc.fullName, isOpaqueWellKnown: valDesc.isWellKnown)
        splitDecoded(&valHeader, into: &valBody, desc: valDesc, keepRootSealedBody: false, schema: schema)
        map[key] = valHeader
        if valBody.hasAnyField {
          bodyMap[key] = valBody
        }
      }
      header.fields[field.number] = .messageMap(map)
      if !bodyMap.isEmpty {
        body.fields[field.number] = .messageMap(bodyMap)
      }

    case .scalar, .repeatedScalars, .scalarMap:
      break
    }
  }

  private static func buildHeaderAAD(
    desc: SealMessageDescriptor,
    message: DecodedMessage,
    identityFields: [String],
    schema: SealSchema
  ) throws -> Data {
    let sortedNames = identityFields.sorted { $0.utf8.lexicographicallyPrecedes($1.utf8) }
    var aadMsg = DecodedMessage(typeName: desc.fullName, isOpaqueWellKnown: desc.isWellKnown)

    for (index, name) in sortedNames.enumerated() {
      guard !name.isEmpty else {
        throw SealedEnvelopeError.invalidIdentityField(type: desc.fullName, field: name)
      }
      if index > 0 && name == sortedNames[index - 1] {
        throw SealedEnvelopeError.invalidIdentityField(type: desc.fullName, field: name)
      }
      guard let fd = desc.field(named: name), !fd.isSealedBody, fd.sealPart == .header else {
        throw SealedEnvelopeError.invalidIdentityField(type: desc.fullName, field: name)
      }
      if let value = message.fields[fd.number] {
        aadMsg.fields[fd.number] = value
      }
    }

    clearBodyForSplit(&aadMsg, desc: desc, keepRootSealedBody: false, schema: schema)
    let valueBytes = encodeMessage(aadMsg, desc: desc, schema: schema)

    var out = Data()
    out.appendField(Data(aadDomainTag.utf8))
    out.appendField(Data(desc.fullName.utf8))
    var countBE = UInt32(sortedNames.count).bigEndian
    Swift.withUnsafeBytes(of: &countBE) { out.append(contentsOf: $0) }
    for name in sortedNames {
      out.appendField(Data(name.utf8))
    }
    out.appendField(valueBytes)
    return out
  }

  private static func openDecoded(
    _ msg: inout DecodedMessage,
    desc: SealMessageDescriptor,
    schema: SealSchema,
    lookup: (KeyRef) -> Data?
  ) {
    openRoot(&msg, desc: desc, schema: schema, lookup: lookup)

    for fd in desc.fields {
      if fd.isSealedBody {
        continue
      }
      guard let value = msg.fields[fd.number] else {
        continue
      }
      switch value {
      case .message(var child):
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName)
        else { continue }
        openDecoded(&child, desc: childDesc, schema: schema, lookup: lookup)
        msg.fields[fd.number] = .message(child)

      case .repeatedMessages(var list):
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName)
        else { continue }
        for i in list.indices {
          openDecoded(&list[i], desc: childDesc, schema: schema, lookup: lookup)
        }
        msg.fields[fd.number] = .repeatedMessages(list)

      case .messageMap(var map):
        guard let entryDesc = schema.mapEntry(for: fd),
          let valField = entryDesc.mapValueField,
          let valTypeName = valField.typeName,
          !valTypeName.hasPrefix("google.protobuf."),
          let valDesc = schema.message(named: valTypeName)
        else { continue }
        for key in map.keys {
          guard var val = map[key] else { continue }
          openDecoded(&val, desc: valDesc, schema: schema, lookup: lookup)
          map[key] = val
        }
        msg.fields[fd.number] = .messageMap(map)

      case .scalar, .repeatedScalars, .scalarMap:
        break
      }
    }
  }

  private static func openRoot(
    _ msg: inout DecodedMessage,
    desc: SealMessageDescriptor,
    schema: SealSchema,
    lookup: (KeyRef) -> Data?
  ) {
    guard let sealedBodyField = desc.sealedBodyField,
      let sealedBodyFieldValue = msg.fields[sealedBodyField.number]
    else {
      if desc.fullName == triggerTypeName {
        clearBodyForOpen(&msg, desc: desc, schema: schema)
      }
      return
    }

    let legacyNumbers = (legacyHeaderFields[desc.fullName] ?? []).compactMap {
      desc.field(named: $0)?.number
    }
    let legacyValues = msg.fields.filter { legacyNumbers.contains($0.key) }
    clearBodyForOpen(&msg, desc: desc, schema: schema)
    // A message that then carries none of them came from an older sender.
    func restoreLegacyHeaders() {
      guard legacyNumbers.allSatisfy({ msg.fields[$0] == nil }) else { return }
      msg.fields.merge(legacyValues) { current, _ in current }
    }

    do {
      guard case .message(let sealedBodyMsg) = sealedBodyFieldValue else {
        throw SealedEnvelopeError.invalidEnvelope
      }
      let sealedBodyDesc = schema.message(named: SealFieldDescriptor.sealedBodyTypeName)
      let rawSealedBodyBytes = encodeMessage(sealedBodyMsg, desc: sealedBodyDesc, schema: schema)
      let parsed = try parseSealedBody(rawSealedBodyBytes)

      guard parsed.sealedType.isEmpty || parsed.sealedType == desc.fullName else {
        throw SealedEnvelopeError.invalidEnvelope
      }
      guard parsed.ref.isValid else {
        throw SealedEnvelopeError.invalidEnvelope
      }
      guard let key = lookup(parsed.ref) else {
        throw SealedEnvelopeError.invalidEnvelope
      }
      guard let identityFields = identities[desc.fullName] else {
        throw SealedEnvelopeError.unsupportedMessageType(desc.fullName)
      }

      let aad = try buildHeaderAAD(desc: desc, message: msg, identityFields: identityFields, schema: schema)
      let plaintext = try ContentSeal.open(
        key: key,
        sealed: SealedContent(ref: parsed.ref, salt: parsed.salt, ciphertext: parsed.ciphertext),
        header: aad
      )

      var opened = msg
      if !plaintext.isEmpty {
        let bodyMsg = try decodeMessage(plaintext, desc: desc, schema: schema)
        try mergeDecoded(&opened, from: bodyMsg, desc: desc, schema: schema)
      }
      opened.fields.removeValue(forKey: sealedBodyField.number)
      msg = opened
      restoreLegacyHeaders()
    } catch {
      restoreLegacyHeaders()
      if let placeholder = titlePlaceholders[desc.fullName],
        let titleField = desc.field(named: "title"),
        msg.fields[titleField.number] == nil,
        titleField.type == .string,
        !titleField.isRepeated,
        !titleField.isMap
      {
        if let oneofIdx = titleField.realOneofIndex {
          clearRealOneof(oneofIdx, except: titleField.number, in: &msg, desc: desc)
        }
        msg.fields[titleField.number] = .scalar(.lengthDelimited(Data(placeholder.utf8)))
      }
    }
  }

  private static func clearBodyForOpen(
    _ msg: inout DecodedMessage,
    desc: SealMessageDescriptor,
    schema: SealSchema
  ) {
    msg.unknownFields.removeAll()
    if desc.isWellKnown || msg.isOpaqueWellKnown {
      return
    }
    for fd in desc.fields {
      if fd.isSealedBody {
        continue
      }
      guard let value = msg.fields[fd.number] else {
        continue
      }
      if fd.sealPart != .header {
        msg.fields.removeValue(forKey: fd.number)
        continue
      }
      switch value {
      case .message(var child):
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName),
          !childDesc.isSealedRoot
        else { continue }
        clearBodyForOpen(&child, desc: childDesc, schema: schema)
        msg.fields[fd.number] = .message(child)

      case .repeatedMessages(var list):
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName),
          !childDesc.isSealedRoot
        else { continue }
        for i in list.indices {
          clearBodyForOpen(&list[i], desc: childDesc, schema: schema)
        }
        msg.fields[fd.number] = .repeatedMessages(list)

      case .messageMap(var map):
        guard let entryDesc = schema.mapEntry(for: fd),
          let valField = entryDesc.mapValueField,
          let valTypeName = valField.typeName,
          !valTypeName.hasPrefix("google.protobuf."),
          let valDesc = schema.message(named: valTypeName),
          !valDesc.isSealedRoot
        else { continue }
        for key in map.keys {
          guard var val = map[key] else { continue }
          clearBodyForOpen(&val, desc: valDesc, schema: schema)
          map[key] = val
        }
        msg.fields[fd.number] = .messageMap(map)

      case .scalar, .repeatedScalars, .scalarMap:
        break
      }
    }
  }

  private static func clearBodyForSplit(
    _ msg: inout DecodedMessage,
    desc: SealMessageDescriptor,
    keepRootSealedBody: Bool,
    schema: SealSchema
  ) {
    msg.unknownFields.removeAll()
    if desc.isWellKnown || msg.isOpaqueWellKnown {
      return
    }
    for fd in desc.fields {
      guard let value = msg.fields[fd.number] else {
        continue
      }
      if fd.isSealedBody {
        if !keepRootSealedBody {
          msg.fields.removeValue(forKey: fd.number)
        }
        continue
      }
      if fd.sealPart != .header {
        msg.fields.removeValue(forKey: fd.number)
        continue
      }
      switch value {
      case .message(var child):
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName)
        else { continue }
        clearBodyForSplit(&child, desc: childDesc, keepRootSealedBody: false, schema: schema)
        msg.fields[fd.number] = .message(child)

      case .repeatedMessages(var list):
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName)
        else { continue }
        for i in list.indices {
          clearBodyForSplit(&list[i], desc: childDesc, keepRootSealedBody: false, schema: schema)
        }
        msg.fields[fd.number] = .repeatedMessages(list)

      case .messageMap(var map):
        guard let entryDesc = schema.mapEntry(for: fd),
          let valField = entryDesc.mapValueField,
          let valTypeName = valField.typeName,
          !valTypeName.hasPrefix("google.protobuf."),
          let valDesc = schema.message(named: valTypeName)
        else { continue }
        for key in map.keys {
          guard var val = map[key] else { continue }
          clearBodyForSplit(&val, desc: valDesc, keepRootSealedBody: false, schema: schema)
          map[key] = val
        }
        msg.fields[fd.number] = .messageMap(map)

      case .scalar, .repeatedScalars, .scalarMap:
        break
      }
    }
  }

  private static func mergeDecoded(
    _ dst: inout DecodedMessage,
    from src: DecodedMessage,
    desc: SealMessageDescriptor,
    schema: SealSchema
  ) throws {
    if !src.unknownFields.isEmpty {
      dst.unknownFields = src.unknownFields
    }
    if desc.isWellKnown || src.isOpaqueWellKnown {
      return
    }
    for fd in desc.fields {
      if fd.isSealedBody {
        continue
      }
      guard let srcVal = src.fields[fd.number] else {
        continue
      }
      if fd.sealPart != .header {
        if canWriteBodyField(dst, field: fd, desc: desc) {
          if let oneofIdx = fd.realOneofIndex {
            clearRealOneof(oneofIdx, except: fd.number, in: &dst, desc: desc)
          }
          dst.fields[fd.number] = srcVal
        }
        continue
      }

      switch srcVal {
      case .message(let srcChild):
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName)
        else { continue }
        guard case .message(var dstChild) = dst.fields[fd.number] else {
          throw SealedEnvelopeError.headerShapeMismatch
        }
        try mergeDecoded(&dstChild, from: srcChild, desc: childDesc, schema: schema)
        dst.fields[fd.number] = .message(dstChild)

      case .repeatedMessages(let srcList):
        guard !srcList.isEmpty else { continue }
        guard let targetName = fd.typeName,
          !targetName.hasPrefix("google.protobuf."),
          let childDesc = schema.message(named: targetName)
        else { continue }
        guard case .repeatedMessages(var dstList) = dst.fields[fd.number],
          dstList.count == srcList.count
        else {
          throw SealedEnvelopeError.headerShapeMismatch
        }
        for i in srcList.indices {
          try mergeDecoded(&dstList[i], from: srcList[i], desc: childDesc, schema: schema)
        }
        dst.fields[fd.number] = .repeatedMessages(dstList)

      case .messageMap(let srcMap):
        guard !srcMap.isEmpty else { continue }
        guard let entryDesc = schema.mapEntry(for: fd),
          let valField = entryDesc.mapValueField,
          let valTypeName = valField.typeName,
          !valTypeName.hasPrefix("google.protobuf."),
          let valDesc = schema.message(named: valTypeName)
        else { continue }
        guard case .messageMap(var dstMap) = dst.fields[fd.number] else {
          throw SealedEnvelopeError.headerShapeMismatch
        }
        for (key, srcChild) in srcMap {
          guard var dstChild = dstMap[key] else {
            throw SealedEnvelopeError.headerShapeMismatch
          }
          try mergeDecoded(&dstChild, from: srcChild, desc: valDesc, schema: schema)
          dstMap[key] = dstChild
        }
        dst.fields[fd.number] = .messageMap(dstMap)

      case .scalar, .repeatedScalars, .scalarMap:
        break
      }
    }
  }

  private static func canWriteBodyField(
    _ dst: DecodedMessage,
    field: SealFieldDescriptor,
    desc: SealMessageDescriptor
  ) -> Bool {
    guard let oneofIdx = field.realOneofIndex else {
      return true
    }
    for other in desc.fields where other.realOneofIndex == oneofIdx && dst.fields[other.number] != nil {
      if other.sealPart == .header {
        return false
      }
    }
    return true
  }

  private static func clearRealOneof(
    _ oneofIdx: Int32,
    except keepNumber: UInt32,
    in msg: inout DecodedMessage,
    desc: SealMessageDescriptor
  ) {
    for other in desc.fields where other.realOneofIndex == oneofIdx && other.number != keepNumber {
      msg.fields.removeValue(forKey: other.number)
    }
  }

  private struct ParsedSealedBody {
    var ref: KeyRef
    var salt: Data
    var ciphertext: Data
    var sealedType: String
  }

  private static func encodeSealedBody(_ sealed: SealedContent, sealedType: String) -> Data {
    var keyRefWriter = ProtoWireWriter()
    if sealed.ref.scopeKind != .unspecified {
      keyRefWriter.writeVarintField(1, UInt64(sealed.ref.scopeKind.rawValue))
    }
    if !sealed.ref.scopeID.isEmpty {
      keyRefWriter.writeStringField(2, sealed.ref.scopeID)
    }
    if sealed.ref.version != 0 {
      keyRefWriter.writeUInt32Field(3, sealed.ref.version)
    }

    var bodyWriter = ProtoWireWriter()
    bodyWriter.writeMessageField(1, keyRefWriter.data)
    if !sealed.salt.isEmpty {
      bodyWriter.writeBytesField(2, sealed.salt)
    }
    if !sealed.ciphertext.isEmpty {
      bodyWriter.writeBytesField(3, sealed.ciphertext)
    }
    if !sealedType.isEmpty {
      bodyWriter.writeStringField(4, sealedType)
    }
    return bodyWriter.data
  }

  private static func parseSealedBody(_ data: Data) throws -> ParsedSealedBody {
    let fields: [ProtoWireField]
    do {
      fields = try ProtoWireReader.decodeFields(data)
    } catch let error as ProtoWireError {
      throw SealedEnvelopeError.invalidWireFormat(error)
    }

    var keyRefBytes = Data()
    var hasKeyRef = false
    var salt = Data()
    var ciphertext = Data()
    var sealedType = ""

    for f in fields {
      switch (f.number, f.value) {
      case (1, .lengthDelimited(let bytes)):
        hasKeyRef = true
        keyRefBytes.append(bytes)
      case (2, .lengthDelimited(let bytes)):
        salt = bytes
      case (3, .lengthDelimited(let bytes)):
        ciphertext = bytes
      case (4, .lengthDelimited(let bytes)):
        sealedType = String(decoding: bytes, as: UTF8.self)
      default:
        break
      }
    }

    guard hasKeyRef else {
      throw SealedEnvelopeError.invalidEnvelope
    }
    let keyRefFields: [ProtoWireField]
    do {
      keyRefFields = try ProtoWireReader.decodeFields(keyRefBytes)
    } catch let error as ProtoWireError {
      throw SealedEnvelopeError.invalidWireFormat(error)
    }

    var scopeKindRaw: UInt64 = 0
    var scopeID = ""
    var versionRaw: UInt64 = 0
    for f in keyRefFields {
      switch (f.number, f.value) {
      case (1, .varint(let v)):
        scopeKindRaw = v
      case (2, .lengthDelimited(let bytes)):
        scopeID = String(decoding: bytes, as: UTF8.self)
      case (3, .varint(let v)):
        versionRaw = v
      default:
        break
      }
    }

    guard (scopeKindRaw == 1 || scopeKindRaw == 2),
      let scopeKind = ContentKeyScopeKind(rawValue: UInt8(scopeKindRaw)),
      versionRaw >= 1,
      versionRaw <= UInt64(UInt32.max),
      !scopeID.isEmpty
    else {
      throw SealedEnvelopeError.invalidEnvelope
    }

    return ParsedSealedBody(
      ref: KeyRef(scopeKind: scopeKind, scopeID: scopeID, version: UInt32(versionRaw)),
      salt: salt,
      ciphertext: ciphertext,
      sealedType: sealedType
    )
  }

  private static func unpackRepeatedScalars(
    _ data: Data,
    fieldType: ProtoFieldType
  ) throws -> [ProtoWireValue] {
    do {
      switch fieldType.expectedWireType {
      case .varint:
        return try ProtoWireReader.decodePackedVarints(data).map { .varint($0) }
      case .fixed32:
        return try ProtoWireReader.decodePackedFixed32(data).map { .fixed32($0) }
      case .fixed64:
        return try ProtoWireReader.decodePackedFixed64(data).map { .fixed64($0) }
      case .lengthDelimited, .startGroup, .endGroup, nil:
        return []
      }
    } catch let error as ProtoWireError {
      throw SealedEnvelopeError.invalidWireFormat(error)
    }
  }

  private static func validateScalarWireValue(_ value: ProtoWireValue, fieldType: ProtoFieldType) throws {
    guard fieldType == .string, case .lengthDelimited(let bytes) = value else {
      return
    }
    var parser = Unicode.UTF8.ForwardParser()
    var iterator = bytes.makeIterator()
    while true {
      switch parser.parseScalar(from: &iterator) {
      case .valid:
        break
      case .error:
        throw SealedEnvelopeError.invalidWireFormat(.invalidUTF8)
      case .emptyInput:
        return
      }
    }
  }

  private static func isDefaultZero(_ value: ProtoWireValue) -> Bool {
    switch value {
    case .varint(let v): return v == 0
    case .fixed64(let v): return v == 0
    case .fixed32(let v): return v == 0
    case .lengthDelimited(let d), .group(let d): return d.isEmpty
    }
  }

  private static func defaultZeroValue(for type: ProtoFieldType) -> ProtoWireValue {
    switch type.expectedWireType {
    case .varint: return .varint(0)
    case .fixed64: return .fixed64(0)
    case .fixed32: return .fixed32(0)
    case .lengthDelimited, .startGroup, .endGroup, nil: return .lengthDelimited(Data())
    }
  }

  private static func decodeMapKey(_ wire: ProtoWireValue?, type: ProtoFieldType) -> MapKeyValue {
    let v = wire ?? defaultZeroValue(for: type)
    switch type {
    case .bool:
      if case .varint(let n) = v { return .bool(n != 0) }
      return .bool(false)
    case .int32:
      if case .varint(let n) = v { return .int32(Int32(truncatingIfNeeded: n)) }
      return .int32(0)
    case .sint32:
      if case .varint(let n) = v {
        let u = UInt32(truncatingIfNeeded: n)
        return .int32(Int32(bitPattern: (u >> 1) ^ (0 &- (u & 1))))
      }
      return .int32(0)
    case .sfixed32:
      if case .fixed32(let n) = v { return .int32(Int32(bitPattern: n)) }
      return .int32(0)
    case .int64:
      if case .varint(let n) = v { return .int64(Int64(bitPattern: n)) }
      return .int64(0)
    case .sint64:
      if case .varint(let n) = v {
        return .int64(Int64(bitPattern: (n >> 1) ^ (0 &- (n & 1))))
      }
      return .int64(0)
    case .sfixed64:
      if case .fixed64(let n) = v { return .int64(Int64(bitPattern: n)) }
      return .int64(0)
    case .uint32:
      if case .varint(let n) = v { return .uint32(UInt32(truncatingIfNeeded: n)) }
      return .uint32(0)
    case .fixed32:
      if case .fixed32(let n) = v { return .uint32(n) }
      return .uint32(0)
    case .uint64:
      if case .varint(let n) = v { return .uint64(n) }
      return .uint64(0)
    case .fixed64:
      if case .fixed64(let n) = v { return .uint64(n) }
      return .uint64(0)
    case .string:
      if case .lengthDelimited(let d) = v { return .string(d) }
      return .string(Data())
    default:
      return .string(Data())
    }
  }

  private static func encodeMapKey(_ key: MapKeyValue, type: ProtoFieldType) -> ProtoWireValue {
    switch (type, key) {
    case (.bool, .bool(let b)):
      return .varint(b ? 1 : 0)
    case (.int32, .int32(let n)):
      return .varint(UInt64(bitPattern: Int64(n)))
    case (.sint32, .int32(let n)):
      let encoded = UInt32(bitPattern: (n << 1) ^ (n >> 31))
      return .varint(UInt64(encoded))
    case (.sfixed32, .int32(let n)):
      return .fixed32(UInt32(bitPattern: n))
    case (.int64, .int64(let n)):
      return .varint(UInt64(bitPattern: n))
    case (.sint64, .int64(let n)):
      let encoded = UInt64(bitPattern: (n << 1) ^ (n >> 63))
      return .varint(encoded)
    case (.sfixed64, .int64(let n)):
      return .fixed64(UInt64(bitPattern: n))
    case (.uint32, .uint32(let n)):
      return .varint(UInt64(n))
    case (.fixed32, .uint32(let n)):
      return .fixed32(n)
    case (.uint64, .uint64(let n)):
      return .varint(n)
    case (.fixed64, .uint64(let n)):
      return .fixed64(n)
    case (.string, .string(let d)):
      return .lengthDelimited(d)
    default:
      return defaultZeroValue(for: type)
    }
  }
}
