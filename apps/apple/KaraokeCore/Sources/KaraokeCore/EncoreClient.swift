import Foundation

/// What went wrong, in words to show as they are.
public struct EncoreError: LocalizedError, Equatable {
    public let errorDescription: String?

    init(_ message: String) { errorDescription = message }
}

/// The parts of the server's `/api/v1` (`packages/protocol/openapi.yaml`) the apps call.
public struct EncoreClient: Hashable, Sendable {
    /// Must equal `PROTOCOL_VERSION` in `packages/protocol/src/index.ts`.
    public static let protocolVersion = 2
    /// The most songs one search answers with.
    public static let searchLimit = 100

    /// Scheme, host and port.
    public let server: URL

    /// Waits out iOS's local network prompt, which the first request brings up, instead of failing.
    private static let session = {
        let configuration = URLSessionConfiguration.default
        configuration.waitsForConnectivity = true
        configuration.timeoutIntervalForResource = 15
        return URLSession(configuration: configuration)
    }()

    /// Takes what a person types or pastes: `192.168.1.20`, `nas.local:8080` or a page's whole
    /// address, such as the guest QR code's. Without a scheme it is HTTP, on port 8080 unless named.
    public init?(address: String) {
        let address = address.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasScheme = address.contains("://")
        guard var parts = URLComponents(string: hasScheme ? address : "http://\(address)"),
            let scheme = parts.scheme?.lowercased(), ["http", "https"].contains(scheme),
            parts.host?.isEmpty == false
        else { return nil }
        if !hasScheme && parts.port == nil { parts.port = 8080 }
        (parts.user, parts.password, parts.path, parts.query, parts.fragment) = (
            nil, nil, "", nil, nil
        )
        guard let url = parts.url else { return nil }
        server = url
    }

    public struct SystemInfo: Decodable, Sendable {
        public struct Capabilities: Decodable, Sendable {
            /// Without ffmpeg the server reads no songs.
            public var ffmpegFound: Bool
        }

        public var protocolVersion: Int
        public var capabilities: Capabilities
    }

    public struct SearchResults: Decodable, Sendable {
        public var songs: [Manifest]
        /// Ids of the songs on a drive that is not connected now: they don't play until it is.
        public var offline: Set<String>
    }

    private struct Problem: Decodable {
        var detail: String?
    }

    /// The server's capabilities; throws when it is no Encore server, or speaks another version.
    public func info() async throws -> SystemInfo {
        let info: SystemInfo
        do {
            info = try await get("system", "info")
        } catch is DecodingError {
            throw EncoreError("That address answers, but it isn’t an Encore server.")
        }
        guard info.protocolVersion == Self.protocolVersion else {
            throw EncoreError(
                info.protocolVersion > Self.protocolVersion
                    ? "This server is newer than the app. Update the app."
                    : "This server is older than the app. Update the server.")
        }
        return info
    }

    /// Songs matching every word of `query`, or all of them by artist when it is empty.
    public func search(_ query: String) async throws -> SearchResults {
        var items = [URLQueryItem(name: "limit", value: String(Self.searchLimit))]
        let query = query.trimmingCharacters(in: .whitespaces)
        if !query.isEmpty { items.append(URLQueryItem(name: "q", value: query)) }
        return try await get("songs", "search", query: items)
    }

    /// A song's lyrics; throws the server's reason when it has none.
    public func lyrics(of song: Manifest) async throws -> Lyrics {
        try await get("songs", song.id, "lyrics")
    }

    public func coverURL(of song: Manifest) -> URL {
        url(["songs", song.id, "stream", "cover"])
    }

    /// Downloads one of a song's `stream` assets to a temporary file, which the caller deletes.
    func download(_ asset: String, of song: Manifest) async throws -> URL {
        let (file, response) = try await URLSession.shared.download(
            from: url(["songs", song.id, "stream", asset]))
        do {
            try Self.check(response) { try Data(contentsOf: file) }
        } catch {
            try? FileManager.default.removeItem(at: file)
            throw error
        }
        return file
    }

    private func url(_ path: [String]) -> URL {
        path.reduce(server.appending(path: "api/v1")) { $0.appending(component: $1) }
    }

    private func get<Body: Decodable>(_ path: String..., query: [URLQueryItem] = []) async throws
        -> Body
    {
        let url = query.isEmpty ? url(path) : url(path).appending(queryItems: query)
        let (data, response) = try await Self.session.data(from: url)
        try Self.check(response) { data }
        return try JSONDecoder().decode(Body.self, from: data)
    }

    /// Throws the RFC 9457 `detail` of a failed response, or its status.
    static func check(_ response: URLResponse, body: () throws -> Data) throws {
        guard let status = (response as? HTTPURLResponse)?.statusCode, status >= 300 else { return }
        let problem = try? JSONDecoder().decode(Problem.self, from: body())
        throw EncoreError(problem?.detail ?? "The server answered with error \(status).")
    }
}
