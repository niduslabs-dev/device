import Foundation
import XCTest

private struct Command: Decodable {
    let op: String
    let app: String?
    let x: Int?
    let y: Int?
    let text: String?
}

private struct Element: Encodable {
    let label: String
    let id: String
    let role: String
    let x: Int
    let y: Int
    let width: Int
    let height: Int

    init?(_ snapshot: any XCUIElementSnapshot, on screen: CGRect) {
        let frame = snapshot.frame.intersection(screen).integral
        guard !frame.isNull, !frame.isInfinite, !frame.isEmpty else { return nil }
        label = snapshot.label
        id = snapshot.identifier
        role = switch snapshot.elementType {
        case .button: "button"
        case .staticText: "text"
        case .textField: "text-field"
        case .secureTextField: "secure-text-field"
        case .textView: "text-view"
        case .searchField: "search-field"
        case .cell: "cell"
        case .link: "link"
        case .switch: "switch"
        case .image: "image"
        case .alert: "alert"
        case .tab: "tab"
        case .tabBar: "tab-bar"
        case .navigationBar: "navigation-bar"
        case .scrollView: "scroll-view"
        case .collectionView: "collection-view"
        case .table: "table"
        case .window: "window"
        case .other: "other"
        default: "xctest-\(snapshot.elementType.rawValue)"
        }
        x = Int(frame.minX)
        y = Int(frame.minY)
        width = Int(frame.width)
        height = Int(frame.height)
    }
}

private struct Reply: Encodable {
    var elements: [Element] = []
    var frame_unit = "point"
    var error: String?
}

private struct Lease {
    let root: URL
    private let staleInterval: TimeInterval = 3

    var isActive: Bool {
        guard !FileManager.default.fileExists(atPath: root.appending(path: "stop").path),
              let stamp = try? root.appending(path: "heartbeat").resourceValues(forKeys: [.contentModificationDateKey]),
              let modified = stamp.contentModificationDate else { return false }
        let age = Date().timeIntervalSince(modified)
        return age >= 0 && age < staleInterval
    }

    func check() throws {
        guard isActive else { throw CancellationError() }
    }
}

nonisolated final class NidusDeviceRunner: XCTestCase {
    @MainActor
    func testServe() async throws {
        let directory = try XCTUnwrap(ProcessInfo.processInfo.environment["NIDUS_DEVICE_IPC"])
        let root = URL(filePath: directory, directoryHint: .isDirectory)
        let files = FileManager.default
        let decoder = JSONDecoder()
        let encoder = JSONEncoder()
        let pollInterval: Duration = .milliseconds(25)
        let lease = Lease(root: root)
        let session = Session(lease: lease)
        var sequence = 1
        guard lease.isActive else { return }
        try Data().write(to: root.appending(path: "ready"), options: .atomic)
        while lease.isActive {
            let input = root.appending(path: "request-\(sequence).json")
            guard files.fileExists(atPath: input.path) else {
                try await Task.sleep(for: pollInterval)
                continue
            }
            let reply: Reply
            do {
                let command = try decoder.decode(Command.self, from: Data(contentsOf: input))
                reply = try session.perform(command)
            } catch {
                reply = Reply(error: error.localizedDescription)
            }
            try encoder.encode(reply).write(
                to: root.appending(path: "response-\(sequence).json"),
                options: .atomic
            )
            try files.removeItem(at: input)
            sequence += 1
        }
    }

}

private final class Session {
    private let lease: Lease
    private var app: XCUIApplication?

    init(lease: Lease) {
        self.lease = lease
    }

    func perform(_ command: Command) throws -> Reply {
        try lease.check()
        if command.op == "open" {
            guard let bundle = command.app, !bundle.isEmpty else {
                return Reply(error: "open requires an app bundle identifier")
            }
            let target = XCUIApplication(bundleIdentifier: bundle)
            try lease.check()
            target.activate()
            app = target
            return Reply()
        }
        guard let app else { return Reply(error: "open an app first") }
        guard app.state == .runningForeground else {
            return Reply(error: "the selected app is outside the foreground")
        }

        switch command.op {
        case "snapshot":
            let snapshot = try app.snapshot()
            var elements: [Element] = []
            appendChildren(of: snapshot, on: snapshot.frame, to: &elements)
            return Reply(elements: elements)
        case "tap", "fill":
            guard let x = command.x, let y = command.y else {
                return Reply(error: "\(command.op) requires x and y")
            }
            let point = CGPoint(x: x, y: y)
            if command.op == "fill" {
                return try fill(command.text ?? "", at: point, in: app)
            }
            let frame = app.frame
            guard frame.contains(point) else {
                return Reply(error: "coordinates are outside the selected app")
            }
            let origin = app.coordinate(withNormalizedOffset: CGVector(dx: 0, dy: 0))
            try lease.check()
            origin.withOffset(CGVector(dx: point.x - frame.minX, dy: point.y - frame.minY)).tap()
            return Reply()
        case "back":
            let candidates = app.buttons.matching(
                NSPredicate(format: "identifier == %@ OR label == %@", "BackButton", "Back")
            ).allElementsBoundByIndex.filter(\.isHittable)
            guard candidates.count == 1, let button = candidates.first else {
                return Reply(error: "no unique accessible Back button found; tap a snapshot reference")
            }
            try lease.check()
            button.tap()
            return Reply()
        default:
            return Reply(error: "unsupported iOS operation: \(command.op)")
        }
    }

    private func fill(_ text: String, at point: CGPoint, in app: XCUIApplication) throws -> Reply {
        let editableTypes: [XCUIElement.ElementType] = [.textField, .secureTextField, .searchField, .textView]
        let fields = editableTypes.flatMap { app.descendants(matching: $0).allElementsBoundByIndex }
        let hits = fields.filter { $0.frame.contains(point) && $0.isHittable && $0.isEnabled }
        guard hits.count == 1, let field = hits.first else {
            return Reply(error: "fill requires one accessible editable element at the coordinates")
        }
        try lease.check()
        field.tap()
        if let value = field.value as? String, !value.isEmpty, value != field.placeholderValue {
            let clearButtons = app.buttons.matching(
                NSPredicate(format: "identifier == %@ OR label == %@", "ClearButton", "Clear text")
            ).allElementsBoundByIndex.filter { $0.isHittable && $0.frame.intersects(field.frame) }
            guard clearButtons.count == 1, let clear = clearButtons.first else {
                return Reply(error: "replacing text requires an accessible Clear text button")
            }
            try lease.check()
            clear.tap()
            if let remaining = field.value as? String,
               !remaining.isEmpty && remaining != field.placeholderValue {
                return Reply(error: "the selected field could not be cleared")
            }
        }
        if !text.isEmpty {
            try lease.check()
            field.typeText(text)
        }
        return Reply()
    }

    private func appendChildren(
        of parent: any XCUIElementSnapshot, on screen: CGRect, to elements: inout [Element]
    ) {
        for child in parent.children {
            if let element = Element(child, on: screen), !element.label.isEmpty || !element.id.isEmpty {
                elements.append(element)
            }
            appendChildren(of: child, on: screen, to: &elements)
        }
    }
}
