import BossCrypto
import BossProto
import Foundation
import SwiftProtobuf

public struct TriggerValidationError: Error, Equatable, Sendable {
  public let field: String
  public let reason: String

  public init(field: String, reason: String) {
    self.field = field
    self.reason = reason
  }

  public var message: String { "\(field): \(reason)" }
}

public struct TriggerSealedFields: Equatable, Sendable {
  public var name: String
  public var promptTemplate: String
  public var skillName: String
  public var gateScriptPath: String
  public var gateTimeoutSeconds: Int32
  public var payloadFields: [String]

  public init(
    name: String, promptTemplate: String, skillName: String = "", gateScriptPath: String = "",
    gateTimeoutSeconds: Int32 = 0, payloadFields: [String] = []
  ) {
    self.name = name
    self.promptTemplate = promptTemplate
    self.skillName = skillName
    self.gateScriptPath = gateScriptPath
    self.gateTimeoutSeconds = gateTimeoutSeconds
    self.payloadFields = payloadFields
  }
}

/// A port of the web's `triggerSeal.ts`: validates the trigger body fields, seals them into a
/// `bossanova.v1.Trigger` carrier and strips them from the wire copy. JavaScript string semantics
/// are matched on Unicode scalars and UTF-8 bytes, never on Swift `Character`s or canonical
/// `String` equality. No I/O: the caller reads the base.
public enum TriggerSeal {
  public static let maxTriggerNameRunes = 100
  public static let maxTriggerPromptTemplateBytes = 16 * 1024
  public static let maxTriggerGateScriptPathBytes = 512
  public static let maxTriggerGateTimeoutSeconds: Int32 = 300

  private static let eventPlaceholders: Set<[UInt8]> = Set(
    [
      "event.type", "event.source", "event.repo", "event.pr_number", "event.branch", "event.actor",
      "event.delivery_id",
    ].map { Array($0.utf8) })
  private static let triggerNamePlaceholder = Array("trigger.name".utf8)
  private static let payloadPlaceholderPrefix = "payload."

  /// JavaScript's `\s` and `trim()` set: Unicode White_Space without U+0085, plus U+FEFF.
  static func isJSWhitespace(_ scalar: Unicode.Scalar) -> Bool {
    (scalar.properties.isWhitespace && scalar != "\u{85}") || scalar == "\u{FEFF}"
  }

  static func jsTrimmed(_ value: String) -> String {
    let scalars = value.unicodeScalars
    guard let start = scalars.firstIndex(where: { !isJSWhitespace($0) }),
      let last = scalars.lastIndex(where: { !isJSWhitespace($0) })
    else { return "" }
    return String(scalars[start...last])
  }

  private static func isControl(_ scalar: Unicode.Scalar) -> Bool {
    scalar.properties.generalCategory == .control
  }

  private static func truncateUTF8(_ value: String, maxBytes: Int) -> String {
    if value.utf8.count <= maxBytes { return value }
    var out = String.UnicodeScalarView()
    var bytes = 0
    for scalar in value.unicodeScalars {
      let length = String(scalar).utf8.count
      if bytes + length > maxBytes { break }
      out.append(scalar)
      bytes += length
    }
    return String(out)
  }

  private static func cleanPosixPath(_ value: [UInt8]) -> [UInt8] {
    let slash = UInt8(ascii: "/")
    let dot = [UInt8(ascii: ".")]
    let dotDot = dot + dot
    let isAbsolute = value.first == slash
    var stack: [[UInt8]] = []
    for part in value.split(separator: slash, omittingEmptySubsequences: false).map(Array.init) {
      if part.isEmpty || part == dot { continue }
      if part == dotDot {
        if let top = stack.last, top != dotDot {
          stack.removeLast()
        } else if !isAbsolute {
          stack.append(dotDot)
        }
        continue
      }
      stack.append(part)
    }
    let joined = Array(stack.joined(separator: [slash]))
    if isAbsolute { return [slash] + joined }
    return joined.isEmpty ? dot : joined
  }

  private static func firstRange(of needle: [UInt8], in haystack: ArraySlice<UInt8>) -> Range<Int>? {
    guard haystack.count >= needle.count else { return nil }
    var index = haystack.startIndex
    while index + needle.count <= haystack.endIndex {
      if haystack[index..<index + needle.count].elementsEqual(needle) { return index..<index + needle.count }
      index += 1
    }
    return nil
  }

  private static func gatePathError(_ reason: String) -> TriggerValidationError {
    TriggerValidationError(field: "gate.script_path", reason: reason)
  }

  public static func validateTriggerGateScriptPath(_ scriptPath: String) throws {
    let bytes = Array(scriptPath.utf8)
    if bytes.isEmpty {
      throw gatePathError("script path is required")
    }
    if bytes.count > maxTriggerGateScriptPathBytes {
      throw gatePathError("must be at most \(maxTriggerGateScriptPathBytes) bytes")
    }
    if scriptPath.unicodeScalars.contains(where: { isJSWhitespace($0) || isControl($0) }) {
      throw gatePathError("must not contain whitespace or control characters")
    }
    if bytes.first == UInt8(ascii: "/") {
      throw gatePathError("must be relative to the repo root, e.g. scripts/has-work.sh")
    }
    if bytes == Array("..".utf8) || bytes.starts(with: "../".utf8) || bytes.suffix(3).elementsEqual("/..".utf8)
      || firstRange(of: Array("/../".utf8), in: bytes[...]) != nil
    {
      throw gatePathError("must not contain a \"..\" segment")
    }
    if cleanPosixPath(bytes) != bytes || bytes == Array(".".utf8) {
      throw gatePathError("must be a clean file path, e.g. scripts/has-work.sh")
    }
  }

  private static func validateTriggerGate(scriptPath: String, timeoutSeconds: Int32) throws {
    if timeoutSeconds < 0 || timeoutSeconds > maxTriggerGateTimeoutSeconds {
      throw TriggerValidationError(
        field: "gate.timeout_seconds", reason: "must be between 0 and \(maxTriggerGateTimeoutSeconds)")
    }
    if scriptPath.isEmpty {
      if timeoutSeconds != 0 {
        throw TriggerValidationError(field: "gate.timeout_seconds", reason: "requires gate.script_path")
      }
      return
    }
    try validateTriggerGateScriptPath(scriptPath)
  }

  private static func validateTriggerPlaceholders(promptTemplate: String, payloadFields: [String]) throws {
    let declared = Set(payloadFields.map { Array((payloadPlaceholderPrefix + $0).utf8) })
    let open = Array("{{".utf8)
    let close = Array("}}".utf8)
    let template = Array(promptTemplate.utf8)
    var rest = template[...]
    while let opening = firstRange(of: open, in: rest) {
      rest = rest[opening.upperBound...]
      guard let closing = firstRange(of: close, in: rest) else {
        throw TriggerValidationError(field: "launch.prompt_template", reason: "unterminated {{ placeholder")
      }
      let key = jsTrimmed(String(decoding: rest[rest.startIndex..<closing.lowerBound], as: UTF8.self))
      let keyBytes = Array(key.utf8)
      if !(eventPlaceholders.contains(keyBytes) || keyBytes == triggerNamePlaceholder || declared.contains(keyBytes)) {
        throw TriggerValidationError(
          field: "launch.prompt_template", reason: "unknown placeholder {{\(truncateUTF8(key, maxBytes: 64))}}")
      }
      rest = rest[closing.upperBound...]
    }
  }

  private static func isValidSkillName(_ value: String) -> Bool {
    let bytes = Array(value.utf8)
    guard (1...64).contains(bytes.count) else { return false }
    func isLowerAlnum(_ byte: UInt8) -> Bool {
      (UInt8(ascii: "a")...UInt8(ascii: "z")).contains(byte) || (UInt8(ascii: "0")...UInt8(ascii: "9")).contains(byte)
    }
    guard isLowerAlnum(bytes[0]) else { return false }
    let punctuation: Set<UInt8> = [UInt8(ascii: ":"), UInt8(ascii: "_"), UInt8(ascii: "-")]
    return bytes.dropFirst().allSatisfy { isLowerAlnum($0) || punctuation.contains($0) }
  }

  public static func validateTriggerSealedFields(_ fields: TriggerSealedFields) throws {
    if jsTrimmed(fields.name).isEmpty {
      throw TriggerValidationError(field: "name", reason: "name is required")
    }
    if fields.name.unicodeScalars.count > maxTriggerNameRunes {
      throw TriggerValidationError(
        field: "name", reason: "must be valid text of at most \(maxTriggerNameRunes) characters")
    }
    if fields.name.unicodeScalars.contains(where: isControl) {
      throw TriggerValidationError(field: "name", reason: "must not contain control characters")
    }
    if fields.promptTemplate.isEmpty {
      throw TriggerValidationError(field: "launch.prompt_template", reason: "prompt template is required")
    }
    if fields.promptTemplate.utf8.count > maxTriggerPromptTemplateBytes {
      throw TriggerValidationError(
        field: "launch.prompt_template", reason: "must be at most \(maxTriggerPromptTemplateBytes) bytes")
    }
    if !fields.skillName.isEmpty && !isValidSkillName(fields.skillName) {
      throw TriggerValidationError(field: "launch.skill_name", reason: "must match ^[a-z0-9][a-z0-9:_-]{0,63}$")
    }
    try validateTriggerGate(scriptPath: fields.gateScriptPath, timeoutSeconds: fields.gateTimeoutSeconds)
    try validateTriggerPlaceholders(promptTemplate: fields.promptTemplate, payloadFields: fields.payloadFields)
  }

  public static func isOpenedTrigger(_ trigger: Bossanova_V1_Trigger?) -> Bool {
    guard let trigger else { return false }
    return !trigger.hasSealedBody && !jsTrimmed(trigger.name).isEmpty && !trigger.launch.promptTemplate.isEmpty
  }

  public static func triggerUpdateSuppliesFullBody(
    _ request: Bossanova_V1_UpdateTriggerRequest, base: Bossanova_V1_Trigger?
  ) -> Bool {
    guard request.hasName, !jsTrimmed(request.name).isEmpty else { return false }
    guard request.hasLaunch, !request.launch.promptTemplate.isEmpty else { return false }
    return request.shouldClearGate || request.hasGate || !(base?.hasGate ?? false)
  }

  private static func sealedTriggerBody(
    organizationID: String, fields: TriggerSealedFields, key: Data, ref: KeyRef, salt: Data?
  ) throws -> Bossanova_V1_SealedBody {
    try validateTriggerSealedFields(fields)
    var carrier = Bossanova_V1_Trigger()
    carrier.organizationID = organizationID
    carrier.name = fields.name
    carrier.launch.promptTemplate = fields.promptTemplate
    carrier.launch.skillName = fields.skillName
    if !fields.gateScriptPath.isEmpty {
      carrier.gate.scriptPath = fields.gateScriptPath
      carrier.gate.timeoutSeconds = fields.gateTimeoutSeconds
    }
    return try carrier.sealed(key: key, ref: ref, salt: salt).sealedBody
  }

  private static func timeoutOnlyGate(_ timeoutSeconds: Int32) -> Bossanova_V1_TriggerGate {
    var gate = Bossanova_V1_TriggerGate()
    gate.timeoutSeconds = timeoutSeconds
    return gate
  }

  public static func sealCreateTriggerRequest(
    _ request: Bossanova_V1_CreateTriggerRequest, key: Data, ref: KeyRef, salt: Data? = nil
  ) throws -> Bossanova_V1_CreateTriggerRequest {
    let fields = TriggerSealedFields(
      name: request.name,
      promptTemplate: request.launch.promptTemplate,
      skillName: request.launch.skillName,
      gateScriptPath: request.gate.scriptPath,
      gateTimeoutSeconds: request.gate.timeoutSeconds,
      payloadFields: request.payloadFields)
    let sealedBody = try sealedTriggerBody(
      organizationID: request.organizationID, fields: fields, key: key, ref: ref, salt: salt)
    var copy = request
    copy.name = ""
    if copy.hasLaunch {
      copy.launch.promptTemplate = ""
      copy.launch.skillName = ""
    }
    if copy.hasGate {
      if fields.gateScriptPath.isEmpty {
        copy.clearGate()
      } else {
        copy.gate = timeoutOnlyGate(fields.gateTimeoutSeconds)
      }
    }
    copy.sealedBody = sealedBody
    return copy
  }

  private static func resolveUpdatedPayloadFields(
    _ request: Bossanova_V1_UpdateTriggerRequest, base: Bossanova_V1_Trigger?
  ) -> [String] {
    if request.shouldClearPayloadFields { return [] }
    if !request.payloadFields.isEmpty { return request.payloadFields }
    return base?.payloadFields ?? []
  }

  private struct ResolvedGate {
    var scriptPath = ""
    var timeoutSeconds: Int32 = 0
    var hasGate = false
    var clearingGate = false

    static let clearing = ResolvedGate(clearingGate: true)
  }

  private static func resolveUpdatedGate(
    _ request: Bossanova_V1_UpdateTriggerRequest, base: Bossanova_V1_Trigger?, baseOpened: Bool
  ) -> ResolvedGate {
    if request.shouldClearGate { return .clearing }
    if request.hasGate {
      if request.gate.scriptPath.isEmpty && request.gate.timeoutSeconds == 0 { return .clearing }
      return ResolvedGate(
        scriptPath: request.gate.scriptPath, timeoutSeconds: request.gate.timeoutSeconds,
        hasGate: !request.gate.scriptPath.isEmpty)
    }
    if !baseOpened { return .clearing }
    if let base, base.hasGate, !base.gate.scriptPath.isEmpty {
      return ResolvedGate(scriptPath: base.gate.scriptPath, timeoutSeconds: base.gate.timeoutSeconds, hasGate: true)
    }
    return ResolvedGate()
  }

  /// Seals an update: every body field the request leaves unset comes from the opened `base`. An
  /// update carrying `launch` takes both its prompt template and skill name from it.
  public static func sealUpdateTriggerRequest(
    _ request: Bossanova_V1_UpdateTriggerRequest,
    base: Bossanova_V1_Trigger?,
    organizationID: String = "",
    key: Data,
    ref: KeyRef,
    salt: Data? = nil
  ) throws -> Bossanova_V1_UpdateTriggerRequest {
    let resolvedOrganizationID = organizationID.isEmpty ? base?.organizationID ?? "" : organizationID
    let baseOpened = base == nil || isOpenedTrigger(base)
    let gate = resolveUpdatedGate(request, base: base, baseOpened: baseOpened)
    let fields = TriggerSealedFields(
      name: request.hasName ? request.name : base?.name ?? "",
      promptTemplate: request.hasLaunch ? request.launch.promptTemplate : base?.launch.promptTemplate ?? "",
      skillName: request.hasLaunch ? request.launch.skillName : base?.launch.skillName ?? "",
      gateScriptPath: gate.scriptPath,
      gateTimeoutSeconds: gate.timeoutSeconds,
      payloadFields: resolveUpdatedPayloadFields(request, base: base))
    let sealedBody = try sealedTriggerBody(
      organizationID: resolvedOrganizationID, fields: fields, key: key, ref: ref, salt: salt)
    var copy = request
    copy.clearName()
    if copy.hasLaunch {
      copy.launch.promptTemplate = ""
      copy.launch.skillName = ""
    }
    if gate.clearingGate {
      copy.clearGate()
      copy.shouldClearGate = true
    } else if copy.hasGate && gate.hasGate {
      copy.gate = timeoutOnlyGate(gate.timeoutSeconds)
      copy.shouldClearGate = false
    }
    copy.sealedBody = sealedBody
    return copy
  }
}
