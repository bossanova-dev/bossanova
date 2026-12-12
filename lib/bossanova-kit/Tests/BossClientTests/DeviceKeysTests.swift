#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import BossCrypto
import Foundation
#if canImport(Security)
import Security
#endif
import Testing

@testable import BossClient

private enum LoginKeychainProbe {
  struct Status: Sendable {
    let available: Bool
    let reason: String
  }

  static let status: Status = {
    #if canImport(Security)
    let service = "dev.bossanova.app.device.probe.\(UUID().uuidString)"
    let base: [String: Any] = [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: "probe",
      kSecAttrSynchronizable as String: false,
    ]
    var addQuery = base
    addQuery[kSecValueData as String] = Data("probe".utf8)
    addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
    let result = SecItemAdd(addQuery as CFDictionary, nil)
    if result == errSecSuccess {
      SecItemDelete(base as CFDictionary)
      return Status(available: true, reason: "")
    }
    return Status(available: false, reason: "Login keychain unavailable for SecItemAdd (OSStatus \(result))")
    #else
    return Status(available: false, reason: "Security framework unavailable on this platform")
    #endif
  }()
}

@Suite struct DeviceKeysTests {
  @Test func memoryStoreLoadOrCreateReturnsSamePublicKeysTwice() throws {
    let store = MemoryDeviceKeyStore()
    #expect(try store.load() == nil)

    let first = try store.loadOrCreate()
    let second = try store.loadOrCreate()

    #expect(first.signingPublicKey.count == 32)
    #expect(first.sealingPublicKey.count == 32)
    #expect(first.signingPublicKey == second.signingPublicKey)
    #expect(first.sealingPublicKey == second.sealingPublicKey)
    #expect(first.deviceID == second.deviceID)
    #expect(first.fingerprint == second.fingerprint)
    #expect(first.deviceID == (try DeviceRoster.deviceID(first.signingPublicKey)))
    #expect(
      first.fingerprint
        == (try Fingerprint.device(
          signingPublicKey: first.signingPublicKey,
          sealingPublicKey: first.sealingPublicKey)))

    let loaded = try #require(try store.load())
    #expect(loaded.signingPublicKey == first.signingPublicKey)
    #expect(loaded.sealingPublicKey == first.sealingPublicKey)

    try store.delete()
    #expect(try store.load() == nil)
  }

  @Test func signingOutputVerifiesUnderSigningPublicKey() throws {
    let store = MemoryDeviceKeyStore()
    let keys = try store.loadOrCreate()
    let message = Data("bossanova device identity payload".utf8)

    let signature = try keys.sign(message)
    #expect(signature.count == 64)

    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)
    #expect(publicKey.isValidSignature(signature, for: message))
    #expect(!publicKey.isValidSignature(signature, for: Data("tampered".utf8)))
  }

  @Test func sealingKeyOpensAttachKeyBoxBuiltForSealingPublicKey() throws {
    let store = MemoryDeviceKeyStore()
    let keys = try store.loadOrCreate()

    let daemonIdentity = Curve25519.Signing.PrivateKey()
    let viewerPublicKey = try Curve25519.KeyAgreement.PublicKey(rawRepresentation: keys.sealingPublicKey)
    let attachKey = SymmetricKey(size: .bits256)
    let context = AttachContext(
      daemonID: "dmn_test",
      viewerDeviceID: keys.deviceID,
      attachID: "att_test",
      chatID: "chat_test"
    )

    let sealed = try AttachKey.seal(
      key: attachKey,
      viewer: viewerPublicKey,
      identity: daemonIdentity,
      context: context
    )
    let opened = try AttachKey.open(
      box: sealed.box,
      signature: sealed.signature,
      viewer: keys.sealingPrivateKey,
      daemonIdentity: daemonIdentity.publicKey,
      context: context
    )
    #expect(opened == attachKey)
  }

  @Test func descriptionNeverExposesPrivateKeyBytes() throws {
    let store = MemoryDeviceKeyStore()
    let keys = try store.loadOrCreate()

    let sealingHex = keys.sealingPrivateKey.rawRepresentation.map { String(format: "%02x", $0) }.joined()
    let signingHex = keys.signingPrivateKey.rawRepresentation.map { String(format: "%02x", $0) }.joined()
    let sealingB64 = keys.sealingPrivateKey.rawRepresentation.base64EncodedString()
    let signingB64 = keys.signingPrivateKey.rawRepresentation.base64EncodedString()

    for rendered in [String(describing: keys), String(reflecting: keys)] {
      #expect(rendered.contains(keys.deviceID))
      #expect(!rendered.contains(sealingHex))
      #expect(!rendered.contains(signingHex))
      #expect(!rendered.contains(sealingB64))
      #expect(!rendered.contains(signingB64))
    }

    let labels = Set(Mirror(reflecting: keys).children.compactMap(\.label))
    #expect(labels == ["deviceID", "fingerprint", "signingPublicKey", "sealingPublicKey"])
  }

  @Test func deserializationRejectsNon64BytePayloads() {
    for count in [0, 10, 63, 65] {
      #expect(throws: DeviceKeyError.corruptKeyMaterial) {
        _ = try DeviceKeys(serializedPrivateKeys: Data(repeating: 0x01, count: count))
      }
    }
  }

  #if canImport(Security)
  @Suite(
    .enabled(
      if: LoginKeychainProbe.status.available,
      Comment(rawValue: LoginKeychainProbe.status.reason)))
  struct KeychainTests {
    private func uniqueService() -> String {
      "dev.bossanova.app.device.test.\(UUID().uuidString)"
    }

    private func readRawItem(service: String, account: String) -> (status: OSStatus, data: Data?) {
      let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: service,
        kSecAttrAccount as String: account,
        kSecAttrSynchronizable as String: false,
        kSecReturnData as String: true,
        kSecMatchLimit as String: kSecMatchLimitOne,
      ]
      var out: CFTypeRef?
      let status = SecItemCopyMatching(query as CFDictionary, &out)
      return (status, out as? Data)
    }

    @Test func loadOrCreatePersistsAcrossFreshStoreInstance() throws {
      let service = uniqueService()
      let store = KeychainDeviceKeyStore(service: service, environment: .production)
      defer { try? store.delete() }

      #expect(try store.load() == nil)

      let first = try store.loadOrCreate()
      let second = try store.loadOrCreate()
      #expect(first.signingPublicKey == second.signingPublicKey)
      #expect(first.sealingPublicKey == second.sealingPublicKey)
      #expect(first.deviceID == second.deviceID)
      #expect(first.fingerprint == second.fingerprint)

      let freshStore = KeychainDeviceKeyStore(service: service, environment: .production)
      let reloaded = try #require(try freshStore.load())
      #expect(reloaded.signingPublicKey == first.signingPublicKey)
      #expect(reloaded.sealingPublicKey == first.sealingPublicKey)
      #expect(reloaded.deviceID == first.deviceID)
      #expect(reloaded.fingerprint == first.fingerprint)
    }

    @Test func deleteMakesLoadReturnNil() throws {
      let service = uniqueService()
      let store = KeychainDeviceKeyStore(service: service, environment: .staging)
      defer { try? store.delete() }

      _ = try store.loadOrCreate()
      #expect(try store.load() != nil)

      try store.delete()
      #expect(try store.load() == nil)

      try store.delete()
    }

    @Test func concurrentLoadOrCreateCallsReturnOnePair() async throws {
      let service = uniqueService()
      let store = KeychainDeviceKeyStore(service: service, environment: .production)
      defer { try? store.delete() }

      let results = try await withThrowingTaskGroup(of: DeviceKeys.self) { group in
        for _ in 0..<2 {
          group.addTask {
            try store.loadOrCreate()
          }
        }
        var collected: [DeviceKeys] = []
        for try await keys in group {
          collected.append(keys)
        }
        return collected
      }

      #expect(results.count == 2)
      #expect(results[0].signingPublicKey == results[1].signingPublicKey)
      #expect(results[0].sealingPublicKey == results[1].sealingPublicKey)
      #expect(results[0].deviceID == results[1].deviceID)

      let racer = try store.createOrLoadExisting()
      #expect(racer.signingPublicKey == results[0].signingPublicKey)
      #expect(racer.sealingPublicKey == results[0].sealingPublicKey)
    }

    @Test func plantedCorruptItemMakesLoadOrCreateThrowAndLeavesItemUntouched() throws {
      let service = uniqueService()
      let account = CloudEnvironment.production.name
      let store = KeychainDeviceKeyStore(service: service, account: account)
      let corruptPayload = Data(repeating: 0xAB, count: 10)
      let base: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: service,
        kSecAttrAccount as String: account,
        kSecAttrSynchronizable as String: false,
      ]
      defer { SecItemDelete(base as CFDictionary) }

      var addQuery = base
      addQuery[kSecValueData as String] = corruptPayload
      addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
      #expect(SecItemAdd(addQuery as CFDictionary, nil) == errSecSuccess)

      #expect(throws: DeviceKeyError.corruptKeyMaterial) {
        try store.load()
      }
      #expect(throws: DeviceKeyError.corruptKeyMaterial) {
        try store.loadOrCreate()
      }
      #expect(throws: DeviceKeyError.corruptKeyMaterial) {
        try store.createOrLoadExisting()
      }

      let raw = readRawItem(service: service, account: account)
      #expect(raw.status == errSecSuccess)
      #expect(raw.data == corruptPayload)
    }

    @Test func separateEnvironmentsHoldSeparateDeviceKeys() throws {
      let service = uniqueService()
      let prod = KeychainDeviceKeyStore(service: service, environment: .production)
      let staging = KeychainDeviceKeyStore(service: service, environment: .staging)
      defer {
        try? prod.delete()
        try? staging.delete()
      }

      let prodKeys = try prod.loadOrCreate()
      let stagingKeys = try staging.loadOrCreate()
      #expect(prodKeys.deviceID != stagingKeys.deviceID)
      #expect(prodKeys.signingPublicKey != stagingKeys.signingPublicKey)
      #expect(prodKeys.sealingPublicKey != stagingKeys.sealingPublicKey)

      try prod.delete()
      #expect(try prod.load() == nil)
      let stagingReloaded = try #require(try staging.load())
      #expect(stagingReloaded.deviceID == stagingKeys.deviceID)
    }
  }
  #endif
}
