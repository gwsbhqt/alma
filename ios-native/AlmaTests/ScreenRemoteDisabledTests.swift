import XCTest
@testable import Alma

@MainActor
final class ScreenRemoteDisabledTests: XCTestCase {
    // Minimal 1x1 PNG so frame decoding produces a real UIImage when allowed.
    private let onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

    func testRemoteScreenDisabledClearsStateAndRecordsMessage() async {
        let app = AppModel()
        let live = ScreenLiveModel(app: app)
        XCTAssertFalse(live.remoteScreenDisabled)

        // Queue a frame right before the disabled error arrives to exercise the
        // in-flight decode / pending-buffer race.
        live.debugReceive(["type": "frame", "data": .string(onePixelPNG), "seq": 1])
        live.debugReceive([
            "type": "error",
            "code": "remote_screen_disabled",
            "message": "Remote screen is disabled on this computer",
        ])
        // Trailing frame arriving before socket close must also be ignored.
        live.debugReceive(["type": "frame", "data": .string(onePixelPNG), "seq": 2])

        await Task.yield()
        try? await Task.sleep(for: .milliseconds(50))

        XCTAssertTrue(live.remoteScreenDisabled)
        XCTAssertFalse(live.connected)
        XCTAssertFalse(live.bound)
        XCTAssertNil(live.frame)
        XCTAssertEqual(live.lastError, ScreenLiveModel.remoteScreenDisabledText)
    }
}
