// Connects the browsers to Agent Desk. Each chat has its own browser (page,
// history). The page keeps a slot for it in the chat's side panel and says
// where that slot is whenever it moves; the app lays that chat's browser
// over the page exactly there, and hides it while the slot is hidden or a
// page menu or dialog covers it. Picks and screenshots go back to that
// chat's message box (uploaded to the engine first, so the agent gets a
// file path).
import AppKit
import WebKit

let browserHandlerName = "agentdeskBrowser"
private let browserURLKey = "browserURLByChat"
private let browserURLOrderKey = "browserURLOrder"
private let maxRememberedURLs = 100
private let maxBrowsers = 6 // live browsers kept; older ones are closed and reload when shown
private let maxChatKey = 256
// A chat key: agent:, desktop: or thread:, then an id without control characters.
private let chatKeyForm = #"^(agent|desktop|thread):[^\p{Cc}]+$"#
private let maxSlotSide = 100_000.0 // page pixels; a slot past this is no real slot
private let maxSlotBar = 400.0 // page pixels
private let browserFadeSeconds = 0.14 // the page's --dur-fast

// Where the page wants a chat's browser: a rectangle in the page's pixels,
// from the top left of the web view, with the address bar the top bar of it.
struct BrowserSlot {
    let chat: String
    let rect: CGRect
    let bar: CGFloat
}

// Frames measured from the top, like the page, so a browser keeps its place
// while the window resizes until the page reports the new slot.
final class FlippedView: NSView {
    override var isFlipped: Bool { true }
}

private func isChatKey(_ key: String) -> Bool {
    key.count <= maxChatKey && key.range(of: chatKeyForm, options: .regularExpression) != nil
}

// A finite number from the page; booleans (also NSNumber) are not numbers.
private func number(_ value: Any?) -> Double? {
    guard let n = value as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID() else { return nil }
    let d = n.doubleValue
    return d.isFinite ? d : nil
}

// The slot in a "slot" message, or nil when it is missing or out of bounds.
private func parseSlot(_ body: [String: Any], chat: String) -> BrowserSlot? {
    guard let x = number(body["x"]), let y = number(body["y"]),
          let w = number(body["width"]), let h = number(body["height"]), let bar = number(body["bar"]),
          w > 0, h > 0, w <= maxSlotSide, h <= maxSlotSide, abs(x) <= maxSlotSide, abs(y) <= maxSlotSide,
          bar >= 0, bar <= min(h, maxSlotBar)
    else { return nil }
    return BrowserSlot(chat: chat, rect: CGRect(x: x, y: y, width: w, height: h), bar: CGFloat(bar))
}

extension AppDelegate: WKScriptMessageHandler {
    private func dict(_ key: String) -> [String: Any] { UserDefaults.standard.dictionary(forKey: key) ?? [:] }

    private func rememberURL(_ chat: String, _ url: String) {
        var urls = dict(browserURLKey)
        urls[chat] = url
        var order = (UserDefaults.standard.stringArray(forKey: browserURLOrderKey) ?? []).filter { $0 != chat }
        order.append(chat)
        // Migrate any older keys not yet tracked in order so total size stays bounded.
        let known = Set(order)
        let extra = urls.keys.filter { !known.contains($0) }.sorted()
        if !extra.isEmpty {
            order = extra + order
        }
        while order.count > maxRememberedURLs {
            let old = order.removeFirst()
            urls.removeValue(forKey: old)
        }
        UserDefaults.standard.set(urls, forKey: browserURLKey)
        UserDefaults.standard.set(order, forKey: browserURLOrderKey)
    }

    private func pane(for chat: String) -> BrowserPane {
        if let p = browsers[chat] {
            browserOrder.removeAll { $0 == chat }
            browserOrder.append(chat)
            return p
        }
        let p = BrowserPane()
        p.onAttach = { [weak self] a in self?.attach(a, chat: chat) }
        p.onURL = { [weak self] url in self?.rememberURL(chat, url) }
        p.isHidden = true
        p.autoresizingMask = [.minXMargin, .height] // the panel keeps to the right edge
        browsers[chat] = p
        browserOrder.append(chat)
        while browserOrder.count > maxBrowsers, let old = browserOrder.first, old != chat {
            browserOrder.removeFirst()
            if let gone = browsers.removeValue(forKey: old) {
                hide(gone)
                gone.close()
                gone.removeFromSuperview()
            }
        }
        return p
    }

    // Hide a browser; if it had the keyboard, the page gets it back.
    private func hide(_ p: BrowserPane) {
        guard !p.isHidden else { return }
        if let focused = window?.firstResponder as? NSView, focused.isDescendant(of: p) {
            window?.makeFirstResponder(webView)
        }
        p.isHidden = true
    }

    // Lay the slot's browser over the page at the slot (page pixels times the
    // page zoom), or hide them all when there is no slot.
    func placeBrowser() {
        guard let slot = browserSlot, let webView, let container = webView.superview else {
            browsers.values.forEach(hide)
            return
        }
        let zoom = webView.pageZoom
        var r = CGRect(x: slot.rect.minX * zoom, y: slot.rect.minY * zoom, width: slot.rect.width * zoom, height: slot.rect.height * zoom)
        if !webView.isFlipped { r.origin.y = webView.bounds.height - r.maxY }
        r = r.intersection(webView.bounds)
        let p = pane(for: slot.chat)
        for (chat, other) in browsers where chat != slot.chat { hide(other) }
        guard !r.isNull, r.width >= 1, r.height >= 1 else { hide(p); return }
        if p.superview !== container {
            container.addSubview(p, positioned: .above, relativeTo: webView) // under the title bar strip
        }
        p.frame = container.backingAlignedRect(webView.convert(r, to: container), options: .alignAllEdgesNearest)
        p.setBar(min(slot.bar * zoom, p.frame.height))
        if p.isHidden { fadeIn(p) }
        if !p.restored {
            p.restored = true
            if let last = dict(browserURLKey)[slot.chat] as? String, !last.isEmpty { p.load(last) }
        }
    }

    // Coming into sight it fades in quickly, as the page's views do (none
    // when the system asks for reduced motion).
    private func fadeIn(_ p: BrowserPane) {
        p.isHidden = false
        guard !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion else { p.alphaValue = 1; return }
        p.alphaValue = 0
        NSAnimationContext.runAnimationGroup { ctx in
            ctx.duration = browserFadeSeconds
            ctx.timingFunction = CAMediaTimingFunction(controlPoints: 0.2, 0.8, 0.2, 1) // --ease-out
            p.animator().alphaValue = 1
        }
    }

    // The browser now laid over the page, if any.
    private var shownBrowser: BrowserPane? {
        guard let chat = browserSlot?.chat, let p = browsers[chat], !p.isHidden, p.superview != nil else { return nil }
        return p
    }

    // The View menu asks the page, which opens the side panel on the browser.
    @objc func toggleBrowser() { askPage("toggle") }
    @objc func pickInBrowser() { askPage("pick") }

    private func askPage(_ action: String) {
        webView?.callAsyncJavaScript("window.dispatchEvent(new CustomEvent('agentdesk:browser', { detail: action }))",
                                     arguments: ["action": action], in: nil, in: .page) { result in
            if case .failure(let error) = result { macLog("asking the page for the browser failed: \(error.localizedDescription)") }
        }
    }

    // Open links from the chat in its browser when that is showing.
    func openBeside(_ url: URL) -> Bool {
        guard let p = shownBrowser else { return false }
        p.load(url.absoluteString)
        return true
    }

    // The page places the browser ("slot"), or asks to pick in it or type an
    // address ("pick", "focus"). Untrusted input: keys become stored
    // dictionary keys, so they must look like chat keys, and numbers must be
    // finite and in bounds. A bad slot hides the browser.
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard isEngineMainFrame(message),
              let body = message.body as? [String: Any], let action = body["action"] as? String,
              let key = body["key"] as? String, key.isEmpty || isChatKey(key)
        else { return }
        switch action {
        case "slot":
            if key.isEmpty {
                browserSlot = nil
            } else if let slot = parseSlot(body, chat: key) {
                browserSlot = slot
            } else {
                macLog("ignored a browser slot out of bounds")
                browserSlot = nil
            }
            placeBrowser()
        case "pick":
            if let p = shownBrowser, browserSlot?.chat == key { p.startPicking() }
        case "focus":
            if let p = shownBrowser, browserSlot?.chat == key, p.web.url == nil { p.focusAddress() }
        default:
            return
        }
    }

    func attach(_ a: Attachment, chat: String) {
        var req = URLRequest(url: URL(string: "http://\(engineHost):\(enginePort)/api/upload")!)
        req.httpMethod = "POST"
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.setValue("image/png", forHTTPHeaderField: "Content-Type")
        req.httpBody = a.png
        URLSession.shared.dataTask(with: req) { [weak self] data, _, error in
            var payload: [String: Any] = ["note": a.note, "key": chat]
            if let data, let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
               let name = obj["name"] as? String, let path = obj["path"] as? String {
                payload["name"] = name
                payload["path"] = path
            } else {
                let reason = error?.localizedDescription ?? "the engine refused it"
                macLog("uploading browser attachment failed: \(reason)")
                payload["error"] = "Couldn't save the image: \(reason)"
            }
            guard let json = try? JSONSerialization.data(withJSONObject: [payload]),
                  let text = String(data: json, encoding: .utf8) else { return }
            DispatchQueue.main.async {
                // text is a JSON array literal, so the values reach the page as data, never as code.
                self?.webView.evaluateJavaScript("window.agentDeskAttach?.(\(text)[0])") { _, err in
                    if let err { macLog("attaching failed: \(err.localizedDescription)") }
                }
            }
        }.resume()
    }
}
