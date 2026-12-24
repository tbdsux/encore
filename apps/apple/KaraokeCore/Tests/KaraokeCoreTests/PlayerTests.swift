import AVFAudio
import Testing

@testable import KaraokeCore

/// Drives the player with an engine that renders offline, so tests need no speakers.
@MainActor
private struct Rig {
    static let rate = 48_000.0
    static let format = AVAudioFormat(standardFormatWithSampleRate: rate, channels: 2)!

    let engine = AVAudioEngine()
    let player: Player

    init() throws {
        try engine.enableManualRenderingMode(
            .offline, format: Self.format, maximumFrameCount: 512)
        player = Player(engine: engine)
    }

    /// A temporary file of a tone; `sign` -1 turns it upside down.
    static func tone(_ hz: Double = 440, seconds: Double = 2, sign: Float = 1) throws -> URL {
        let url = URL.temporaryDirectory.appending(path: "\(UUID().uuidString).caf")
        let frames = AVAudioFrameCount(seconds * rate)
        let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: frames)!
        buffer.frameLength = frames
        for channel in 0..<2 {
            for i in 0..<Int(frames) {
                buffer.floatChannelData![channel][i] =
                    sign * 0.25 * Float(sin(2 * .pi * hz * Double(i) / rate))
            }
        }
        let file = try AVAudioFile(
            forWriting: url, settings: format.settings, commonFormat: .pcmFormatFloat32,
            interleaved: false)
        try file.write(from: buffer)
        file.close()
        return url
    }

    /// Renders `seconds` and returns the left channel.
    @discardableResult func render(_ seconds: Double) throws -> [Float] {
        let out = AVAudioPCMBuffer(pcmFormat: Self.format, frameCapacity: 512)!
        var samples: [Float] = []
        while Double(samples.count) < seconds * Self.rate {
            guard try engine.renderOffline(512, to: out) == .success else { break }
            samples += UnsafeBufferPointer(start: out.floatChannelData![0], count: 512)
        }
        return samples
    }
}

private func peak(_ samples: [Float]) -> Float { samples.map(abs).max() ?? 0 }

@MainActor private func pitch(_ samples: [Float]) -> Double {
    let crossings = zip(samples, samples.dropFirst()).count { $0 <= 0 && $1 > 0 }
    return Double(crossings) / (Double(samples.count) / Rig.rate)
}

@MainActor @Test func stemsStartTogetherAndHaveTheirOwnLevels() throws {
    let rig = try Rig()
    // Two opposite tones are silent together only while they line up to the sample.
    try rig.player.open([(.instrumental, Rig.tone()), (.lead, Rig.tone(sign: -1))])
    #expect(rig.player.stems == [.instrumental, .lead])
    rig.player.play()
    #expect(peak(try rig.render(0.5)) < 0.001)

    rig.player.seek(to: 1000)
    #expect(peak(try rig.render(0.3)) < 0.001)

    rig.player.levels[.lead] = 0
    #expect(peak(try rig.render(0.5)) > 0.2)
}

@MainActor @Test func positionFollowsTheSongAtAnyTempo() throws {
    let rig = try Rig()
    try rig.player.open([(nil, Rig.tone(seconds: 4))])
    #expect(rig.player.durationMs == 4000)
    rig.player.play()
    try rig.render(0.5)
    let start = rig.player.positionMs
    try rig.render(1)
    #expect(abs(rig.player.positionMs - start - 1000) < 30)

    rig.player.tempo = 0.75
    try rig.render(0.2)
    let slow = rig.player.positionMs
    try rig.render(1)
    #expect(abs(rig.player.positionMs - slow - 750) < 30)

    rig.player.pause()
    let paused = rig.player.positionMs
    try rig.render(0.5)
    #expect(rig.player.positionMs == paused)
    rig.player.seek(to: 99_999)
    #expect(rig.player.positionMs == 4000)
}

@MainActor @Test func keyShiftsThePitchAlone() throws {
    let rig = try Rig()
    try rig.player.open([(nil, Rig.tone(440, seconds: 4))])
    rig.player.key = 12
    rig.player.play()
    try rig.render(0.5)
    #expect(abs(pitch(try rig.render(1)) - 880) < 10)
}

@MainActor @Test func endsAndPlaysAgainFromTheStart() throws {
    let rig = try Rig()
    try rig.player.open([(nil, Rig.tone(seconds: 0.5))])
    rig.player.play()
    try rig.render(0.2)
    // An offline engine never reports the end, so the test does: a late report of an earlier run,
    // such as one a seek cut short, must not stop this one.
    rig.player.ended(rig.player.run - 1)
    #expect(rig.player.playing)
    rig.player.ended(rig.player.run)
    #expect(!rig.player.playing)
    #expect(rig.player.positionMs == 500)

    rig.player.play()
    #expect(rig.player.playing)
    #expect(rig.player.positionMs < 100)
    rig.player.unload()
    #expect(!rig.player.playing && rig.player.durationMs == 0)
}

@MainActor @Test func playsOnThroughNewSpeakers() throws {
    let rig = try Rig()
    try rig.player.open([(nil, Rig.tone(seconds: 4))])
    rig.player.play()
    try rig.render(1)
    let before = rig.player.positionMs
    NotificationCenter.default.post(name: .AVAudioEngineConfigurationChange, object: rig.engine)
    #expect(rig.player.playing)
    #expect(abs(rig.player.positionMs - before) < 30)
}
