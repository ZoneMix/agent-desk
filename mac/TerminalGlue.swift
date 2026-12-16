// Connects native SwiftTerm overlays to Agent Desk's side panel slots.
// Mirrors BrowserGlue.swift, supporting multiple simultaneous terminal slots
// (such as Rex and Terminal split side by side) with instant AppKit key-window
// ownership handoff to and from Rex.app.
import AppKit
import WebKit

let terminalHandlerName = "agentdeskTerminal"
private let maxTerminalSlots = 8
private let maxTermSlotSide = 100_000.0
private let terminalFadeSeconds = 0.12

struct TerminalSlot {
    let id: String
    let targetKind: String
    let target: String
    let rect: CGRect
}

private func termNumber(_ value: Any?) -> Double? {
    guard let n = value as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID() else { return nil }
    let d = n.doubleValue
    return d.isFinite ? d : nil
}

private func parseTerminalSlot(_ body: [String: Any]) -> TerminalSlot? {
    guard let id = body["id"] as? String, !id.isEmpty, id.count <= 64,
          let targetKind = body["targetKind"] as? String,
          targetKind == "key" || targetKind == "shell",
          let target = body["target"] as? String, !target.isEmpty, target.count <= 256,
          let x = termNumber(body["x"]), let y = termNumber(body["y"]),
          let w = termNumber(body["width"]), let h = termNumber(body["height"]),
          w > 0, h > 0, w <= maxTermSlotSide, h <= maxTermSlotSide,
          abs(x) <= maxTermSlotSide, abs(y) <= maxTermSlotSide
    else { return nil }
    return TerminalSlot(id: id, targetKind: targetKind, target: target, rect: CGRect(x: x, y: y, width: w, height: h))
}

final class TerminalGlue: NSObject, WKScriptMessageHandler {
    weak var app: AppDelegate?

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard isEngineMainFrame(message),
              let body = message.body as? [String: Any],
              let action = body["action"] as? String,
              let app
        else { return }
        switch action {
        case "slots":
            let raw = (body["slots"] as? [[String: Any]]) ?? []
            var next: [String: TerminalSlot] = [:]
            for item in raw.prefix(maxTerminalSlots) {
                if let slot = parseTerminalSlot(item) {
                    next[slot.id] = slot
                }
            }
            app.terminalSlots = next
            app.placeTerminals()
        case "fit":
            if let id = body["id"] as? String {
                app.terminals[id]?.requestFit(explicit: true)
            }
        case "disown":
            if let id = body["id"] as? String {
                app.terminals[id]?.disown()
            }
        case "focus":
            if let id = body["id"] as? String {
                app.terminals[id]?.focusTerminal()
            }
        case "close":
            if let id = body["id"] as? String {
                app.closeTerminal(id: id)
            }
        default:
            break
        }
    }
}

extension AppDelegate {
    private func terminalPane(for slot: TerminalSlot) -> TerminalPane {
        if let existing = terminals[slot.id] {
            if existing.targetKind == slot.targetKind && existing.target == slot.target {
                return existing
            }
            closeTerminal(id: slot.id)
        }
        let zoom = webView?.pageZoom ?? 1.0
        let pane = TerminalPane(slotID: slot.id, targetKind: slot.targetKind, target: slot.target, token: token, zoom: zoom)
        pane.isHidden = true
        pane.onMeta = { [weak self] meta in
            self?.sendTermMeta([
                "id": slot.id,
                "target": slot.target,
                "cols": meta.cols,
                "rows": meta.rows,
                "owned": meta.owned,
            ])
        }
        pane.onEnded = { [weak self] reason in
            self?.sendTermMeta([
                "id": slot.id,
                "target": slot.target,
                "ended": true,
                "reason": reason,
            ])
            self?.closeTerminal(id: slot.id)
        }
        pane.onFallback = { [weak self] in
            self?.sendTermMeta([
                "id": slot.id,
                "target": slot.target,
                "fallback": true,
            ])
            self?.closeTerminal(id: slot.id)
        }
        pane.onReleaseFocus = { [weak self] in
            guard let self, let webView = self.webView else { return }
            self.window?.makeFirstResponder(webView)
        }
        pane.onOpenURL = { [weak self] url in
            guard let self else { return }
            if !self.openBeside(url) {
                NSWorkspace.shared.open(url)
            }
        }
        terminals[slot.id] = pane
        return pane
    }

    func hideTerminal(_ pane: TerminalPane) {
        guard !pane.isHidden else { return }
        if let focused = window?.firstResponder as? NSView, focused.isDescendant(of: pane) {
            window?.makeFirstResponder(webView)
        }
        pane.isHidden = true
        if !pane.isShell { pane.disown() }
    }

    func closeTerminal(id: String) {
        guard let pane = terminals.removeValue(forKey: id) else { return }
        if let focused = window?.firstResponder as? NSView, focused.isDescendant(of: pane) {
            window?.makeFirstResponder(webView)
        }
        pane.close()
        pane.removeFromSuperview()
    }

    func closeAllTerminals() {
        for id in Array(terminals.keys) {
            closeTerminal(id: id)
        }
    }

    func placeTerminals() {
        guard let webView, let container = webView.superview else {
            terminals.values.forEach(hideTerminal)
            return
        }
        let zoom = webView.pageZoom
        let activeIDs = Set(terminalSlots.keys)
        for (id, pane) in terminals where !activeIDs.contains(id) {
            hideTerminal(pane)
        }
        for (_, slot) in terminalSlots {
            var r = CGRect(
                x: slot.rect.minX * zoom,
                y: slot.rect.minY * zoom,
                width: slot.rect.width * zoom,
                height: slot.rect.height * zoom
            )
            if !webView.isFlipped { r.origin.y = webView.bounds.height - r.maxY }
            r = r.intersection(webView.bounds)
            let pane = terminalPane(for: slot)
            guard !r.isNull, r.width >= 20, r.height >= 20 else {
                hideTerminal(pane)
                continue
            }
            if pane.superview !== container {
                container.addSubview(pane, positioned: .above, relativeTo: webView)
            }
            pane.setZoom(zoom)
            let targetFrame = container.backingAlignedRect(webView.convert(r, to: container), options: .alignAllEdgesNearest)
            if abs(pane.frame.minX - targetFrame.minX) >= 0.5 ||
               abs(pane.frame.minY - targetFrame.minY) >= 0.5 ||
               abs(pane.frame.width - targetFrame.width) >= 0.5 ||
               abs(pane.frame.height - targetFrame.height) >= 0.5 {
                pane.frame = targetFrame
                pane.layoutSubtreeIfNeeded()
            }
            if pane.isHidden {
                fadeInTerminal(pane)
                if pane.isShell || window?.isKeyWindow == true {
                    pane.requestFit(explicit: false)
                }
            }
        }
    }

    private func fadeInTerminal(_ pane: TerminalPane) {
        pane.isHidden = false
        guard !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion else {
            pane.alphaValue = 1
            return
        }
        pane.alphaValue = 0
        NSAnimationContext.runAnimationGroup { ctx in
            ctx.duration = terminalFadeSeconds
            ctx.timingFunction = CAMediaTimingFunction(controlPoints: 0.2, 0.8, 0.2, 1)
            pane.animator().alphaValue = 1
        }
    }

    func disownActiveRexTerminals() {
        for pane in terminals.values where !pane.isShell && !pane.isHidden {
            pane.disown()
        }
    }

    func reclaimActiveRexTerminals() {
        for pane in terminals.values where !pane.isShell && !pane.isHidden {
            pane.requestFit(explicit: false)
        }
    }

    @objc func toggleRexPanel() {
        webView?.evaluateJavaScript("window.dispatchEvent(new CustomEvent('agentdesk:rex-toggle'))") { _, error in
            if let error { macLog("toggling Rex panel failed: \(error.localizedDescription)") }
        }
    }

    @objc func fitActiveTerminals() {
        for pane in terminals.values where !pane.isHidden {
            pane.requestFit(explicit: true)
        }
        webView?.evaluateJavaScript("window.dispatchEvent(new CustomEvent('agentdesk:term-fit'))") { _, error in
            if let error { macLog("fit terminals event failed: \(error.localizedDescription)") }
        }
    }

    func notifyWindowFocus(_ focused: Bool) {
        let js = "window.dispatchEvent(new CustomEvent('agentdesk:window-focus', { detail: { focused: \(focused ? "true" : "false") } }))"
        webView?.evaluateJavaScript(js) { _, _ in }
    }

    func notifyScreenChange() {
        webView?.evaluateJavaScript("window.dispatchEvent(new CustomEvent('agentdesk:screen-change'))") { _, _ in }
    }

    private func sendTermMeta(_ payload: [String: Any]) {
        guard let webView,
              let data = try? JSONSerialization.data(withJSONObject: payload),
              let json = String(data: data, encoding: .utf8)
        else { return }
        webView.evaluateJavaScript("window.dispatchEvent(new CustomEvent('agentdesk:term-meta', { detail: \(json) }))") { _, _ in }
    }
}
