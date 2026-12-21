import CryptoKit
import Darwin
import Foundation
import Security

struct ServerHelperCatalog: Decodable {
    enum Channel: String {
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
        return try stage(bundledHelper, key: "bundled-" + metadata.build, metadata: metadata)
    }

    func stageDownloaded(_ helper: URL) throws -> String {
        let metadata = try Self.verify(helper, matching: bundledHelper, requireTeam: true)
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

    func switchTo<T>(_ version: String, stop: () throws -> Void, start: () throws -> T) throws -> (T, Error?) {
        let previous = try selection()
        _ = try verifyStaged(version)
        guard let previous else { throw SpotError.message("No known-good Spot server to replace") }
        _ = try verifyStaged(previous)
        try stop()
        do {
            try select(version)
            return (try start(), nil)
        } catch {
            let updateError = error
            try select(previous)
            return (try start(), updateError)
        }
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
        return try Self.verify(directory.appendingPathComponent(key + "/" + Self.helperName),
                               matching: bundledHelper, requireTeam: key.hasPrefix("download-"))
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
        guard try Self.verify(copy, matching: source, requireTeam: key.hasPrefix("download-")) == metadata else {
            throw SpotError.message("The staged Spot server did not match its original signature")
        }
        try files.moveItem(at: temporary, to: destination)
        return key
    }

    private struct Metadata: Equatable {
        let build: String
        let version: String
        let hash: Data
    }

    private static func verify(_ helper: URL, matching reference: URL, requireTeam: Bool = false) throws -> Metadata {
        let signature = try signingInfo(helper)
        let trusted = helper == reference ? signature : try signingInfo(reference)
        let team = signature[kSecCodeInfoTeamIdentifier as String] as? String
        let trustedTeam = trusted[kSecCodeInfoTeamIdentifier as String] as? String
        if team != nil { _ = try signingInfo(helper, requireAppleAnchor: true) }
        guard let hash = signature[kSecCodeInfoUnique as String] as? Data,
              team == trustedTeam,
              team != nil || (!requireTeam && hash == trusted[kSecCodeInfoUnique as String] as? Data),
              let info = Bundle(url: helper)?.infoDictionary,
              let minimum = info["SpotServerMinAPIRevision"] as? Int,
              let maximum = info["SpotServerAPIRevision"] as? Int,
              minimum <= maximum, minimum <= ControlConnection.apiRevision, maximum >= ControlConnection.minimumAPIRevision,
              let build = info["CFBundleVersion"] as? String,
              let version = info["CFBundleShortVersionString"] as? String,
              build.range(of: #"^[0-9]+(\.[0-9]+)*$"#, options: .regularExpression) != nil,
              version.range(of: #"^[0-9]+\.[0-9]+\.[0-9]+(?:-(?:preview|snapshot)\.[0-9]+)?$"#,
                            options: .regularExpression) != nil else {
            throw SpotError.message("Untrusted or incompatible Spot server")
        }
        return Metadata(build: build, version: version, hash: hash)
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
