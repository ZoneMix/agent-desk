// Native macOS terminal view backed by MIT-licensed SwiftTerm (CoreText/AppKit
// NSView) speaking raw VT directly over Agent Desk's /api/term/ws WebSocket.
import AppKit
import Foundation
import SwiftTerm

private let termBaseFontSize: CGFloat = 12.75
private let termPaddingX: CGFloat = 10
private let termPaddingY: CGFloat = 8
private let termMinCols = 20
private let termMaxCols = 400
private let termMinRows = 5
private let termMaxRows = 200
private let termDoubleEscSeconds: TimeInterval = 0.22
private let termRetryMinSeconds: TimeInterval = 0.5
private let termRetryMaxSeconds: TimeInterval = 2.5

private let preferredTermFonts = [
    "JetBrainsMonoNFM-Regular",
    "JetBrainsMono Nerd Font Mono",
    "JetBrainsMonoNLNFM-Regular",
    "SFMono-Regular",
    "Menlo-Regular",
]

private func makeTermFont(size: CGFloat) -> NSFont {
    for name in preferredTermFonts {
        if let f = NSFont(name: name, size: size) { return f }
    }
    return NSFont.monospacedSystemFont(ofSize: size, weight: .regular)
}

private func parseRGB(_ css: String) -> (r: UInt16, g: UInt16, b: UInt16)? {
    let trimmed = css.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.hasPrefix("rgb("), trimmed.hasSuffix(")") {
        let inner = trimmed.dropFirst(4).dropLast()
        let parts = inner.split(separator: ",").compactMap { UInt16($0.trimmingCharacters(in: .whitespaces)) }
        guard parts.count == 3, parts[0] <= 255, parts[1] <= 255, parts[2] <= 255 else { return nil }
        return (parts[0], parts[1], parts[2])
    }
    if trimmed.hasPrefix("#"), trimmed.count == 7, let v = UInt32(trimmed.dropFirst(), radix: 16) {
        return (UInt16((v >> 16) & 0xff), UInt16((v >> 8) & 0xff), UInt16(v & 0xff))
    }
    return nil
}

private func nsColor(from css: String, fallback: NSColor) -> NSColor {
    guard let rgb = parseRGB(css) else { return fallback }
    return NSColor(srgbRed: CGFloat(rgb.r) / 255.0, green: CGFloat(rgb.g) / 255.0, blue: CGFloat(rgb.b) / 255.0, alpha: 1.0)
}

private func swiftTermColor(from css: String) -> SwiftTerm.Color? {
    guard let rgb = parseRGB(css) else { return nil }
    return SwiftTerm.Color(red8: rgb.r, green8: rgb.g, blue8: rgb.b)
}

struct TermMeta {
    let cols: Int
    let rows: Int
    let owned: Bool
}

final class TerminalPane: NSView, TerminalViewDelegate {
    let slotID: String
    let targetKind: String // "key" or "shell"
    let target: String
    private let token: String
    private let termView: TerminalView
    private let urlSession: URLSession
    private var wsTask: URLSessionWebSocketTask?
    private var closed = false
    private var gotInit = false
    private var retryDelay: TimeInterval = termRetryMinSeconds
    private var retryWork: DispatchWorkItem?
    private var currentCols = 0
    private var currentRows = 0
    private var owned = false
    private var lastSentSize = ""
    private var lastZoom: CGFloat = 1.0
    private var lastEscTime: TimeInterval = 0

    var isShell: Bool { targetKind == "shell" }
    var onMeta: ((TermMeta) -> Void)?
    var onEnded: ((String) -> Void)?
    var onFallback: (() -> Void)?
    var onReleaseFocus: (() -> Void)?
    var onOpenURL: ((URL) -> Void)?

    init(slotID: String, targetKind: String, target: String, token: String, zoom: CGFloat) {
        self.slotID = slotID
        self.targetKind = targetKind
        self.target = target
        self.token = token
        self.lastZoom = zoom
        self.termView = TerminalView(frame: .zero)
        self.urlSession = URLSession(configuration: .ephemeral)
        super.init(frame: .zero)

        wantsLayer = true
        layer?.backgroundColor = NSColor(srgbRed: 0.086, green: 0.090, blue: 0.102, alpha: 1.0).cgColor

        termView.translatesAutoresizingMaskIntoConstraints = false
        termView.terminalDelegate = self
        termView.font = makeTermFont(size: termBaseFontSize * zoom)
        termView.nativeBackgroundColor = NSColor(srgbRed: 0.086, green: 0.090, blue: 0.102, alpha: 1.0)
        termView.nativeForegroundColor = NSColor(srgbRed: 0.90, green: 0.90, blue: 0.90, alpha: 1.0)
        termView.caretColor = NSColor(srgbRed: 0.90, green: 0.90, blue: 0.90, alpha: 1.0)
        termView.optionAsMetaKey = true
        termView.allowMouseReporting = true
        // Use SwiftTerm's native Apple Metal GPU renderer when available (falls back cleanly to CoreGraphics).
        try? termView.setUseMetal(true)

        addSubview(termView)
        NSLayoutConstraint.activate([
            termView.leadingAnchor.constraint(equalTo: leadingAnchor, constant: termPaddingX),
            termView.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -termPaddingX),
            termView.topAnchor.constraint(equalTo: topAnchor, constant: termPaddingY),
            termView.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -termPaddingY),
        ])

        connect()
    }

    override func hitTest(_ point: NSPoint) -> NSView? {
        let hit = super.hitTest(point)
        if hit != nil,
           NSApp.currentEvent?.type == .leftMouseDown,
           !isShell, !owned, window?.isKeyWindow == true {
            requestFit(explicit: true)
        }
        return hit
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not implemented") }

    func focusTerminal() {
        window?.makeFirstResponder(termView)
    }

    func setZoom(_ zoom: CGFloat) {
        guard abs(zoom - lastZoom) > 0.005 else { return }
        lastZoom = zoom
        termView.font = makeTermFont(size: termBaseFontSize * zoom)
        lastSentSize = ""
        DispatchQueue.main.async { [weak self] in
            self?.requestFit(explicit: false)
        }
    }

    func requestFit(explicit: Bool) {
        guard !closed, !isHidden, bounds.width >= 20, bounds.height >= 20 else { return }
        if !explicit && !isShell && window?.isKeyWindow != true { return }
        layoutSubtreeIfNeeded()
        let dims = termView.terminalDimensions
        let cols = min(termMaxCols, max(termMinCols, dims.cols))
        let rows = min(termMaxRows, max(termMinRows, dims.rows))
        let sig = "\(cols)x\(rows)"
        if !explicit && owned && sig == lastSentSize { return }
        lastSentSize = sig
        sendJSON(["type": "resize", "cols": cols, "rows": rows, "own": true])
    }

    func disown() {
        guard !closed else { return }
        owned = false
        lastSentSize = ""
        sendJSON(["type": "disown"])
    }

    func close() {
        guard !closed else { return }
        if !isShell && owned {
            sendJSON(["type": "disown"])
        }
        closed = true
        retryWork?.cancel()
        retryWork = nil
        wsTask?.cancel(with: .normalClosure, reason: nil)
        wsTask = nil
        urlSession.invalidateAndCancel()
    }

    private func connect() {
        guard !closed else { return }
        retryWork?.cancel()
        retryWork = nil
        wsTask?.cancel(with: .goingAway, reason: nil)

        var comps = URLComponents()
        comps.scheme = "ws"
        comps.host = engineHost
        comps.port = enginePort
        comps.path = "/api/term/ws"
        comps.queryItems = [URLQueryItem(name: targetKind, value: target)]
        guard let url = comps.url else { return }

        var req = URLRequest(url: url)
        req.setValue("agentdesk_session=\(token)", forHTTPHeaderField: "Cookie")
        req.setValue("http://\(engineHost):\(enginePort)", forHTTPHeaderField: "Origin")

        let task = urlSession.webSocketTask(with: req)
        wsTask = task
        task.resume()
        receiveLoop(for: task)
    }

    private func receiveLoop(for task: URLSessionWebSocketTask) {
        task.receive { [weak self] result in
            DispatchQueue.main.async {
                guard let self, !self.closed, self.wsTask === task else { return }
                switch result {
                case .success(let message):
                    self.retryDelay = termRetryMinSeconds
                    self.handleMessage(message)
                    self.receiveLoop(for: task)
                case .failure:
                    self.handleDisconnect()
                }
            }
        }
    }

    private func handleMessage(_ message: URLSessionWebSocketTask.Message) {
        switch message {
        case .data(let data):
            if !data.isEmpty {
                let bytes = [UInt8](data)
                termView.feed(byteArray: bytes[...])
            }
        case .string(let text):
            guard let data = text.data(using: .utf8),
                  let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                  let type = obj["type"] as? String
            else { return }
            switch type {
            case "init":
                gotInit = true
                applyTheme(obj)
                termView.feed(text: "\u{1b}c")
                let cols = obj["cols"] as? Int ?? 0
                let rows = obj["rows"] as? Int ?? 0
                let isOwned = obj["owned"] as? Bool ?? false
                currentCols = cols
                currentRows = rows
                owned = isOwned
                onMeta?(TermMeta(cols: cols, rows: rows, owned: isOwned))
                if isShell || window?.isKeyWindow == true {
                    requestFit(explicit: false)
                }
            case "resize":
                let cols = obj["cols"] as? Int ?? currentCols
                let rows = obj["rows"] as? Int ?? currentRows
                let isOwned = obj["owned"] as? Bool ?? owned
                currentCols = cols
                currentRows = rows
                owned = isOwned
                if isOwned { lastSentSize = "\(cols)x\(rows)" }
                onMeta?(TermMeta(cols: cols, rows: rows, owned: isOwned))
            case "theme":
                applyTheme(obj)
            case "ended":
                let reason = obj["reason"] as? String ?? ""
                close()
                onEnded?(reason)
            case "error":
                if !gotInit {
                    close()
                    onFallback?()
                }
            default:
                break
            }
        @unknown default:
            break
        }
    }

    private func handleDisconnect() {
        wsTask = nil
        if !gotInit {
            close()
            onFallback?()
            return
        }
        let wait = retryDelay
        retryDelay = min(termRetryMaxSeconds, retryDelay * 1.6)
        let work = DispatchWorkItem { [weak self] in self?.connect() }
        retryWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + wait, execute: work)
    }

    private func applyTheme(_ obj: [String: Any]) {
        if let bg = obj["bg"] as? String {
            let color = nsColor(from: bg, fallback: termView.nativeBackgroundColor)
            termView.nativeBackgroundColor = color
            layer?.backgroundColor = color.cgColor
        }
        if let fg = obj["fg"] as? String {
            let color = nsColor(from: fg, fallback: termView.nativeForegroundColor)
            termView.nativeForegroundColor = color
            termView.caretColor = color
        }
        if let pal = obj["palette"] as? [String], pal.count >= 16 {
            let colors = pal.prefix(16).compactMap(swiftTermColor)
            if colors.count == 16 {
                termView.installColors(colors)
            }
        }
    }

    private func sendJSON(_ obj: [String: Any]) {
        guard let wsTask,
              let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8)
        else { return }
        wsTask.send(.string(text)) { _ in }
    }

    // MARK: - TerminalViewDelegate

    func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
        guard !closed, !isHidden, gotInit else { return }
        if !isShell && window?.isKeyWindow != true { return }
        let cols = min(termMaxCols, max(termMinCols, newCols))
        let rows = min(termMaxRows, max(termMinRows, newRows))
        let sig = "\(cols)x\(rows)"
        guard sig != lastSentSize else { return }
        lastSentSize = sig
        sendJSON(["type": "resize", "cols": cols, "rows": rows, "own": true])
    }

    func send(source: TerminalView, data: ArraySlice<UInt8>) {
        guard !closed, !data.isEmpty, let wsTask else { return }
        if data.count == 1 && data.first == 0x1b {
            let now = ProcessInfo.processInfo.systemUptime
            if now - lastEscTime < termDoubleEscSeconds {
                lastEscTime = 0
                onReleaseFocus?()
                return
            }
            lastEscTime = now
        }
        if !isShell && !owned { requestFit(explicit: true) }
        wsTask.send(.data(Data(data))) { _ in }
    }

    func setTerminalTitle(source: TerminalView, title: String) {}
    func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
    func scrolled(source: TerminalView, position: Double) {}
    func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}

    func requestOpenLink(source: TerminalView, request: TerminalLinkRequest) {
        guard let url = URL(string: request.link),
              let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https"
        else { return }
        onOpenURL?(url)
    }

    func clipboardCopy(source: TerminalView, content: Data) {
        guard let text = String(data: content, encoding: .utf8) else { return }
        let pb = NSPasteboard.general
        pb.clearContents()
        pb.setString(text, forType: .string)
    }
}
