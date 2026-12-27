import Foundation
import XCTest

private struct Command: Decodable {
    let id: Int
    let op: String
    let app: String?
    let x: Int?
    let y: Int?
    let x2: Int?
    let y2: Int?
    let text: String?
    let direction: String?
    let idle: Bool?
    /// Set on a read just before an action, which must leave the screen as it is.
    let quick: Bool?
    /// The touches of taps, in order.
    let touches: [BurstTouch]?
}

/// The part of an element that the lists around it leave showing. It is empty when they hide it all.
private struct Seen: Encodable {
    var x = 0, y = 0, width = 0, height = 0
    /// The sides something is hidden on, joined by commas.
    let cut: String
}

/// Where the lists around an element let it show.
private struct Window {
    var area: CGRect
    /// Set inside a list or cell that is wholly hidden, to the sides it is hidden on.
    var hidden: String?

    /// The sides of a frame that stick out of the area. One point is rounding.
    func sides(of frame: CGRect) -> String {
        [("top", area.minY - frame.minY), ("bottom", frame.maxY - area.maxY),
         ("left", area.minX - frame.minX), ("right", frame.maxX - area.maxX)].filter { $0.1 > 1 }.map(\.0).joined(separator: ",")
    }

    /// What is seen of an element with this frame, which is on the screen, or nil if that is all of it.
    func seen(_ frame: CGRect) -> Seen? {
        if let hidden { return Seen(cut: hidden) }
        let cut = sides(of: frame)
        if cut.isEmpty { return nil }
        let part = frame.intersection(area)
        if part.isEmpty { return Seen(cut: cut) }
        let whole = part.integral
        return Seen(x: Int(whole.minX), y: Int(whole.minY), width: Int(whole.width), height: Int(whole.height), cut: cut)
    }

    /// The window for what is inside an element. Lists clip what is in them. A table gives the cells it
    /// hasn't loaded their real frames, but puts what is inside them at its own top.
    func inside(_ element: any XCUIElementSnapshot) -> Window {
        let clips = [.scrollView, .table, .collectionView, .webView].contains(element.elementType)
        guard hidden == nil, clips || element.elementType == .cell, !element.frame.isEmpty else { return self }
        let part = element.frame.intersection(area)
        if part.isEmpty { return Window(area: area, hidden: sides(of: element.frame)) }
        return clips ? Window(area: part) : self
    }
}

private struct Element: Encodable {
    let label: String
    let id: String
    var role: String
    var value: String?
    /// Left out of the reply unless true.
    var selected: Bool?
    let x: Int
    let y: Int
    let width: Int
    let height: Int
    var order = 0
    var end = 0
    let blocks: Bool
    var seen: Seen?

    /// The line that says a system dialog is up, ahead of the dialog's own elements.
    init(systemDialog title: String, frame: CGRect) {
        label = title.isEmpty ? "System dialog" : title
        id = ""
        role = "system-dialog"
        value = nil
        blocks = false
        x = Int(frame.minX)
        y = Int(frame.minY)
        width = Int(frame.width)
        height = Int(frame.height)
    }

    var isField: Bool { ["text-field", "secure-text-field", "text-view", "search-field"].contains(role) }

    init?(_ snapshot: any XCUIElementSnapshot, on screen: CGRect) {
        var frame = snapshot.frame.intersection(screen).integral
        // The emoji and dictation strip below a docked keyboard is outside the keyboard's own frame.
        if snapshot.elementType == .keyboard, !frame.isNull, frame.maxY > screen.height * 3 / 4 {
            frame.size.height = screen.maxY - frame.minY
        }
        guard !frame.isNull, !frame.isInfinite, !frame.isEmpty else { return nil }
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
        case .toolbar: "toolbar"
        case .keyboard: "keyboard"
        case .other: "other"
        default: "xctest-\(snapshot.elementType.rawValue)"
        }
        // A field with no label of its own is known by its placeholder.
        label = switch snapshot.elementType {
        case .textField, .secureTextField, .textView, .searchField:
            snapshot.label.isEmpty ? snapshot.placeholderValue ?? "" : snapshot.label
        default: snapshot.label
        }
        // The value of an element of the app's own (.other) goes through customValues in ios.go.
        value = switch snapshot.elementType {
        case .textField, .secureTextField, .textView, .searchField, .switch, .other:
            (snapshot.value as? String).flatMap { $0.isEmpty || $0 == snapshot.placeholderValue ? nil : $0 }
        default: nil
        }
        selected = snapshot.isSelected ? true : nil
        blocks = switch snapshot.elementType {
        case .button, .link, .switch, .cell, .tab, .key, .textField, .secureTextField, .textView, .searchField,
             .slider, .segmentedControl: true
        default: false
        }
        x = Int(frame.minX)
        y = Int(frame.minY)
        width = Int(frame.width)
        height = Int(frame.height)
    }
}

private struct Reply: Encodable {
    var id = 0
    var elements: [Element] = []
    var frame_unit = "point"
    /// The height of the screen a snapshot was read from.
    var height = 0
    var error: String?
    var not_sent = false
    /// A line for the caller about an action that worked.
    var note: String?
    /// Set by open when the app was not running.
    var cold = false
    /// Set by attach when the app is in front.
    var foreground = false

    static func notSent(_ error: String) -> Reply { Reply(error: error, not_sent: true) }
}

/// The connection to the owning process. Messages are one JSON object per line.
private final class Connection {
    private let descriptor: Int32
    private var buffer = Data()
    private let chunkSize = 64 * 1024

    init?(path: String) {
        descriptor = socket(AF_UNIX, SOCK_STREAM, 0)
        guard descriptor >= 0 else { return nil }
        var enabled: Int32 = 1
        setsockopt(descriptor, SOL_SOCKET, SO_NOSIGPIPE, &enabled, socklen_t(MemoryLayout<Int32>.size))
        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(path.utf8)
        guard bytes.count < MemoryLayout.size(ofValue: address.sun_path) else {
            close(descriptor)
            return nil
        }
        withUnsafeMutableBytes(of: &address.sun_path) { $0.copyBytes(from: bytes) }
        let connected = withUnsafePointer(to: &address) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                connect(descriptor, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard connected == 0 else {
            close(descriptor)
            return nil
        }
    }

    deinit { close(descriptor) }

    /// False once the owner has closed its end or died.
    var isOpen: Bool {
        var byte: UInt8 = 0
        let count = recv(descriptor, &byte, 1, MSG_PEEK | MSG_DONTWAIT)
        return count > 0 || (count < 0 && (errno == EAGAIN || errno == EINTR))
    }

    /// Waits up to the timeout for a whole line.
    func readLine(timeout milliseconds: Int32) -> Data? {
        if let line = bufferedLine() { return line }
        var poller = pollfd(fd: descriptor, events: Int16(POLLIN), revents: 0)
        guard poll(&poller, 1, milliseconds) > 0 else { return nil }
        var chunk = [UInt8](repeating: 0, count: chunkSize)
        let count = read(descriptor, &chunk, chunkSize)
        guard count > 0 else { return nil }
        buffer.append(contentsOf: chunk[..<count])
        return bufferedLine()
    }

    private func bufferedLine() -> Data? {
        guard let end = buffer.firstIndex(of: UInt8(ascii: "\n")) else { return nil }
        let line = Data(buffer[buffer.startIndex..<end])
        buffer = Data(buffer[buffer.index(after: end)...])
        return line
    }

    func send(_ message: Data) -> Bool {
        let line = message + [UInt8(ascii: "\n")]
        return line.withUnsafeBytes { bytes in
            var sent = 0
            while sent < bytes.count {
                let count = write(descriptor, bytes.baseAddress! + sent, bytes.count - sent)
                if count < 0 && errno == EINTR { continue }
                guard count > 0 else { return false }
                sent += count
            }
            return true
        }
    }
}

/// Tells the simulator that a hardware keyboard is attached, which is what moves the software
/// keyboard off the screen. It comes back when this is undone while a field still has focus.
private final class SoftwareKeyboard {
    /// What had the focus when the keyboard was hidden.
    enum Focus {
        case field(any XCUIElementSnapshot)
        /// A field that the app hides from accessibility. `standIn` is the element that shows its value
        /// in its place, if it is known.
        case unseen(standIn: (any XCUIElementSnapshot)?)
        /// Another unseen field was tapped since.
        case moved
    }

    private typealias SetAttached = @convention(c) (Bool, UInt8) -> Void
    private let setAttached: SetAttached? = {
        let library = dlopen("/System/Library/PrivateFrameworks/GraphicsServices.framework/GraphicsServices", RTLD_NOW)
        return dlsym(library, "GSEventSetHardwareKeyboardAttached").map { unsafeBitCast($0, to: SetAttached.self) }
    }()
    private let wait: TimeInterval = 2
    private let menuWait: TimeInterval = 1
    private(set) var hidden = false
    /// Nil while the keyboard isn't hidden, or when XCTest can't tell elements apart.
    var focus: Focus?

    func isUp(in app: XCUIApplication) -> Bool {
        let keyboard = app.keyboards.firstMatch
        return keyboard.exists && keyboard.frame.intersects(app.frame)
    }

    func hide(in app: XCUIApplication) -> Reply {
        guard isUp(in: app) else { return .notSent("no keyboard is up") }
        guard let setAttached else { return .notSent("this Xcode has no way to hide the keyboard") }
        dismissEditMenu(in: app)
        setAttached(true, 0)
        hidden = true
        let deadline = Date().addingTimeInterval(wait)
        while isUp(in: app) {
            if Date() > deadline {
                show()
                return .notSent("the keyboard did not go away")
            }
            Thread.sleep(forTimeInterval: 0.05)
        }
        return Reply()
    }

    /// A field's edit menu (Paste, AutoFill) outlives its keyboard. A tap in the field closes it.
    private func dismissEditMenu(in app: XCUIApplication) {
        let item = app.menuItems.firstMatch
        guard item.exists else { return }
        let focused = app.descendants(matching: .any)
            .matching(NSPredicate(format: "hasKeyboardFocus == true")).firstMatch
        let fields: [XCUIElement.ElementType] = [.textField, .secureTextField, .searchField, .textView]
        guard focused.exists, fields.contains(focused.elementType), focused.isHittable else { return }
        let frame = focused.frame
        let middle = CGPoint(x: frame.midX, y: frame.midY)
        guard !app.menuItems.allElementsBoundByIndex.contains(where: { $0.frame.contains(middle) }) else { return }
        focused.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        let deadline = Date().addingTimeInterval(menuWait)
        while item.exists, Date() < deadline {
            Thread.sleep(forTimeInterval: 0.05)
        }
    }

    /// Undoes a hide by an earlier runner that was ended before it could.
    func reset() {
        setAttached?(false, 0)
    }

    func show() {
        guard hidden else { return }
        setAttached?(false, 0)
        hidden = false
        focus = nil
    }
}

/// XCTest's own calls for typing, which Apple doesn't publish.
@objc private protocol TypingTarget {
    @objc(_dispatchEvent:eventBuilder:)
    func dispatch(_ name: String, builder: @escaping (AnyObject, NSErrorPointer) -> AnyObject?)
    @objc(_focusValidForElementSnapshot:error:)
    func isFocusValid(for snapshot: AnyObject, error: NSErrorPointer) -> Bool
    @objc(_resolvedDisplayIDForSnapshot:)
    func displayID(for snapshot: AnyObject) -> UInt32
}

@objc private protocol TypingPath {
    @objc(typeText:atOffset:typingSpeed:shouldRedact:)
    func type(_ text: String, atOffset offset: Double, speed: UInt, shouldRedact: Bool)
}

@objc private protocol TypingEvent {
    @objc(addPointerEventPath:)
    func add(_ path: AnyObject)
}

/// Types the way `typeText` does, with XCTest's own flag that keeps the text out of its logs and the
/// simulator's system log. `typeText` sets that flag only for an element looked up as a secure field.
private struct RedactedTyping {
    private typealias NamedInit =
        @convention(c) (Unmanaged<AnyObject>, Selector, NSString, UInt32) -> Unmanaged<AnyObject>?

    /// Shown in the logs instead of the text, so it says nothing about it.
    private let name = "Type text"
    /// Keys a second, the same as `typeText`.
    private let speed: UInt = 60
    private let app: XCUIApplication
    private let pathClass: NSObject.Type
    private let eventClass: NSObject.Type
    private let initPath = NSSelectorFromString("initForTextInput")
    private let initEvent = NSSelectorFromString("initWithName:displayID:")

    /// Nil on an Xcode without one of the calls.
    init?(_ app: XCUIApplication) {
        guard let pathClass = NSClassFromString("XCPointerEventPath") as? NSObject.Type,
              let eventClass = NSClassFromString("XCSynthesizedEventRecord") as? NSObject.Type,
              app.responds(to: #selector(TypingTarget.dispatch(_:builder:))),
              app.responds(to: #selector(TypingTarget.isFocusValid(for:error:))),
              app.responds(to: #selector(TypingTarget.displayID(for:))),
              pathClass.instancesRespond(to: initPath),
              pathClass.instancesRespond(to: #selector(TypingPath.type(_:atOffset:speed:shouldRedact:))),
              eventClass.instancesRespond(to: initEvent),
              eventClass.instancesRespond(to: #selector(TypingEvent.add(_:))) else { return nil }
        self.app = app
        self.pathClass = pathClass
        self.eventClass = eventClass
    }

    func type(_ text: String) {
        unsafeBitCast(app, to: TypingTarget.self).dispatch(name) { snapshot, error in
            let target = unsafeBitCast(app, to: TypingTarget.self)
            guard target.isFocusValid(for: snapshot, error: error) else { return nil }
            return event(typing: text, on: target.displayID(for: snapshot))
        }
    }

    private func event(typing text: String, on display: UInt32) -> AnyObject? {
        // An init takes over the object from alloc and returns one that the caller owns.
        let allocate = NSSelectorFromString("alloc")
        guard let path = pathClass.perform(allocate)?.takeUnretainedValue().perform(initPath)?.takeRetainedValue(),
              let empty = eventClass.perform(allocate),
              let method = eventClass.instanceMethod(for: initEvent),
              let event = unsafeBitCast(method, to: NamedInit.self)(empty, initEvent, name as NSString, display)?
                  .takeRetainedValue() else { return nil }
        unsafeBitCast(path, to: TypingPath.self).type(text, atOffset: 0, speed: speed, shouldRedact: true)
        unsafeBitCast(event, to: TypingEvent.self).add(path)
        return event
    }
}

/// One touch of a burst. Times are in seconds, and `at` counts from the start of the event.
private struct BurstTouch: Decodable {
    let x: Double
    let y: Double
    let at: Double
    let hold: Double
}

@objc private protocol TouchPath {
    @objc(liftUpAtOffset:)
    func lift(atOffset offset: Double)
}

/// XCTest's connection to the process that makes the touches.
@objc private protocol EventSender {
    @objc(synthesizeEvent:completion:)
    func synthesize(
        _ event: AnyObject, completion: @escaping @Sendable @convention(block) (Bool, NSError?) -> Void
    ) -> AnyObject?
}

@objc private protocol IdleTarget {
    @objc(_waitForQuiescenceAsPreEvent:)
    func waitUntilIdle(beforeEvent: Bool)
}

/// How an event ended. The answer comes on another thread.
private nonisolated final class Confirmation: @unchecked Sendable {
    private let lock = NSLock()
    private var failure: String?
    func fail(_ reason: String) { lock.withLock { failure = reason } }
    var reason: String? { lock.withLock { failure } }
}

/// Sends many touches as one event of XCTest's own, one path for each touch.
///
/// The simulator skips the time when no finger is down and rounds a press to whole 60 Hz frames. So a
/// gap is kept only by a press that lasts until just before the next touch. A press that ends exactly
/// when the next one starts adds touches nobody asked for.
private struct TouchBurst {
    private typealias NamedInit =
        @convention(c) (Unmanaged<AnyObject>, Selector, NSString, UInt32) -> Unmanaged<AnyObject>?
    private typealias TouchInit =
        @convention(c) (Unmanaged<AnyObject>, Selector, CGPoint, Double) -> Unmanaged<AnyObject>?

    private let app: XCUIApplication
    private let pathClass: NSObject.Type
    private let eventClass: NSObject.Type
    private let initTouch = NSSelectorFromString("initForTouchAtPoint:offset:")
    private let initEvent = NSSelectorFromString("initWithName:displayID:")
    private static let signatures = [
        "initForTouchAtPoint:offset:": "@40@0:8{CGPoint=dd}16d32",
        "liftUpAtOffset:": "v24@0:8d16",
    ]

    /// Nil on an Xcode without one of the calls, or with another signature.
    init?(_ app: XCUIApplication) {
        guard let pathClass = NSClassFromString("XCPointerEventPath") as? NSObject.Type,
              let eventClass = NSClassFromString("XCSynthesizedEventRecord") as? NSObject.Type,
              app.responds(to: #selector(TypingTarget.dispatch(_:builder:))),
              app.responds(to: #selector(TypingTarget.displayID(for:))),
              eventClass.instancesRespond(to: initEvent),
              eventClass.instancesRespond(to: #selector(TypingEvent.add(_:))) else { return nil }
        for (selector, expected) in Self.signatures {
            guard let method = class_getInstanceMethod(pathClass, NSSelectorFromString(selector)),
                  let types = method_getTypeEncoding(method), String(cString: types) == expected else { return nil }
        }
        self.app = app
        self.pathClass = pathClass
        self.eventClass = eventClass
    }

    /// Whether `sendNow` can be used. False on an Xcode without one of its calls, or with another signature.
    var canSendNow: Bool {
        Self.has("XCTRunnerDaemonSession", "sharedSession", "@16@0:8", ofClass: true) &&
            Self.has("XCTRunnerDaemonSession", "synthesizeEvent:completion:", "@32@0:8@16@?24") &&
            Self.has("XCUIApplication", "_waitForQuiescenceAsPreEvent:", "v20@0:8B16") &&
            Self.has("XCUIApplication", "interfaceOrientation", "q16@0:8") &&
            Self.has("XCUIScreen", "displayID", "q16@0:8")
    }

    private static func has(_ type: String, _ selector: String, _ expected: String, ofClass: Bool = false) -> Bool {
        let find = ofClass ? class_getClassMethod : class_getInstanceMethod
        guard let type = NSClassFromString(type), let method = find(type, NSSelectorFromString(selector)),
              let types = method_getTypeEncoding(method) else { return false }
        return String(cString: types) == expected
    }

    enum Sent {
        /// Nothing was sent, and nothing will be.
        case no
        case yes
        /// The touch went out, but how it ended is not known. It must not be sent again.
        case unknown(String)
    }

    /// Sends one tap without the snapshot of the app that XCTest takes before each of its own events. The
    /// caller waits until the app is idle before and after it, and knows that the app is upright.
    func sendNow(at point: CGPoint) -> Sent {
        guard canSendNow, let touch = path(BurstTouch(x: point.x, y: point.y, at: 0, hold: Self.tapLength)),
              let display = XCUIScreen.main.value(forKey: "displayID") as? NSNumber,
              let event = event("Tap", of: [touch], on: display.uint32Value),
              let connection = NSClassFromString("XCTRunnerDaemonSession") as? NSObject.Type,
              let sender = connection.perform(NSSelectorFromString("sharedSession"))?.takeUnretainedValue()
        else { return .no }
        let ended = XCTestExpectation(description: "the tap ended")
        let confirmation = Confirmation()
        _ = unsafeBitCast(sender, to: EventSender.self).synthesize(event) { landed, error in
            if !landed { confirmation.fail(error?.localizedDescription ?? "no reason given") }
            ended.fulfill()
        }
        guard XCTWaiter().wait(for: [ended], timeout: Self.confirmationLimit) == .completed else {
            return .unknown("the simulator did not confirm the tap")
        }
        return confirmation.reason.map { .unknown("the simulator reported a problem with the tap: \($0)") } ?? .yes
    }

    /// How long XCTest's own tap presses.
    private static let tapLength: TimeInterval = 0.05
    private static let confirmationLimit: TimeInterval = 10

    func waitUntilIdle(beforeEvent: Bool) {
        unsafeBitCast(app, to: IdleTarget.self).waitUntilIdle(beforeEvent: beforeEvent)
    }

    /// Returns false, with nothing sent, if the touches could not be made. Once sent, they all land, even
    /// if this process is killed. Returns about half a second after the last one.
    func send(_ touches: [BurstTouch]) -> Bool {
        let paths = touches.compactMap(path)
        guard paths.count == touches.count else { return false }
        let name = "Tap several"
        var sent = false
        unsafeBitCast(app, to: TypingTarget.self).dispatch(name) { snapshot, _ in
            let display = unsafeBitCast(app, to: TypingTarget.self).displayID(for: snapshot)
            guard let event = event(name, of: paths, on: display) else { return nil }
            sent = true
            return event
        }
        return sent
    }

    /// Whether points of the app are also points of the upright screen, which a burst counts in. In
    /// landscape its touches would land somewhere else.
    var isUpright: Bool {
        let turned: ClosedRange = 2...4
        if let orientation, turned.contains(orientation) { return false }
        return app.frame.width <= app.frame.height
    }

    /// Whether the screen is upright now. It asks the simulator each time, and an unknown answer is a no.
    var isPortrait: Bool { orientation == UIInterfaceOrientation.portrait.rawValue }

    private var orientation: Int? {
        let key = "interfaceOrientation"
        return app.responds(to: NSSelectorFromString(key)) ? app.value(forKey: key) as? Int : nil
    }

    // An init takes over the object from alloc and returns one that the caller owns.
    private let allocate = NSSelectorFromString("alloc")

    private func path(_ touch: BurstTouch) -> AnyObject? {
        guard let blank = pathClass.perform(allocate),
              let make = pathClass.instanceMethod(for: initTouch),
              let path = unsafeBitCast(make, to: TouchInit.self)(
                  blank, initTouch, CGPoint(x: touch.x, y: touch.y), touch.at)?.takeRetainedValue() else { return nil }
        unsafeBitCast(path, to: TouchPath.self).lift(atOffset: touch.at + touch.hold)
        return path
    }

    private func event(_ name: String, of paths: [AnyObject], on display: UInt32) -> AnyObject? {
        guard let blank = eventClass.perform(allocate),
              let make = eventClass.instanceMethod(for: initEvent),
              let event = unsafeBitCast(make, to: NamedInit.self)(blank, initEvent, name as NSString, display)?
                  .takeRetainedValue() else { return nil }
        for path in paths { unsafeBitCast(event, to: TypingEvent.self).add(path) }
        return event
    }
}

/// Limits how long XCTest waits for an app to be idle, before and after every event and when an app is
/// opened. An app that never stops animating, or whose main thread is busy, is never idle, and XCTest
/// would wait for a minute each time. It goes on after its own limit in the same way.
private enum IdleWait {
    private typealias Wait = @convention(c) (AnyObject, Selector, Bool, Bool, Bool) -> Void
    private typealias SetTimeout = @convention(c) (Double) -> Void
    private typealias GetTimeout = @convention(c) () -> Double

    private static let limit: TimeInterval = 3
    /// The limit for an app that was not idle by the end of the last wait.
    private static let restlessLimit: TimeInterval = 1
    nonisolated(unsafe) static var isRestless = false

    /// Does nothing on an Xcode without one of the private calls, or with another signature.
    static func install() {
        let wait = NSSelectorFromString("waitForQuiescenceIncludingAnimationsIdle:usingActivity:isPreEvent:")
        guard let process = NSClassFromString("XCUIApplicationProcess"),
              let method = class_getInstanceMethod(process, wait),
              let types = method_getTypeEncoding(method), String(cString: types) == "v28@0:8B16B20B24",
              let library = dlopen(nil, RTLD_NOW),
              let set = dlsym(library, "_XCTSetApplicationStateTimeout").map({ unsafeBitCast($0, to: SetTimeout.self) }),
              let get = dlsym(library, "_XCTApplicationStateTimeout").map({ unsafeBitCast($0, to: GetTimeout.self) })
        else { return }
        let original = unsafeBitCast(method_getImplementation(method), to: Wait.self)
        let limited: @convention(block) (AnyObject, Bool, Bool, Bool) -> Void = { process, animations, activity, before in
            let usual = get()
            let allowed = min(usual, isRestless ? restlessLimit : limit)
            set(allowed)
            defer { set(usual) }
            let start = Date()
            original(process, wait, animations, activity, before)
            isRestless = Date().timeIntervalSince(start) >= allowed
        }
        method_setImplementation(method, imp_implementationWithBlock(limited))
        // XCTest samples an app that isn't idle for its report, which takes seconds and which nobody reads.
        let sample = NSSelectorFromString("shouldSkipSpindumpInQuiescence")
        if let method = class_getInstanceMethod(process, sample) {
            let skip: @convention(block) (AnyObject) -> Bool = { _ in true }
            method_setImplementation(method, imp_implementationWithBlock(skip))
        }
    }
}

private struct Lease {
    let root: URL
    let connection: Connection
    private let staleInterval: TimeInterval = 3

    var isActive: Bool {
        guard connection.isOpen,
              !FileManager.default.fileExists(atPath: root.appending(path: "stop").path),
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
        let environment = ProcessInfo.processInfo.environment
        let directory = try XCTUnwrap(environment["NIDUS_DEVICE_IPC"])
        let socket = try XCTUnwrap(environment["NIDUS_DEVICE_SOCKET"])
        let root = URL(filePath: directory, directoryHint: .isDirectory)
        let decoder = JSONDecoder()
        let encoder = JSONEncoder()
        let leaseCheckInterval: Int32 = 50
        let connection = try XCTUnwrap(Connection(path: socket))
        let lease = Lease(root: root, connection: connection)
        let session = Session(lease: lease)
        if environment["NIDUS_DEVICE_TEST_PATIENT"] == nil { IdleWait.install() }
        defer { session.keyboard.show() }
        while lease.isActive {
            guard let line = connection.readLine(timeout: leaseCheckInterval) else {
                await Task.yield()
                continue
            }
            let command = try decoder.decode(Command.self, from: line)
            var reply: Reply
            do {
                reply = try session.perform(command)
            } catch {
                reply = Reply(error: error.localizedDescription)
            }
            reply.id = command.id
            guard try connection.send(encoder.encode(reply)) else { return }
        }
    }

}

private final class Session {
    private let lease: Lease
    private let backWait: TimeInterval = 1
    private let holdDuration: TimeInterval = 1
    /// How long a tapped field may take to get the keyboard's focus.
    private let focusWait: TimeInterval = 2
    private let clearAttempts = 3
    private let wouldLogSecret = """
        that is or may be a password field, and with this Xcode the text would be written to the simulator's \
        logs, so nothing was typed
        """
    private let notInFront = "the app opened in this session is not in the foreground"
    private let dialogAppeared = "a system dialog appeared over the app. Run see, then tap one of its buttons."
    private let dialogGone = "the system dialog is gone. Run see for the screen."
    private let burstTurned = "taps works only in portrait on iOS, and the app is in landscape. Use tap for each one."
    private let noBurst = "this Xcode has no way to send several taps at once. Use tap for each one."
    private let typedTextLogged = "This Xcode writes typed text to the simulator's logs, this text too."
    /// A swipe up or down with no points covers the middle half of the screen, clear of the edges
    /// that open Notification Center, Control Center, Home or the app switcher.
    private let verticalSwipeTop = 0.25
    private let verticalSwipeBottom = 0.75
    /// An idle check that takes longer than this waited for something.
    private let idleThreshold: TimeInterval = 0.05
    private var app: XCUIApplication?
    let keyboard = SoftwareKeyboard()
    /// System alerts, such as permission prompts, belong to SpringBoard and are not in the app's tree.
    private let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
    /// Whether the last snapshot was of a system dialog, which is what a tap's point refers to.
    private var readDialog = false
    /// The app or SpringBoard as the last snapshot showed it, which is what a tap's point refers to.
    private var lastRead: (target: XCUIApplication, frame: CGRect)?
    /// The frame of the whole upright screen, once it is known.
    private var uprightScreen: CGRect?
    /// Where the last tap landed in the app, until something else moves the screen.
    private var lastTap: CGPoint?
    /// How long the keyboard may take to come back.
    private let keyboardWait: TimeInterval = 1

    init(lease: Lease) {
        self.lease = lease
    }

    func perform(_ command: Command) throws -> Reply {
        try lease.check()
        if command.op == "reset" {
            keyboard.show()
            app = nil
            lastRead = nil
            readDialog = false
            lastTap = nil
            IdleWait.isRestless = false
            // The answer has to come from a runner that can still reach the simulator's UI.
            guard springboard.state != .unknown else { return Reply(error: "the simulator's UI is not reachable") }
            return Reply()
        }
        if command.op == "show-keyboard" {
            keyboard.reset()
            return Reply()
        }
        if command.op == "attach" {
            // Reads an app that is running already, without starting it or bringing it to the front.
            guard let bundle = command.app, !bundle.isEmpty else { return .notSent("attach requires an app bundle identifier") }
            let target = XCUIApplication(bundleIdentifier: bundle)
            app = target
            lastRead = nil
            return Reply(foreground: target.state == .runningForeground)
        }
        if command.op == "open" {
            guard let bundle = command.app, !bundle.isEmpty else {
                return .notSent("open requires an app bundle identifier")
            }
            let target = XCUIApplication(bundleIdentifier: bundle)
            try lease.check()
            keyboard.show()
            let cold = target.state == .notRunning
            IdleWait.isRestless = false
            target.activate()
            app = target
            lastRead = nil
            lastTap = nil
            return Reply(cold: cold)
        }
        if command.op == "home" {
            try lease.check()
            XCUIDevice.shared.press(.home)
            // The home screen belongs to SpringBoard, so the next reads are of it until an app is opened.
            app = springboard
            lastRead = nil
            readDialog = false
            return Reply()
        }
        guard let app else { return .notSent("open an app first") }
        let dialog = systemDialog()
        guard dialog != nil || app.state == .runningForeground else {
            return .notSent(notInFront)
        }
        if let dialog {
            switch command.op {
            case "snapshot":
                if let elements = try read(dialog: dialog) {
                    readDialog = true
                    return Reply(elements: elements)
                }
            case "tap", "taps", "hold":
                guard readDialog else {
                    return .notSent(dialogAppeared)
                }
            default:
                return .notSent("a system dialog is over the app. Tap one of its buttons first.")
            }
        } else if readDialog, ["tap", "taps", "hold"].contains(command.op) {
            return .notSent(dialogGone)
        }
        if command.op == "snapshot" { readDialog = false }
        if ["swipe", "scroll", "back", "fill"].contains(command.op) { lastTap = nil }

        switch command.op {
        case "snapshot":
            if command.quick != true { try showKeyboardIfFocusMoved(in: app) }
            var reply = try read(app)
            if command.idle == true {
                // XCTest's wait after an event can end before the animation it causes has begun.
                let start = Date()
                waitUntilIdle(app)
                if Date().timeIntervalSince(start) > idleThreshold {
                    try lease.check()
                    reply = try read(app)
                }
            }
            return reply
        case "tap", "hold", "fill":
            guard let x = command.x, let y = command.y else {
                return .notSent("\(command.op) requires x and y")
            }
            let point = CGPoint(x: x, y: y)
            if command.op == "fill" {
                keyboard.show()
                return try fill(command.text ?? "", at: point, in: app)
            }
            let target = dialog == nil ? app : springboard
            if command.op == "tap", let reply = try quickTap(at: point, in: target, dialog: dialog != nil) { return reply }
            let frame = target.frame
            guard frame.contains(point) else {
                return .notSent("the element is outside the app")
            }
            let origin = target.coordinate(withNormalizedOffset: CGVector(dx: 0, dy: 0))
            let place = origin.withOffset(CGVector(dx: point.x - frame.minX, dy: point.y - frame.minY))
            try lease.check()
            if dialog == nil { noteTap(at: point, in: app) }
            if command.op == "hold" {
                place.press(forDuration: holdDuration)
            } else {
                place.tap()
            }
            return Reply()
        case "taps":
            guard let touches = command.touches, !touches.isEmpty else { return .notSent("taps requires touches") }
            let target = dialog == nil ? app : springboard
            let frame = target.frame
            guard touches.allSatisfy({ frame.contains(CGPoint(x: $0.x, y: $0.y)) }) else {
                return .notSent("an element is outside the app")
            }
            guard let burst = TouchBurst(target) else { return .notSent(noBurst) }
            guard burst.isUpright else { return .notSent(burstTurned) }
            try lease.check()
            if dialog == nil, let last = touches.last { noteTap(at: CGPoint(x: last.x, y: last.y), in: app) }
            return burst.send(touches) ? Reply() : .notSent(noBurst)
        case "hide-keyboard":
            try lease.check()
            let reply = keyboard.hide(in: app)
            // Also when it was hidden already, because the focus may have moved since.
            if keyboard.hidden { keyboard.focus = (try? app.snapshot()).flatMap(focus) }
            return reply
        case "swipe":
            let origin = app.coordinate(withNormalizedOffset: CGVector(dx: 0, dy: 0))
            let frame = app.frame
            var from = app.coordinate(withNormalizedOffset: CGVector(dx: command.direction == "left" ? 0.85 : 0.15, dy: 0.5))
            var to = app.coordinate(withNormalizedOffset: CGVector(dx: command.direction == "left" ? 0.15 : 0.85, dy: 0.5))
            let vertical = command.direction == "up" || command.direction == "down"
            if vertical {
                let up = command.direction == "up"
                from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: up ? verticalSwipeBottom : verticalSwipeTop))
                to = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: up ? verticalSwipeTop : verticalSwipeBottom))
            }
            if let x2 = command.x2, let y2 = command.y2, let x = command.x, let y = command.y {
                from = origin.withOffset(CGVector(dx: CGFloat(x) - frame.minX, dy: CGFloat(y) - frame.minY))
                to = origin.withOffset(CGVector(dx: CGFloat(x2) - frame.minX, dy: CGFloat(y2) - frame.minY))
            }
            try lease.check()
            from.press(forDuration: 0.05, thenDragTo: to, withVelocity: vertical ? .default : .fast, thenHoldForDuration: 0)
            return Reply()
        case "back":
            // A screen that is still animating in has no hittable Back button yet.
            let deadline = Date().addingTimeInterval(backWait)
            var candidates: [XCUIElement] = []
            repeat {
                candidates = app.buttons.matching(
                    NSPredicate(format: "identifier == %@ OR label == %@", "BackButton", "Back")
                ).allElementsBoundByIndex.filter(\.isHittable)
            } while candidates.count != 1 && Date() < deadline
            guard candidates.count == 1, let button = candidates.first else {
                return .notSent("there is no single Back button on this screen. Tap a ref instead.")
            }
            try lease.check()
            button.tap()
            return Reply()
        case "scroll":
            let down = command.direction == "down"
            let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: down ? 0.7 : 0.3))
            let to = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: down ? 0.3 : 0.7))
            try lease.check()
            from.press(forDuration: 0.05, thenDragTo: to, withVelocity: .default, thenHoldForDuration: 0.2)
            return Reply()
        default:
            return Reply(error: "unsupported iOS operation: \(command.op)")
        }
    }

    /// Taps without XCTest's own snapshot, which is most of a tap's time in an app with a large screen. Nil
    /// means that nothing was sent and XCTest has to make the tap: it works out where a point is on a screen
    /// that isn't upright, or in an app that doesn't fill it.
    private func quickTap(at point: CGPoint, in target: XCUIApplication, dialog: Bool) throws -> Reply? {
        guard let lastRead, lastRead.target === target, lastRead.frame.contains(point),
              let burst = TouchBurst(target), burst.canSendNow else { return nil }
        try lease.check()
        let start = Date()
        burst.waitUntilIdle(beforeEvent: true)
        if Date().timeIntervalSince(start) > idleThreshold {
            // The screen may have changed meanwhile.
            guard (systemDialog() != nil) == dialog else { return .notSent(dialog ? dialogGone : dialogAppeared) }
        }
        guard dialog || target.state == .runningForeground else { return .notSent(notInFront) }
        if !dialog { noteTap(at: point, in: target) }
        try lease.check()
        // Asked last, because the screen can turn between the read and the tap.
        guard lastRead.frame == upright(), burst.isPortrait else { return nil }
        switch burst.sendNow(at: point) {
        case .no: return nil
        case .unknown(let reason): return Reply(error: reason)
        case .yes:
            burst.waitUntilIdle(beforeEvent: false)
            return Reply()
        }
    }

    /// The frame of the whole screen, or nil if it was never seen upright.
    private func upright() -> CGRect? {
        if uprightScreen == nil {
            let frame = springboard.frame
            if frame.width <= frame.height { uprightScreen = frame }
        }
        return uprightScreen
    }

    /// Brings a hidden keyboard back once another field has the focus, or none. XCTest lists the hidden
    /// keyboard, below the screen, for as long as any field has the focus.
    private func showKeyboardIfFocusMoved(in app: XCUIApplication) throws {
        guard keyboard.hidden else { return }
        if app.keyboards.count == 0 { return keyboard.show() }
        guard let before = keyboard.focus else { return }
        let screen = try app.snapshot()
        let focused = elements(in: screen, where: hasKeyboardFocus).last
        switch before {
        case .field(let field):
            if let focused, isSameElement(focused, field) { return }
        case .unseen(let standIn):
            guard focused != nil || standIn.map({ !isShown($0, in: screen) }) ?? false else { return }
        case .moved: break
        }
        keyboard.show()
        let deadline = Date().addingTimeInterval(keyboardWait)
        while !keyboard.isUp(in: app), Date() < deadline {
            Thread.sleep(forTimeInterval: 0.05)
        }
        waitUntilIdle(app)
    }

    /// What has the keyboard's focus, or nil if XCTest can't recognize that element again.
    private func focus(in screen: any XCUIElementSnapshot) -> SoftwareKeyboard.Focus? {
        if let focused = elements(in: screen, where: hasKeyboardFocus).last {
            return isSameElement(focused, focused) ? .field(focused) : nil
        }
        let candidates = elements(in: screen, where: mayStandIn)
        let tapped = candidates.last { element in lastTap.map(element.frame.contains) ?? false }
        return .unseen(standIn: tapped ?? (candidates.count == 1 ? candidates.first : nil))
    }

    /// Remembers a tap that is about to be sent. A move from one unseen field to another shows only by the tap
    /// on the other one's stand-in.
    private func noteTap(at point: CGPoint, in app: XCUIApplication) {
        lastTap = point
        guard keyboard.hidden, case .unseen(let standIn) = keyboard.focus, let screen = try? app.snapshot(),
              let tapped = elements(in: screen, where: mayStandIn).last(where: { $0.frame.contains(point) }) else { return }
        if let standIn, isSameElement(tapped, standIn) { return }
        // The keyboard comes back at the next read, because now it could come between the tap and its target.
        keyboard.focus = .moved
    }

    /// Whether an element could show the value of a field that is hidden from accessibility.
    private func mayStandIn(_ element: any XCUIElementSnapshot) -> Bool {
        element.elementType == .other && !element.label.isEmpty && (element.value as? String)?.isEmpty == false &&
            isSameElement(element, element)
    }

    private func isShown(_ element: any XCUIElementSnapshot, in screen: any XCUIElementSnapshot) -> Bool {
        !elements(in: screen) { isSameElement($0, element) }.isEmpty
    }

    /// The elements that pass the test, in paint order.
    private func elements(
        in element: any XCUIElementSnapshot, where test: (any XCUIElementSnapshot) -> Bool
    ) -> [any XCUIElementSnapshot] {
        (test(element) ? [element] : []) + element.children.flatMap { elements(in: $0, where: test) }
    }

    private func systemDialog() -> XCUIElement? {
        let alert = springboard.alerts.firstMatch
        return alert.exists ? alert : nil
    }

    /// The dialog's elements, or nil if it went away before it could be read.
    private func read(dialog: XCUIElement) throws -> [Element]? {
        guard let snapshot = try? dialog.snapshot() else {
            try lease.check()
            return nil
        }
        let screen = springboard.frame
        lastRead = (springboard, screen)
        var elements = [Element(systemDialog: snapshot.label, frame: snapshot.frame.intersection(screen).integral)]
        var order = 0
        appendChildren(of: snapshot, on: screen, in: Window(area: screen), order: &order, to: &elements)
        return elements
    }

    /// Picks the field from one read of the screen. An element found by its place in a list is looked up
    /// again on each use, and XCTest ends the runner if it isn't there then: Safari's address bar is a text
    /// field in one read and not in the next.
    private func fill(_ text: String, at point: CGPoint, in app: XCUIApplication) throws -> Reply {
        let screen = try app.snapshot()
        let fields = editableFields(in: screen)
        // Fields are in paint order, so the last one is on top.
        guard let field = fields.last(where: { $0.frame.contains(point) }), field.isEnabled else {
            return .notSent("that ref is not an editable field")
        }
        let typing = RedactedTyping(app)
        if typing == nil, !text.isEmpty, mayBeSecret(field) { return .notSent(wouldLogSecret) }
        let focusedBefore = fields.first(where: hasKeyboardFocus)
        let place = app.coordinate(withNormalizedOffset: CGVector(dx: 0, dy: 0))
            .withOffset(CGVector(dx: point.x - screen.frame.minX, dy: point.y - screen.frame.minY))

        /// The focused field, if it is certain to be the one that was picked.
        func picked() throws -> (any XCUIElementSnapshot)? {
            guard let focused = editableFields(in: try app.snapshot()).first(where: hasKeyboardFocus) else { return nil }
            if isSameElement(focused, field) { return focused }
            // An app can swap in another field when one is tapped.
            let replaced = focused.elementType == field.elementType && focused.frame.contains(point)
            if let focusedBefore, isSameElement(focused, focusedBefore) { return nil }
            return replaced ? focused : nil
        }

        try lease.check()
        place.tap()
        let deadline = Date().addingTimeInterval(focusWait)
        var focused = try picked()
        while focused == nil, Date() < deadline {
            Thread.sleep(forTimeInterval: 0.05)
            try lease.check()
            focused = try picked()
        }
        guard let focused else {
            return .notSent("""
                the field was tapped, but it did not get the keyboard's focus, so nothing was typed. \
                Something may be covering it. Run see before trying again.
                """)
        }
        if typing == nil, !text.isEmpty, mayBeSecret(focused) { return .notSent(wouldLogSecret) }
        // Keys go to the focused field. Sending them through the app doesn't look the field up again.
        let before = contents(of: focused)
        var remaining = before
        var attempts = 0
        // The simulator now and then drops Command-A, and then Delete takes one character.
        while remaining != nil, attempts < clearAttempts {
            attempts += 1
            try lease.check()
            app.typeKey("a", modifierFlags: .command)
            try lease.check()
            app.typeText(XCUIKeyboardKey.delete.rawValue)
            guard let cleared = try picked() else {
                return Reply(error: "the field lost the keyboard's focus while its text was cleared, and nothing was typed")
            }
            remaining = contents(of: cleared)
        }
        if let remaining {
            if remaining == before {
                return .notSent("the field was tapped, but its text could not be selected, so nothing was typed")
            }
            return Reply(error: "the field's text was only partly cleared and nothing was typed")
        }
        if !text.isEmpty {
            try lease.check()
            guard let typing else {
                app.typeText(text)
                return Reply(note: typedTextLogged)
            }
            typing.type(text)
        }
        return Reply()
    }

    /// Whether a field is a password field or could be one: some apps mask an ordinary field themselves.
    private func mayBeSecret(_ field: any XCUIElementSnapshot) -> Bool {
        if field.elementType == .secureTextField { return true }
        let masks = CharacterSet(charactersIn: "•●∙·*")
        return [field.value as? String, field.placeholderValue].contains { shown in
            guard let shown, !shown.isEmpty else { return false }
            return shown.unicodeScalars.allSatisfy(masks.contains)
        }
    }

    /// The fields that take text, in paint order.
    private func editableFields(in element: any XCUIElementSnapshot) -> [any XCUIElementSnapshot] {
        let types: [XCUIElement.ElementType] = [.textField, .secureTextField, .searchField, .textView]
        return (types.contains(element.elementType) ? [element] : []) + element.children.flatMap(editableFields)
    }

    private func hasKeyboardFocus(_ element: any XCUIElementSnapshot) -> Bool {
        attribute("hasKeyboardFocus", of: element) as? Bool ?? false
    }

    /// Whether two reads show the same element, wherever it is on the screen. False when XCTest can't tell.
    private func isSameElement(_ one: any XCUIElementSnapshot, _ other: any XCUIElementSnapshot) -> Bool {
        guard let first = attribute("accessibilityElement", of: one) as? NSObject else { return false }
        return first.isEqual(attribute("accessibilityElement", of: other))
    }

    /// An attribute that XCTest has but doesn't publish, or nil on an Xcode without it.
    private func attribute(_ name: String, of element: any XCUIElementSnapshot) -> Any? {
        let object = element as AnyObject
        guard object.responds(to: NSSelectorFromString(name)) else { return nil }
        return object.value(forKey: name)
    }

    /// The text in a field, or nil when it is empty or showing its placeholder.
    private func contents(of field: any XCUIElementSnapshot) -> String? {
        guard let value = field.value as? String, !value.isEmpty, value != field.placeholderValue else { return nil }
        return value
    }

    private func read(_ app: XCUIApplication) throws -> Reply {
        let snapshot = try app.snapshot()
        lastRead = (app, snapshot.frame)
        var elements: [Element] = []
        var order = 0
        appendChildren(of: snapshot, on: snapshot.frame, in: Window(area: snapshot.frame), order: &order, to: &elements)
        return Reply(elements: elements, height: Int(snapshot.frame.maxY))
    }

    /// Waits as XCTest does after an event, until the app is idle with no animations running.
    /// Does nothing on an Xcode without the private method, or when the wait after the last event already
    /// ran out: an app that never stops animating would hold up every read.
    private func waitUntilIdle(_ app: XCUIApplication) {
        if IdleWait.isRestless { return }
        let selector = NSSelectorFromString("_waitForQuiescence")
        guard app.responds(to: selector) else { return }
        app.perform(selector)
    }

    private func appendChildren(
        of parent: any XCUIElementSnapshot, on screen: CGRect, in window: Window, order: inout Int,
        to elements: inout [Element], inTabBar: Bool = false
    ) {
        let window = window.inside(parent)
        // A list draws its headers over its rows, wherever they are in the tree.
        let isList = parent.elementType == .table || parent.elementType == .collectionView
        var headerOrder = order
        if isList {
            headerOrder += parent.children.filter { $0.elementType == .cell }.reduce(0) { $0 + size(of: $1) }
        }
        defer { order = max(order, headerOrder) }
        for child in parent.children {
            if isList, child.elementType != .cell {
                append(child, on: screen, in: window, order: &headerOrder, to: &elements, inTabBar: inTabBar)
            } else {
                append(child, on: screen, in: window, order: &order, to: &elements, inTabBar: inTabBar)
            }
        }
    }

    /// How many elements there are in a part of the tree.
    private func size(of element: any XCUIElementSnapshot) -> Int {
        element.children.reduce(1) { $0 + size(of: $1) }
    }

    private func append(
        _ child: any XCUIElementSnapshot, on screen: CGRect, in window: Window, order: inout Int,
        to elements: inout [Element], inTabBar: Bool
    ) {
        order += 1
        var index: Int?
        let inTabBar = inTabBar || child.elementType == .tabBar
        if var element = Element(child, on: screen),
           !element.label.isEmpty || !element.id.isEmpty || element.isField || element.blocks || element.role == "keyboard" {
            // A tab bar's tabs are buttons to XCTest.
            if child.elementType == .tab || (inTabBar && child.elementType == .button) {
                element.role = "tab"
                element.value = child.isSelected ? "selected" : nil
            }
            element.order = order
            element.seen = window.seen(child.frame.intersection(screen))
            index = elements.count
            elements.append(element)
        }
        // The control inside a switch that is off screen reports a frame at the top of the screen.
        if child.elementType == .switch, Element(child, on: screen) == nil { return }
        appendChildren(of: child, on: screen, in: window, order: &order, to: &elements, inTabBar: inTabBar)
        if let index { elements[index].end = order }
    }
}
