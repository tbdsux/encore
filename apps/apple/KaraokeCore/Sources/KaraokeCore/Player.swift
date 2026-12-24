import AVFAudio
import AudioToolbox
import Observation

/// Plays one song at a time, with its own key, tempo and stem levels. Positions are the song's own,
/// unstretched time, so lyrics stay in step at any tempo.
@MainActor @Observable
public final class Player {
    /// A part of a song that `ksong separate` split, with its own level.
    public enum Stem: String, CaseIterable, Sendable {
        case instrumental, backing, lead
    }

    private struct Lane {
        let stem: Stem?
        let file: AVAudioFile
        let node: AVAudioPlayerNode
    }

    public private(set) var playing = false
    public private(set) var durationMs = 0.0
    /// The loaded song's stems; empty for a song in one piece.
    public private(set) var stems: [Stem] = []
    /// Why the last `play` or `seek` made no sound.
    public private(set) var problem: String?

    /// Semitones, -12 to 12; the tempo stays put.
    public var key = 0 {
        didSet { stretch.pitch = Float(key * 100) }
    }
    /// Speed, 0.75 to 1.25; the key stays put.
    public var tempo = 1.0 {
        willSet { anchor = (positionMs, Self.now) }
        didSet { stretch.rate = Float(tempo) }
    }
    /// Each stem's level, 0 to 1. It carries over to the next song, so a lead turned down stays down.
    public var levels: [Stem: Double] = [.instrumental: 1, .backing: 1, .lead: 1] {
        didSet { applyLevels() }
    }

    @ObservationIgnored private let engine: AVAudioEngine
    @ObservationIgnored private let mix = AVAudioMixerNode()
    @ObservationIgnored private let stretch = AVAudioUnitTimePitch()
    @ObservationIgnored private let limiter = AVAudioUnitEffect(
        audioComponentDescription: AudioComponentDescription(
            componentType: kAudioUnitType_Effect, componentSubType: kAudioUnitSubType_PeakLimiter,
            componentManufacturer: kAudioUnitManufacturer_Apple, componentFlags: 0,
            componentFlagsMask: 0))
    @ObservationIgnored private var lanes: [Lane] = []
    /// Where the players last started, or where the song is paused.
    @ObservationIgnored private var startMs = 0.0
    /// A position and when it was heard: the clock while a stopped engine has none.
    @ObservationIgnored private var anchor = (ms: 0.0, at: 0.0)
    /// Counts starts and pauses, so the end of an earlier run is not taken for this one's.
    @ObservationIgnored private(set) var run = 0
    /// Seconds from the engine to the listener's ear: about 2 s over AirPlay.
    @ObservationIgnored private var outputLatency = 0.0

    public convenience init() { self.init(engine: AVAudioEngine()) }

    /// Tests pass an engine that renders offline.
    init(engine: AVAudioEngine) {
        self.engine = engine
        // One fixed format, so nothing is rewired when the speakers' sample rate changes.
        let format = AVAudioFormat(standardFormatWithSampleRate: 48_000, channels: 2)
        for node in [mix, stretch, limiter] { engine.attach(node) }
        engine.connect(mix, to: stretch, format: format)
        engine.connect(stretch, to: limiter, format: format)
        engine.connect(limiter, to: engine.mainMixerNode, format: format)
        observe()
    }

    /// Where the listener is in the song now.
    public var positionMs: Double {
        guard playing else { return startMs }
        guard let node = lanes.first?.node, let rendered = node.lastRenderTime,
            let played = node.playerTime(forNodeTime: rendered)
        else { return min(anchor.ms + (Self.now - anchor.at) * tempo * 1000, durationMs) }
        var seconds = Double(played.sampleTime) / played.sampleRate
        // The engine renders in blocks, ahead of time: run on from the last one, less the way out.
        if rendered.isHostTimeValid {
            seconds += (Self.now - AVAudioTime.seconds(forHostTime: rendered.hostTime)) * tempo
        }
        seconds -= (stretch.latency + outputLatency) * tempo
        return min(startMs + max(0, seconds) * 1000, durationMs)
    }

    /// Downloads and opens a song, replacing the current one; it waits at the start. A split song
    /// plays its stems, which add back up to the mix, or its base audio when they don't load.
    public func load(_ song: Manifest, from client: EncoreClient) async throws {
        unload()
        (key, tempo) = (0, 1)
        // The manifest's gain brings the song to the party loudness; the limiter keeps it from
        // clipping. shortcut: songs never measured play as they are; the web player compresses them.
        limiter.auAudioUnit.parameterTree?
            .parameter(withAddress: AUParameterAddress(kLimiterParam_PreGain))?
            .value = AUValue(song.lufsGainDb ?? 0)
        let stems = song.stems
        if !stems.isEmpty {
            do {
                return try await open(stems.map { ($0, $0.rawValue) }, of: song, from: client)
            } catch {
                try Task.checkCancellation()
            }
        }
        try await open([(nil, "base")], of: song, from: client)
    }

    private func open(
        _ assets: [(stem: Stem?, name: String)], of song: Manifest, from client: EncoreClient
    ) async throws {
        var files: [String: URL] = [:]
        // An open file stays readable once deleted, so nothing is left behind.
        defer { for file in files.values { try? FileManager.default.removeItem(at: file) } }
        try await withThrowingTaskGroup(of: (String, URL).self) { group in
            for (_, name) in assets {
                group.addTask { (name, try await client.download(name, of: song)) }
            }
            for try await (name, file) in group { files[name] = file }
        }
        try Task.checkCancellation()
        try open(assets.map { ($0.stem, files[$0.name]!) })
    }

    func open(_ tracks: [(stem: Stem?, url: URL)]) throws {
        let files = try tracks.map { try AVAudioFile(forReading: $0.url) }
        unload()
        lanes = zip(tracks, files).map { track, file in
            let node = AVAudioPlayerNode()
            engine.attach(node)
            engine.connect(node, to: mix, format: file.processingFormat)
            return Lane(stem: track.stem, file: file, node: node)
        }
        stems = tracks.compactMap(\.stem)
        durationMs = files.map { Double($0.length) / $0.processingFormat.sampleRate }.min()! * 1000
        applyLevels()
    }

    /// Stops and lets go of the song.
    public func unload() {
        pause()
        engine.stop()
        for lane in lanes { engine.detach(lane.node) }
        (lanes, stems, durationMs, startMs, problem) = ([], [], 0, 0, nil)
    }

    /// Plays on, or from the start once the song has ended.
    public func play() {
        guard !playing else { return }
        start(at: startMs >= durationMs ? 0 : startMs)
    }

    public func pause() {
        startMs = positionMs
        stop()
    }

    public func seek(to ms: Double) {
        let ms = min(max(0, ms), durationMs)
        if playing { start(at: ms) } else { startMs = ms }
    }

    private func stop() {
        run += 1
        playing = false
        for lane in lanes { lane.node.stop() }
    }

    private func start(at ms: Double) {
        stop()
        guard !lanes.isEmpty else { return }
        startMs = ms
        do {
            #if !os(macOS)
                try AVAudioSession.sharedInstance().setCategory(.playback)
                try AVAudioSession.sharedInstance().setActive(true)
            #endif
            if !engine.isRunning { try engine.start() }
        } catch {
            problem = "Couldn’t start the sound: \(error.localizedDescription)"
            return
        }
        problem = nil
        updateLatency()
        let thisRun = run
        for (i, lane) in lanes.enumerated() {
            let rate = lane.file.processingFormat.sampleRate
            let end = AVAudioFramePosition(durationMs / 1000 * rate)
            // At the very end one frame is left to play: a player takes no empty segment.
            let from = max(0, min(AVAudioFramePosition(ms / 1000 * rate), end - 1))
            lane.node.scheduleSegment(
                lane.file, startingFrame: from, frameCount: AVAudioFrameCount(max(1, end - from)),
                at: nil, completionCallbackType: .dataPlayedBack
            ) { [weak self] _ in
                guard i == 0 else { return }
                Task { @MainActor in self?.ended(thisRun) }
            }
            lane.node.prepare(withFrameCount: 8192)
        }
        // Stems must start on the same sample. Before a time stretcher only a sample time does that:
        // given one host time they start 128 samples apart.
        let start = lanes[0].node.lastRenderTime.map {
            AVAudioTime(
                sampleTime: $0.sampleTime + AVAudioFramePosition($0.sampleRate / 10),
                atRate: $0.sampleRate)
        }
        for lane in lanes { lane.node.play(at: start) }
        anchor = (ms, Self.now)
        playing = true
    }

    func ended(_ endedRun: Int) {
        guard endedRun == run, playing else { return }
        stop()
        startMs = durationMs
    }

    private func applyLevels() {
        for lane in lanes { lane.node.volume = Float(lane.stem.flatMap { levels[$0] } ?? 1) }
    }

    private func updateLatency() {
        #if os(macOS)
            outputLatency = engine.outputNode.presentationLatency
        #else
            outputLatency = AVAudioSession.sharedInstance().outputLatency
        #endif
    }

    private static var now: Double { AVAudioTime.seconds(forHostTime: mach_absolute_time()) }

    /// The player lives as long as the app, so these are never removed.
    private func observe() {
        let center = NotificationCenter.default
        // New speakers stop the engine: carry on through them.
        center.addObserver(
            forName: .AVAudioEngineConfigurationChange, object: engine, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self, self.playing else { return }
                self.start(at: self.positionMs)
            }
        }
        #if !os(macOS)
            // A phone call, or another app's sound: wait for the singer to press play.
            center.addObserver(
                forName: AVAudioSession.interruptionNotification, object: nil, queue: .main
            ) { [weak self] note in
                let type = note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt
                guard type == AVAudioSession.InterruptionType.began.rawValue else { return }
                MainActor.assumeIsolated { self?.pause() }
            }
            // Headphones pulled out: don't blare from the speaker.
            center.addObserver(
                forName: AVAudioSession.routeChangeNotification, object: nil, queue: .main
            ) { [weak self] note in
                let reason = note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt
                let unplugged =
                    reason == AVAudioSession.RouteChangeReason.oldDeviceUnavailable.rawValue
                MainActor.assumeIsolated {
                    if unplugged { self?.pause() }
                    self?.updateLatency()
                }
            }
        #endif
    }
}

extension Manifest {
    /// The stems to play; empty for a song in one piece.
    public var stems: [Player.Stem] {
        if capabilities.hasThreeStems { return [.instrumental, .backing, .lead] }
        return capabilities.hasTwoStems ? [.instrumental, .lead] : []
    }
}
