// Agent Desk for Mac: a native window around the Agent Desk interface.
// It starts the local engine (agentdesk-server) if needed, signs in with
// the session cookie, and opens links outside the app in the browser.
import AppKit
import WebKit

let enginePort = 47321
let engineHost = "127.0.0.1"
// The title bar, as Claude Desktop has it: 44pt tall, the window buttons
// centred in it with the close button's centre 24pt from the left edge. The
// page's sidebar row is this bar (its --mac-bar and --mac-lights in styles.css).
let titleBarHeight: CGFloat = 44
let windowButtonsInset: CGFloat = 24
let titleBarHandlerName = "agentdeskTitlebar"
private let maxClearRects = 64
private let maxClearSide = 100_000.0 // page pixels

// Lets the transparent title bar strip drag the window. The page's own
// controls in the bar (the sidebar toggle, Sort, New session) are clear:
// clicks there pass through to the page.
final class DragStrip: NSView {
    var clear: [CGRect] = [] // in the superview's coordinates, like hitTest's point

    override func hitTest(_ point: NSPoint) -> NSView? {
        if clear.contains(where: { $0.contains(point) }) { return nil }
        return super.hitTest(point)
    }

    override func mouseDown(with event: NSEvent) {
        if event.clickCount == 2 {
            window?.performZoom(nil)
        } else {
            window?.performDrag(with: event)
        }
    }
}

// The page reports where its controls in the bar are ({ clear: [[x, y,
// width, height], ...] } in page pixels from the top left); the strip lets
// clicks there through.
final class TitleBarGlue: NSObject, WKScriptMessageHandler {
    weak var strip: DragStrip?
    weak var webView: WKWebView?

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard isEngineMainFrame(message),
              let body = message.body as? [String: Any], let list = body["clear"] as? [[Any]],
              let strip, let webView, let container = strip.superview
        else { return }
        let zoom = webView.pageZoom
        strip.clear = list.prefix(maxClearRects).compactMap { item in
            let n = item.compactMap { ($0 as? NSNumber).map(\.doubleValue) }.filter { $0.isFinite && abs($0) <= maxClearSide }
            guard n.count == 4, n[2] > 0, n[3] > 0 else { return nil }
            let r = CGRect(x: n[0] * zoom, y: n[1] * zoom, width: n[2] * zoom, height: n[3] * zoom)
            return container.convert(webView.isFlipped ? r : CGRect(x: r.minX, y: webView.bounds.height - r.maxY, width: r.width, height: r.height), from: webView)
        }
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate, WKNavigationDelegate, WKUIDelegate {
    var window: NSWindow!
    var webView: WKWebView!
    var browsers: [String: BrowserPane] = [:] // one browser per chat key
    var browserOrder: [String] = [] // least recently shown first
    var browserSlot: BrowserSlot? // where the page shows a browser now, if anywhere
    var terminals: [String: TerminalPane] = [:] // native SwiftTerm panes by slot id
    var terminalSlots: [String: TerminalSlot] = [:]
    var token = ""
    let notifier = Notifier()
    let titleBarGlue = TitleBarGlue()
    let terminalGlue = TerminalGlue()
    let pageLogGlue = PageLogGlue()
    private var lastWebCrash: Date?
    private var rapidWebCrashes = 0
    private var showingFailureAlert = false
    private var engineURL: URL { URL(string: "http://\(engineHost):\(enginePort)/?shell=mac")! }

    func applicationDidFinishLaunching(_ notification: Notification) {
        buildMenu()
        notifier.start()
        do {
            try runEngine(["ensure"])
            let token = try runEngine(["token"]).trimmingCharacters(in: .whitespacesAndNewlines)
            self.token = token
            openWindow(token: token)
        } catch {
            macLog("startup failed: \(error.localizedDescription)")
            fail(error.localizedDescription)
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    func applicationWillTerminate(_ notification: Notification) {
        closeAllTerminals()
    }

    func enginePath() -> String {
        if let bundled = Bundle.main.path(forResource: "agentdesk-server", ofType: nil) {
            return bundled
        }
        return NSHomeDirectory() + "/.local/bin/agentdesk-server"
    }

    @discardableResult
    func runEngine(_ args: [String]) throws -> String {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: enginePath())
        p.arguments = args
        let out = Pipe()
        let err = Pipe()
        p.standardOutput = out
        p.standardError = err
        try p.run()
        p.waitUntilExit()
        let text = String(data: out.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? ""
        if p.terminationStatus != 0 {
            let msg = String(data: err.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? "unknown error"
            throw NSError(domain: "AgentDesk", code: Int(p.terminationStatus), userInfo: [NSLocalizedDescriptionKey: msg])
        }
        return text
    }

    func openWindow(token: String) {
        let config = WKWebViewConfiguration()
        // Persistent, so display settings (width, zoom, sidebar) survive a relaunch.
        config.websiteDataStore = .default()
        terminalGlue.app = self
        config.userContentController.add(notifier, name: notifyHandlerName)
        config.userContentController.add(self, name: browserHandlerName)
        config.userContentController.add(terminalGlue, name: terminalHandlerName)
        config.userContentController.add(titleBarGlue, name: titleBarHandlerName)
        config.userContentController.add(pageLogGlue, name: pageLogHandlerName)
        config.userContentController.addUserScript(
            WKUserScript(source: pageLogScript, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        webView = WKWebView(frame: .zero, configuration: config)
        notifier.webView = webView
        webView.navigationDelegate = self
        webView.uiDelegate = self
        webView.underPageBackgroundColor = .windowBackgroundColor
        let saved = UserDefaults.standard.double(forKey: zoomKey)
        if saved > 0 { webView.pageZoom = CGFloat(saved) }

        window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 1280, height: 820),
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered, defer: false)
        window.title = "Agent Desk"
        window.titleVisibility = .hidden
        window.titlebarAppearsTransparent = true
        window.minSize = NSSize(width: 720, height: 480)
        window.setFrameAutosaveName("AgentDeskMain")
        if !window.setFrameUsingName("AgentDeskMain") { window.center() }

        // Subtle native macOS vibrancy backdrop behind the window chrome; the page
        // fills the window and native browser/terminal panes lay over their slots.
        let backdrop = NSVisualEffectView()
        backdrop.material = .underWindowBackground
        backdrop.blendingMode = .behindWindow
        backdrop.state = .followsWindowActiveState
        backdrop.translatesAutoresizingMaskIntoConstraints = false

        let container = FlippedView()
        webView.translatesAutoresizingMaskIntoConstraints = false
        let strip = DragStrip()
        titleBarGlue.strip = strip
        titleBarGlue.webView = webView
        strip.translatesAutoresizingMaskIntoConstraints = false
        container.addSubview(backdrop)
        container.addSubview(webView)
        container.addSubview(strip)
        NSLayoutConstraint.activate([
            backdrop.leadingAnchor.constraint(equalTo: container.leadingAnchor),
            backdrop.trailingAnchor.constraint(equalTo: container.trailingAnchor),
            backdrop.topAnchor.constraint(equalTo: container.topAnchor),
            backdrop.bottomAnchor.constraint(equalTo: container.bottomAnchor),
            webView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
            webView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
            webView.topAnchor.constraint(equalTo: container.topAnchor),
            webView.bottomAnchor.constraint(equalTo: container.bottomAnchor),
            strip.leadingAnchor.constraint(equalTo: container.leadingAnchor, constant: 80),
            strip.trailingAnchor.constraint(equalTo: container.trailingAnchor),
            strip.topAnchor.constraint(equalTo: container.topAnchor),
            strip.heightAnchor.constraint(equalToConstant: titleBarHeight),
        ])
        window.contentView = container
        window.delegate = self
        window.makeKeyAndOrderFront(nil)
        placeWindowButtons()

        let cookie = HTTPCookie(properties: [
            .domain: engineHost, .path: "/", .name: "agentdesk_session", .value: token,
            HTTPCookiePropertyKey("HttpOnly"): "TRUE",
        ])
        let url = engineURL
        if let cookie {
            config.websiteDataStore.httpCookieStore.setCookie(cookie) { [weak self] in
                self?.webView.load(URLRequest(url: url))
            }
        } else {
            macLog("could not prepare the sign-in cookie")
            fail("Could not prepare the sign-in cookie.")
        }
    }

    // Keep the app on the engine; open everything else in the browser.
    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let url = action.request.url else { return decisionHandler(.cancel) }
        if url.host == engineHost && url.port == enginePort {
            return decisionHandler(.allow)
        }
        if let scheme = url.scheme, ["http", "https"].contains(scheme), !openBeside(url) {
            NSWorkspace.shared.open(url)
        }
        decisionHandler(.cancel)
    }

    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                 for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if let url = action.request.url, ["http", "https"].contains(url.scheme ?? "") {
            NSWorkspace.shared.open(url)
        }
        return nil
    }

    private func isCancelledNavigation(_ error: Error) -> Bool {
        let ns = error as NSError
        if ns.domain == NSURLErrorDomain && ns.code == NSURLErrorCancelled { return true }
        if ns.domain == "WebKitErrorDomain" && ns.code == 102 { return true }
        return false
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        if isCancelledNavigation(error) { return }
        macLog("navigation failed: \(error.localizedDescription)")
        failOrRetry(error.localizedDescription)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        if isCancelledNavigation(error) { return }
        macLog("provisional navigation failed: \(error.localizedDescription)")
        failOrRetry(error.localizedDescription)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        let now = Date()
        if let prev = lastWebCrash, now.timeIntervalSince(prev) < 15 {
            rapidWebCrashes += 1
        } else {
            rapidWebCrashes = 1
        }
        lastWebCrash = now
        macLog("main WebContent process terminated (count=\(rapidWebCrashes))")
        if rapidWebCrashes >= 5 {
            failOrRetry("The page renderer crashed repeatedly.")
            return
        }
        let delay = rapidWebCrashes > 2 ? 2.0 : 0.25
        DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
            guard let self, let wv = self.webView else { return }
            if wv.url != nil {
                wv.reload()
            } else {
                wv.load(URLRequest(url: self.engineURL))
            }
        }
    }

    func failOrRetry(_ message: String) {
        guard !showingFailureAlert else { return }
        showingFailureAlert = true
        defer { showingFailureAlert = false }
        let alert = NSAlert()
        alert.messageText = "Agent Desk could not load the page"
        alert.informativeText = message
        alert.addButton(withTitle: "Retry")
        alert.addButton(withTitle: "Quit")
        if alert.runModal() == .alertFirstButtonReturn {
            rapidWebCrashes = 0
            do {
                try runEngine(["ensure"])
                webView?.load(URLRequest(url: engineURL))
            } catch {
                macLog("engine restart failed: \(error.localizedDescription)")
                fail(error.localizedDescription)
            }
        } else {
            NSApp.terminate(nil)
        }
    }

    func fail(_ message: String) {
        let alert = NSAlert()
        alert.messageText = "Agent Desk could not start"
        alert.informativeText = message
        alert.runModal()
        NSApp.terminate(nil)
    }

    @objc func reload() { webView?.reload() }

    // Find in the chat: the page shows its own find bar (find.js). action is
    // one of these fixed words, never user text.
    @objc func findInChat() { sendFind("open") }
    @objc func findNext() { sendFind("next") }
    @objc func findPrevious() { sendFind("prev") }
    private func sendFind(_ action: String) {
        webView?.evaluateJavaScript("window.dispatchEvent(new CustomEvent('agentdesk:find', { detail: { action: '\(action)' } }))") { _, error in
            if let error = error { macLog("find failed: \(error.localizedDescription)") }
        }
    }

    // The page listens for this event and shows or hides its sidebar.
    @objc func toggleSidebar() {
        webView?.evaluateJavaScript("window.dispatchEvent(new CustomEvent('agentdesk:toggle-sidebar'))") { _, error in
            if let error = error { macLog("toggling the sidebar failed: \(error.localizedDescription)") }
        }
    }

    // Page zoom, remembered between launches.
    let zoomKey = "pageZoom"
    let zoomStep: CGFloat = 0.1
    func setZoom(_ z: CGFloat) {
        let clamped = min(2.0, max(0.5, (z * 10).rounded() / 10))
        webView?.pageZoom = clamped
        tellPageZoom()
        placeBrowser() // at once; the page reports its new layout next
        placeTerminals()
        UserDefaults.standard.set(Double(clamped), forKey: zoomKey)
    }
    // The page sizes its title bar row in window points (styles.css divides
    // by --mac-pz), so it is told the page zoom: after each load and change.
    func tellPageZoom() {
        guard let webView else { return }
        let z = String(format: "%.2f", Double(webView.pageZoom))
        webView.evaluateJavaScript("document.documentElement.style.setProperty('--mac-pz', '\(z)')") { _, error in
            if let error { macLog("telling the page its zoom failed: \(error.localizedDescription)") }
        }
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { tellPageZoom() }

    @objc func zoomIn() { setZoom((webView?.pageZoom ?? 1) + zoomStep) }
    @objc func zoomOut() { setZoom((webView?.pageZoom ?? 1) - zoomStep) }
    @objc func zoomReset() { setZoom(1) }

    func buildMenu() {
        let main = NSMenu()
        let app = NSMenu()
        app.addItem(withTitle: "About Agent Desk", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        app.addItem(.separator())
        app.addItem(withTitle: "Hide Agent Desk", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        app.addItem(withTitle: "Quit Agent Desk", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        let edit = NSMenu(title: "Edit")
        edit.addItem(withTitle: "Undo", action: Selector(("undo:")), keyEquivalent: "z")
        edit.addItem(withTitle: "Redo", action: Selector(("redo:")), keyEquivalent: "Z")
        edit.addItem(.separator())
        edit.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        edit.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        edit.addItem(.separator())
        edit.addItem(withTitle: "Find in Chat…", action: #selector(findInChat), keyEquivalent: "f")
        edit.addItem(withTitle: "Find Next", action: #selector(findNext), keyEquivalent: "g")
        edit.addItem(withTitle: "Find Previous", action: #selector(findPrevious), keyEquivalent: "G")
        let view = NSMenu(title: "View")
        view.addItem(withTitle: "Show/Hide Sidebar", action: #selector(toggleSidebar), keyEquivalent: "s").keyEquivalentModifierMask = [.command, .control]
        view.addItem(withTitle: "Show/Hide Rex Terminal", action: #selector(toggleRexPanel), keyEquivalent: "r").keyEquivalentModifierMask = [.command, .control]
        view.addItem(withTitle: "Fit Terminal Width", action: #selector(fitActiveTerminals), keyEquivalent: "0").keyEquivalentModifierMask = [.command, .control]
        view.addItem(withTitle: "Show/Hide Browser", action: #selector(toggleBrowser), keyEquivalent: "b").keyEquivalentModifierMask = [.command, .control]
        view.addItem(withTitle: "Pick Element in Browser", action: #selector(pickInBrowser), keyEquivalent: "")
        view.addItem(withTitle: "Reload", action: #selector(reload), keyEquivalent: "r")
        view.addItem(.separator())
        view.addItem(withTitle: "Actual Size", action: #selector(zoomReset), keyEquivalent: "0")
        view.addItem(withTitle: "Zoom In", action: #selector(zoomIn), keyEquivalent: "=")
        view.addItem(withTitle: "Zoom In", action: #selector(zoomIn), keyEquivalent: "+").isAlternate = false
        view.addItem(withTitle: "Zoom Out", action: #selector(zoomOut), keyEquivalent: "-")
        view.addItem(.separator())
        view.addItem(withTitle: "Enter Full Screen", action: #selector(NSWindow.toggleFullScreen(_:)), keyEquivalent: "f").keyEquivalentModifierMask = [.command, .control]
        let win = NSMenu(title: "Window")
        win.addItem(withTitle: "Minimize", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        win.addItem(withTitle: "Zoom", action: #selector(NSWindow.performZoom(_:)), keyEquivalent: "")
        for (title, menu) in [("Agent Desk", app), ("Edit", edit), ("View", view), ("Window", win)] {
            let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
            item.submenu = menu
            main.addItem(item)
        }
        NSApp.mainMenu = main
        NSApp.windowsMenu = win
    }
}

// The window buttons sit where Claude Desktop has them (see titleBarHeight).
// AppKit puts them back in its own place when it lays out the title bar
// again (a resize, leaving full screen, a change of key window), so they
// are placed again then.
extension AppDelegate: NSWindowDelegate {
    func placeWindowButtons() {
        guard let window, !window.styleMask.contains(.fullScreen),
              let close = window.standardWindowButton(.closeButton),
              let mini = window.standardWindowButton(.miniaturizeButton),
              let zoom = window.standardWindowButton(.zoomButton),
              let bar = close.superview, let container = bar.superview
        else { return }
        let pitch = mini.frame.minX - close.frame.minX
        // The container of the title bar grows to the bar, so the buttons
        // are not clipped; it hangs from the top of the window.
        var frame = container.frame
        frame.size.height = titleBarHeight
        frame.origin.y = window.frame.height - titleBarHeight
        container.frame = frame
        for (i, button) in [close, mini, zoom].enumerated() {
            let size = button.frame.size
            let x = windowButtonsInset - size.width / 2 + CGFloat(i) * pitch
            let y = (titleBarHeight - size.height) / 2 // centred in the bar, whichever way it counts
            button.setFrameOrigin(NSPoint(x: x.rounded(), y: y.rounded()))
        }
    }

    func windowDidResize(_ notification: Notification) {
        placeWindowButtons()
        placeTerminals()
    }
    func windowDidExitFullScreen(_ notification: Notification) {
        placeWindowButtons()
        placeTerminals()
    }
    func windowDidBecomeKey(_ notification: Notification) {
        placeWindowButtons()
        reclaimActiveRexTerminals()
        notifyWindowFocus(true)
    }
    func windowDidResignKey(_ notification: Notification) {
        placeWindowButtons()
        disownActiveRexTerminals()
        notifyWindowFocus(false)
    }
    func windowDidChangeScreen(_ notification: Notification) {
        placeWindowButtons()
        placeBrowser()
        placeTerminals()
        notifyScreenChange()
    }
    func windowDidChangeBackingProperties(_ notification: Notification) {
        placeWindowButtons()
        placeBrowser()
        placeTerminals()
        notifyScreenChange()
    }
}

@main
enum AgentDeskApp {
    static let delegate = AppDelegate()

    static func main() {
        let application = NSApplication.shared
        application.delegate = delegate
        application.setActivationPolicy(.regular)
        application.run()
    }
}
