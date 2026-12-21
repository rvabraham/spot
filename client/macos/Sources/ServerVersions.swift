import CryptoKit
import Darwin
import Foundation
import Security

struct ServerHelperCatalog: Decodable {
    enum Channel: String, CaseIterable {
        case stable, preview, snapshot
    }

    let version: String
    let minimumAPI: Int
    let maximumAPI: Int
    let url: String
    let sha256: String
    let signature: String

    enum CodingKeys: String, CodingKey {
        case version, url, sha256
        case minimumAPI = "min_api_revision"
        case maximumAPI = "max_api_revision"
        case signature = "ed25519_signature"
    }

    // UTF-8 LF-terminated fields; the signature is standard base64 of the raw 64-byte Ed25519 signature.
    func signedPayload(channel: Channel) -> Data {
        Data([
            "spot-server-helper-v1", channel.rawValue, version, String(minimumAPI), String(maximumAPI), url, sha256, ""
        ].joined(separator: "\n").utf8)
    }

    func verify(channel: Channel, key: Curve25519.Signing.PublicKey) throws -> URL {
        guard version.range(of: #"^[0-9]+\.[0-9]+\.[0-9]+(?:-(?:preview|snapshot)\.[0-9]+)?$"#,
                            options: .regularExpression) != nil,
              minimumAPI > 0, minimumAPI <= maximumAPI, minimumAPI <= ControlConnection.apiRevision,
              maximumAPI >= ControlConnection.minimumAPIRevision,
              sha256.range(of: #"^[0-9a-f]{64}$"#, options: .regularExpression) != nil,
              !url.unicodeScalars.contains(where: CharacterSet.whitespacesAndNewlines.union(.controlCharacters).contains),
              let artifact = URL(string: url), artifact.host != nil, artifact.user == nil, artifact.password == nil,
              artifact.scheme == "https" || (artifact.scheme == "http" && artifact.host == "127.0.0.1"),
              let bytes = Data(base64Encoded: signature),
              key.isValidSignature(bytes, for: signedPayload(channel: channel)) else {
            throw SpotError.message("Untrusted or incompatible Spot server catalog")
        }
        return artifact
    }
}

struct ServerHelperSource {
    static let pages = URL(string: "https://rvabraham.github.io/spot")!
    let baseURL: URL
    let key: Curve25519.Signing.PublicKey

    init(baseURL: URL = Self.pages, key: Curve25519.Signing.PublicKey) {
        self.baseURL = baseURL
        self.key = key
    }

    init(bundle: Bundle) throws {
        guard let resource = bundle.url(forResource: "server-helper-public-key", withExtension: nil),
              let encoded = try? String(contentsOf: resource, encoding: .utf8),
              let bytes = Data(base64Encoded: encoded), bytes.count == 32 else {
            throw SpotError.message("This build does not have a Spot server catalog signing key")
        }
        self.init(key: try Curve25519.Signing.PublicKey(rawRepresentation: bytes))
    }

    func download(_ channel: ServerHelperCatalog.Channel, to versions: ServerVersions) async throws -> String {
        let catalogURL = baseURL.appendingPathComponent("channel-" + channel.rawValue)
            .appendingPathComponent("server-helper.json")
        let session = URLSession(configuration: .ephemeral)
        defer { session.finishTasksAndInvalidate() }
        let (data, response) = try await session.data(from: catalogURL)
        try Self.check(response, origin: catalogURL)
        let catalog = try JSONDecoder().decode(ServerHelperCatalog.self, from: data)
        let artifact = try catalog.verify(channel: channel, key: key)
        let (archive, artifactResponse) = try await session.download(from: artifact)
        defer { try? FileManager.default.removeItem(at: archive) }
        try Self.check(artifactResponse, origin: artifact)
        return try versions.stageDownloaded(archive: archive, catalog: catalog)
    }

    private static func check(_ response: URLResponse, origin: URL) throws {
        guard let http = response as? HTTPURLResponse, http.statusCode == 200,
              let url = http.url,
              url.scheme == "https" || (origin.scheme == "http" && origin.host == "127.0.0.1"
                                         && url.scheme == "http" && url.host == "127.0.0.1") else {
            throw SpotError.message("Could not download the Spot server update")
        }
    }
}

struct ServerVersions {
    static let identifier = "com.rvabraham.spot.server"
    static let helperName = "Spot Server.app"
    let directory: URL
    let bundledHelper: URL

    private let files = FileManager.default
    private var current: URL { directory.appendingPathComponent("Current") }
    var executable: URL { current.appendingPathComponent(Self.helperName + "/Contents/MacOS/spot") }

    static func bundledHelper(in bundle: Bundle) -> URL {
        bundle.bundleURL.appendingPathComponent("Contents/Helpers/" + helperName)
    }

    func stageBundled() throws -> String {
        let metadata = try Self.verify(bundledHelper, matching: bundledHelper)
        return try stage(bundledHelper, key: metadata.bundledKey, metadata: metadata)
    }

    fileprivate func stageDownloaded(archive: URL, catalog: ServerHelperCatalog) throws -> String {
        let digest = SHA256.hash(data: try Data(contentsOf: archive, options: .mappedIfSafe))
            .map { String(format: "%02x", $0) }.joined()
        guard digest == catalog.sha256 else {
            throw SpotError.message("The Spot server download did not match its SHA-256")
        }
        let temporary = files.temporaryDirectory.appendingPathComponent("spot-helper-" + UUID().uuidString)
        try files.createDirectory(at: temporary, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        defer { try? files.removeItem(at: temporary) }
        let extract = Process()
        extract.executableURL = URL(fileURLWithPath: "/usr/bin/ditto")
        extract.arguments = ["-x", "-k", archive.path, temporary.path]
        try extract.run()
        extract.waitUntilExit()
        guard extract.terminationStatus == 0 else {
            throw SpotError.message("Could not unpack the Spot server update")
        }
        let helper = temporary.appendingPathComponent(Self.helperName)
        let metadata = try Self.verify(helper, matching: nil)
        guard metadata.version == catalog.version, metadata.minimumAPI == catalog.minimumAPI,
              metadata.maximumAPI == catalog.maximumAPI else {
            throw SpotError.message("The Spot server update did not match its signed catalog")
        }
        return try stage(helper, key: "download-" + metadata.version, metadata: metadata)
    }

    func prepare() throws {
        let bundled = try stageBundled()
        let selected = try selection()
        if selected == nil || selected?.hasPrefix("bundled-") == true {
            try select(bundled)
        } else if let selected {
            _ = try verifyStaged(selected)
        }
    }

    func verifySelected() throws {
        guard let selected = try selection() else { throw SpotError.message("No Spot server selected") }
        _ = try verifyStaged(selected)
    }

    func verifyOrphan(_ pid: pid_t) throws {
        let foreignPeer = SpotError.message("The Spot server socket is already in use by another process")
        var process = proc_bsdinfo()
        let size = Int32(MemoryLayout<proc_bsdinfo>.size)
        guard proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &process, size) == size,
              process.pbi_ppid == 1, process.pbi_uid == getuid() else { throw foreignPeer }
        var path = [CChar](repeating: 0, count: 4096)
        guard proc_pidpath(pid, &path, UInt32(path.count)) > 0 else { throw foreignPeer }
        let binary = URL(fileURLWithPath: String(cString: path))
        let helper = binary.deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let version = helper.deletingLastPathComponent()
        var canonical = [CChar](repeating: 0, count: Int(PATH_MAX))
        guard realpath(directory.path, &canonical) != nil,
              version.deletingLastPathComponent().path == String(cString: canonical),
              helper.lastPathComponent == Self.helperName,
              binary.path == helper.appendingPathComponent("Contents/MacOS/spot").path else { throw foreignPeer }

        let signature = try Self.signingInfo(helper)
        let bundled = try Self.signingInfo(bundledHelper)
        let team = signature[kSecCodeInfoTeamIdentifier as String] as? String
        guard team == bundled[kSecCodeInfoTeamIdentifier as String] as? String,
              let hash = signature[kSecCodeInfoUnique as String] as? Data else { throw foreignPeer }
        if team != nil { _ = try Self.signingInfo(helper, requireAppleAnchor: true) }
        let hex = hash.map { String(format: "%02x", $0) }.joined()
        if version.lastPathComponent.hasPrefix("bundled-") {
            guard let build = Bundle(url: helper)?.object(forInfoDictionaryKey: "CFBundleVersion") as? String,
                  version.lastPathComponent == "bundled-" + build + "-" + hex else { throw foreignPeer }
        } else {
            _ = try verifyStaged(version.lastPathComponent)
        }
        var guest: SecCode?
        var requirement: SecRequirement?
        let attributes = [kSecGuestAttributePid as String: pid] as CFDictionary
        guard SecCodeCopyGuestWithAttributes(nil, attributes, [], &guest) == errSecSuccess, let guest,
              SecRequirementCreateWithString("cdhash H\"\(hex)\"" as CFString, [], &requirement) == errSecSuccess,
              let requirement, SecCodeCheckValidity(guest, [], requirement) == errSecSuccess else {
            throw foreignPeer
        }
    }

    func switchTo<T>(_ version: String, stop: () throws -> Void, start: () throws -> T) throws -> T {
        _ = try verifyStaged(version)
        try stop()
        try select(version)
        return try start()
    }

    private func selection() throws -> String? {
        do {
            return try files.destinationOfSymbolicLink(atPath: current.path)
        } catch let error as NSError where error.domain == NSCocoaErrorDomain &&
            (error.code == NSFileReadNoSuchFileError || error.code == NSFileNoSuchFileError) {
            return nil
        }
    }

    private func select(_ version: String) throws {
        _ = try verifyStaged(version)
        let temporary = directory.appendingPathComponent(".current-" + UUID().uuidString)
        try files.createSymbolicLink(atPath: temporary.path, withDestinationPath: version)
        defer { try? files.removeItem(at: temporary) }
        guard rename(temporary.path, current.path) == 0 else {
            throw SpotError.message("Could not select the staged Spot server")
        }
    }

    private func verifyStaged(_ key: String) throws -> Metadata {
        guard key.range(of: #"^(bundled|download)-[A-Za-z0-9][A-Za-z0-9.-]*$"#, options: .regularExpression) != nil else {
            throw SpotError.message("Invalid Spot server version path")
        }
        let location = directory.appendingPathComponent(key)
        let helper = location.appendingPathComponent(Self.helperName)
        if key.hasPrefix("download-") {
            let metadata = try Self.verify(helper, matching: nil)
            guard key == "download-" + metadata.version,
                  try Data(contentsOf: location.appendingPathComponent("code-hash")) == metadata.hash else {
                throw SpotError.message("The staged Spot server did not match its verified download")
            }
            return metadata
        }
        let metadata = try Self.verify(helper, matching: bundledHelper)
        guard key == metadata.bundledKey else { throw SpotError.message("Untrusted Spot server") }
        return metadata
    }

    private func stage(_ source: URL, key: String, metadata: Metadata) throws -> String {
        try files.createDirectory(at: directory, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let destination = directory.appendingPathComponent(key)
        if files.fileExists(atPath: destination.path) {
            guard try verifyStaged(key) == metadata else {
                throw SpotError.message("A different Spot server already uses this version")
            }
            return key
        }
        let temporary = directory.appendingPathComponent(".stage-" + UUID().uuidString)
        try files.createDirectory(at: temporary, withIntermediateDirectories: false)
        defer { try? files.removeItem(at: temporary) }
        let copy = temporary.appendingPathComponent(Self.helperName)
        try files.copyItem(at: source, to: copy)
        guard try Self.verify(copy, matching: source) == metadata else {
            throw SpotError.message("The staged Spot server did not match its original signature")
        }
        if key.hasPrefix("download-") {
            try metadata.hash.write(to: temporary.appendingPathComponent("code-hash"))
        }
        try files.moveItem(at: temporary, to: destination)
        return key
    }

    private struct Metadata: Equatable {
        let build: String
        let version: String
        let hash: Data
        let minimumAPI: Int
        let maximumAPI: Int

        var bundledKey: String {
            "bundled-" + build + "-" + hash.map { String(format: "%02x", $0) }.joined()
        }
    }

    private static func verify(_ helper: URL, matching reference: URL?) throws -> Metadata {
        let signature = try signingInfo(helper)
        let team = signature[kSecCodeInfoTeamIdentifier as String] as? String
        if team != nil { _ = try signingInfo(helper, requireAppleAnchor: true) }
        guard let hash = signature[kSecCodeInfoUnique as String] as? Data,
              let info = Bundle(url: helper)?.infoDictionary,
              let minimum = info["SpotServerMinAPIRevision"] as? Int,
              let maximum = info["SpotServerAPIRevision"] as? Int,
              minimum > 0, minimum <= maximum, minimum <= ControlConnection.apiRevision, maximum >= ControlConnection.minimumAPIRevision,
              let build = info["CFBundleVersion"] as? String,
              let version = info["CFBundleShortVersionString"] as? String,
              build.range(of: #"^[0-9]+(\.[0-9]+)*$"#, options: .regularExpression) != nil,
              version.range(of: #"^[0-9]+\.[0-9]+\.[0-9]+(?:-(?:preview|snapshot)\.[0-9]+)?$"#,
                            options: .regularExpression) != nil else {
            throw SpotError.message("Untrusted or incompatible Spot server")
        }
        if let reference, helper != reference {
            let trusted = try signingInfo(reference)
            guard team == trusted[kSecCodeInfoTeamIdentifier as String] as? String,
                  hash == trusted[kSecCodeInfoUnique as String] as? Data else {
                throw SpotError.message("Untrusted Spot server")
            }
        }
        return Metadata(build: build, version: version, hash: hash, minimumAPI: minimum, maximumAPI: maximum)
    }

    private static func signingInfo(_ url: URL, requireAppleAnchor: Bool = false) throws -> [String: Any] {
        var code: SecStaticCode?
        var info: CFDictionary?
        var requirement: SecRequirement?
        let rule = "identifier \"\(identifier)\"" + (requireAppleAnchor ? " and anchor apple generic" : "")
        guard SecStaticCodeCreateWithPath(url as CFURL, [], &code) == errSecSuccess, let code,
              SecRequirementCreateWithString(rule as CFString, [], &requirement) == errSecSuccess,
              SecStaticCodeCheckValidity(code, SecCSFlags(rawValue: kSecCSStrictValidate | kSecCSCheckNestedCode),
                                         requirement) == errSecSuccess,
              SecCodeCopySigningInformation(code, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess,
              let result = info as? [String: Any] else {
            throw SpotError.message("Could not verify the Spot server signature")
        }
        return result
    }
}
