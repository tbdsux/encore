import Foundation
import Testing

@testable import KaraokeCore

@Test(arguments: [
    ("192.168.1.20", "http://192.168.1.20:8080"),
    (" nas.local:9000 ", "http://nas.local:9000"),
    ("http://192.168.1.20:8080/remote?room=AB12#x", "http://192.168.1.20:8080"),
    ("https://songs.example.com/", "https://songs.example.com"),
    ("[fe80::1]:8080", "http://[fe80::1]:8080"),
])
func readsAddresses(typed: String, server: String) {
    #expect(EncoreClient(address: typed)?.server.absoluteString == server)
}

@Test(arguments: ["", "   ", "http://", "ftp://nas.local", "two words"])
func refusesWhatIsNoAddress(typed: String) {
    #expect(EncoreClient(address: typed) == nil)
}

@Test func saysTheServersOwnReason() throws {
    let url = URL(string: "http://nas.local/api/v1/songs/x/lyrics")!
    func answer(_ status: Int, _ body: String) throws {
        let response = HTTPURLResponse(
            url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        try EncoreClient.check(response) { Data(body.utf8) }
    }
    try answer(200, "{}")
    #expect(throws: EncoreError("No lyrics found for this song.")) {
        try answer(
            404, #"{"title":"Not Found","status":404,"detail":"No lyrics found for this song."}"#)
    }
    #expect(throws: EncoreError("The server answered with error 502.")) {
        try answer(502, "<html>")
    }
}

@Test func speaksTheProtocolsVersion() throws {
    let source = try String(
        contentsOf: URL(
            filePath: "../../../../../packages/protocol/src/index.ts",
            relativeTo: URL(filePath: #filePath)), encoding: .utf8)
    #expect(source.contains("PROTOCOL_VERSION = \(EncoreClient.protocolVersion);"))
}
