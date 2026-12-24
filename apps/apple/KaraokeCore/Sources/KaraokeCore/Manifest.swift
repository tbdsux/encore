/// A `.ksong` bundle manifest (`manifest.json` at the bundle root), mirroring
/// `packages/protocol/schemas/manifest.schema.json` (plan §12.1).
public struct Manifest: Codable, Hashable, Identifiable, Sendable {
    public var schemaVersion: Int
    /// Stable track id (ULID or lowercase UUID) shared by every device.
    public var id: String
    public var title: String
    public var artist: String
    public var featuredArtists: [String]?
    public var album: String?
    public var year: Int?
    /// Decade bucket for filters, e.g. `1990s`.
    public var decade: String?
    public var genres: [String]?
    /// ISO 639 language codes (BCP 47 tags allowed), e.g. `en`, `ja`.
    public var languages: [String]?
    public var romanizedAliases: [String]?
    public var durationMs: Int
    public var bpm: Double?
    /// Musical key, e.g. `C`, `F#`, `C#m`.
    public var originalKey: String?
    /// Loudness normalization offset targeting -14 LUFS.
    public var lufsGainDb: Double?
    /// Persisted user timing nudge applied live to lyrics and pitch bars.
    public var lyricOffsetMs: Int
    public var duetMode: DuetMode
    public var singers: [Singer]
    public var capabilities: Capabilities
    public var assets: Assets
    public var source: Source?
    public var quizHints: QuizHints?

    public enum DuetMode: String, Codable, Hashable, Sendable {
        case solo, duet, group
    }

    public struct Singer: Codable, Hashable, Sendable {
        public enum ID: String, Codable, Hashable, Sendable {
            case a = "A"
            case b = "B"
        }

        /// Slot id used by lyric lines and pitch notes.
        public var id: ID
        /// Default display label.
        public var label: String
        /// Index into the theme's singer colour palette (`EncoreTokens.Color.Duet`).
        public var colorSlot: Int
    }

    /// Flags for fast UI badges.
    public struct Capabilities: Codable, Hashable, Sendable {
        public var hasThreeStems: Bool
        public var hasTwoStems: Bool
        public var hasWordSync: Bool
        public var hasPitchMap: Bool
        public var hasVideo: Bool
        public var videoHasBurnedLyrics: Bool
    }

    /// Every file in the bundle, keyed by role.
    public struct Assets: Codable, Hashable, Sendable {
        public var baseAudio: Asset?
        public var instrumental: Asset?
        public var backing: Asset?
        public var lead: Asset?
        public var lyrics: Asset?
        public var pitch: Asset?
        public var cover: Asset?
        public var video: Asset?
    }

    public struct Asset: Codable, Hashable, Sendable {
        /// Bundle-relative POSIX path. Resolve it safely inside the bundle: never trust `..`.
        public var path: String
        public var mimeType: String
        public var sizeBytes: Int
        /// Lowercase hex SHA-256 of the file contents, for delta offline sync.
        public var sha256: String
    }

    /// Origin audit info.
    public struct Source: Codable, Hashable, Sendable {
        public enum Kind: String, Codable, Hashable, Sendable {
            case localFolder = "local_folder"
            case legacyUltrastar = "legacy_ultrastar"
            case legacyCDG = "legacy_cdg"
            case externalAdapter = "external_adapter"
        }

        public var type: Kind
        /// Original source reference: file path, URL or adapter id.
        public var reference: String?
        // RFC 3339 strings: JSONDecoder's `.iso8601` strategy rejects the fractional seconds Go
        // writes, so callers parse them with `Date.ISO8601FormatStyle` when they need a `Date`.
        public var importedAt: String?
        public var updatedAt: String?
    }

    public struct QuizHints: Codable, Hashable, Sendable {
        public var chorusStartMs: Int?
        public var chorusEndMs: Int?
        /// Extra accepted title answers for Party Quiz rounds.
        public var alternateTitles: [String]?
    }
}
