// A chat's browser, laid over its slot in the side panel: open a page, then
// pick elements or take a screenshot, and it goes into the message box as an
// image with a note.
import AppKit
import WebKit

private let browserStoreID = UUID(uuidString: "6F1C2E0B-6B5E-4B7B-9E07-3C2A5D2B8A11")!
private let snapshotPadding: CGFloat = 8
private let noteTextChars = 200
private let noteHTMLChars = 600
private let defaultBar: CGFloat = 40 // until the page says how tall its bar is
private let addressMinWidth: CGFloat = 80
private let buttonSide: CGFloat = 26
private let buttonSymbolSize: CGFloat = 13
private let barInset: CGFloat = 10
private let maxPicks = 10 // elements sent from one pick
// The address field's size for the bar's height: the largest that fits.
private let addressSizes: [(minBar: CGFloat, size: NSControl.ControlSize, font: CGFloat)] = [
    (36, .large, 13), (26, .regular, 12), (0, .small, 11),
]

struct Attachment {
    let png: Data
    let note: String
}

// Breaks the strong retain cycle between WKUserContentController and BrowserPane.
private final class WeakMessageHandler: NSObject, WKScriptMessageHandler {
    weak var target: WKScriptMessageHandler?

    init(_ target: WKScriptMessageHandler) {
        self.target = target
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(controller, didReceive: message)
    }
}

final class BrowserPane: NSView, WKNavigationDelegate, WKScriptMessageHandler {
    let web: WKWebView
    private let address = NSTextField()
    private let pickButton = NSButton()
    private let pickCount = NSTextField(labelWithString: "")
    private let band = NSLayoutGuide() // the page's bar under the controls
    private var bandHeight: NSLayoutConstraint!
    private var lastWebCrash: Date?
    private var rapidWebCrashes = 0
    var onAttach: ((Attachment) -> Void)?
    var onURL: ((String) -> Void)?
    var restored = false // this chat's last page was asked for

    override init(frame: NSRect) {
        let config = WKWebViewConfiguration()
        // Its own saved cookies and storage, apart from Agent Desk's.
        config.websiteDataStore = WKWebsiteDataStore(forIdentifier: browserStoreID)
        config.userContentController.addUserScript(
            WKUserScript(source: pickerSource, injectionTime: .atDocumentEnd, forMainFrameOnly: true, in: pickerWorld))
        web = WKWebView(frame: .zero, configuration: config)
        super.init(frame: frame)
        config.userContentController.add(WeakMessageHandler(self), contentWorld: pickerWorld, name: pickerHandlerName)
        web.navigationDelegate = self
        web.allowsBackForwardNavigationGestures = true
        layoutViews()
    }

    required init?(coder: NSCoder) { nil }

    // Releases WebKit handlers and delegates before removing this browser pane.
    func close() {
        web.stopLoading()
        web.navigationDelegate = nil
        web.configuration.userContentController.removeScriptMessageHandler(forName: pickerHandlerName, contentWorld: pickerWorld)
        onAttach = nil
        onURL = nil
    }

    // All toolbar buttons share one size and symbol weight.
    private func style(_ b: NSButton, _ symbol: String, _ tip: String) {
        let config = NSImage.SymbolConfiguration(pointSize: buttonSymbolSize, weight: .medium)
        b.image = NSImage(systemSymbolName: symbol, accessibilityDescription: tip)?.withSymbolConfiguration(config)
        b.bezelStyle = .accessoryBarAction
        b.isBordered = false
        b.imagePosition = .imageOnly
        b.contentTintColor = .secondaryLabelColor
        b.toolTip = tip
        b.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            b.widthAnchor.constraint(equalToConstant: buttonSide), b.heightAnchor.constraint(equalToConstant: buttonSide),
        ])
    }

    private func button(_ symbol: String, _ tip: String, _ action: Selector) -> NSButton {
        let b = NSButton(title: "", target: self, action: action)
        style(b, symbol, tip)
        return b
    }

    private func group(_ views: [NSView], spacing: CGFloat) -> NSStackView {
        let s = NSStackView(views: views)
        s.orientation = .horizontal
        s.spacing = spacing
        return s
    }

    private func layoutViews() {
        address.placeholderString = "Address, or localhost:3000"
        address.target = self
        address.action = #selector(go)
        address.bezelStyle = .roundedBezel
        // The control size gives the rounded field its own correct height, so
        // the text sits centred; forcing a height pushed it a pixel off.
        sizeAddress(for: defaultBar)
        address.lineBreakMode = .byTruncatingMiddle
        address.cell?.usesSingleLineMode = true
        address.setContentHuggingPriority(.defaultLow, for: .horizontal)
        style(pickButton, "cursorarrow", "Pick elements to send")
        pickButton.setButtonType(.pushOnPushOff)
        pickButton.target = self
        pickButton.action = #selector(togglePick)
        let nav = group([button("chevron.left", "Back", #selector(back)), button("chevron.right", "Forward", #selector(forward)),
                         button("arrow.clockwise", "Reload", #selector(reload))], spacing: 2)
        pickCount.font = .monospacedDigitSystemFont(ofSize: 11, weight: .semibold)
        pickCount.textColor = .controlAccentColor
        pickCount.isHidden = true
        let tools = group([pickButton, pickCount, button("camera.viewfinder", "Send a screenshot of this page", #selector(screenshot))], spacing: 2)
        let bar = group([nav, address, tools], spacing: 10)
        bar.alignment = .centerY
        // No fill of its own: the band shows the page's bar beneath it, which
        // has the side panel's colours and line in either theme.
        for v in [bar, web] as [NSView] {
            v.translatesAutoresizingMaskIntoConstraints = false
            addSubview(v)
        }
        addLayoutGuide(band)
        bandHeight = band.heightAnchor.constraint(equalToConstant: defaultBar)
        let roomy = address.widthAnchor.constraint(greaterThanOrEqualToConstant: addressMinWidth)
        roomy.priority = .defaultHigh // a very narrow panel squeezes the field rather than break the bar
        NSLayoutConstraint.activate([
            bandHeight, roomy,
            band.topAnchor.constraint(equalTo: topAnchor),
            band.leadingAnchor.constraint(equalTo: leadingAnchor),
            band.trailingAnchor.constraint(equalTo: trailingAnchor),
            bar.centerYAnchor.constraint(equalTo: band.centerYAnchor),
            bar.leadingAnchor.constraint(equalTo: leadingAnchor, constant: barInset),
            bar.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -barInset),
            web.topAnchor.constraint(equalTo: band.bottomAnchor),
            web.leadingAnchor.constraint(equalTo: leadingAnchor),
            web.trailingAnchor.constraint(equalTo: trailingAnchor),
            web.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
    }

    // Typed text becomes a URL: localhost and host:port get http, other hosts https.
    func load(_ text: String) {
        var s = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return }
        if !s.contains("://") {
            let local = s.hasPrefix("localhost") || s.hasPrefix("127.") || s.range(of: #"^[\w.-]+:\d+"#, options: .regularExpression) != nil
            s = (local ? "http://" : "https://") + s
        }
        guard let url = URL(string: s), let scheme = url.scheme, ["http", "https"].contains(scheme) else { return }
        web.load(URLRequest(url: url))
    }

    func focusAddress() { window?.makeFirstResponder(address) }

    @objc private func go() { load(address.stringValue) }
    @objc private func back() { web.goBack() }
    @objc private func forward() { web.goForward() }
    @objc private func reload() { web.reload() }

    // Pressing the button starts picking; pressing it again finishes and sends.
    @objc private func togglePick() {
        let on = pickButton.state == .on
        showPicking(on, count: 0)
        web.evaluateJavaScript("window.__agentDeskPick?.(\(on))", in: nil, in: pickerWorld) { _ in }
        if on { window?.makeFirstResponder(web) }
    }

    // Starts picking from outside (the View menu's Pick Element).
    func startPicking() {
        pickButton.state = .on
        togglePick()
    }

    // While picking, the button is filled with the accent colour and shows
    // how many elements are selected.
    private func showPicking(_ on: Bool, count: Int) {
        pickButton.wantsLayer = true
        pickButton.layer?.cornerRadius = 6
        pickButton.layer?.backgroundColor = on ? NSColor.controlAccentColor.withAlphaComponent(0.22).cgColor : nil
        pickButton.contentTintColor = on ? .controlAccentColor : .secondaryLabelColor
        pickCount.isHidden = !on || count == 0
        pickCount.stringValue = "\(count)"
        pickButton.toolTip = on
            ? "Selecting: click elements to select or deselect, then press this, Enter or Esc to send \(count) element\(count == 1 ? "" : "s")"
            : "Pick elements to send"
    }

    @objc private func screenshot() {
        let title = web.title ?? ""
        let url = web.url?.absoluteString ?? ""
        snapshot(nil) { [weak self] png in
            self?.onAttach?(Attachment(png: png, note: "Screenshot of \"\(title)\" (\(url))"))
        }
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        address.stringValue = webView.url?.absoluteString ?? ""
        onURL?(address.stringValue)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        let now = Date()
        if let prev = lastWebCrash, now.timeIntervalSince(prev) < 15 {
            rapidWebCrashes += 1
        } else {
            rapidWebCrashes = 1
        }
        lastWebCrash = now
        if rapidWebCrashes > 3 {
            macLog("browser WebContent process crashed repeatedly (count=\(rapidWebCrashes)); stopping auto-reload")
            return
        }
        macLog("browser WebContent process terminated (count=\(rapidWebCrashes)); reloading")
        if webView.url != nil {
            webView.reload()
        }
    }

    // Untrusted input from the page world is ignored; only the picker's world can post here.
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let body = message.body as? [String: Any] else { return }
        if let count = body["count"] as? Int {
            showPicking(true, count: max(0, count))
            return
        }
        pickButton.state = .off
        showPicking(false, count: 0)
        guard body["cancelled"] == nil, let items = body["items"] as? [[String: Any]] else { return }
        let url = (body["url"] as? String) ?? ""
        for (i, item) in items.prefix(maxPicks).enumerated() {
            guard let rect = item["rect"] as? [String: Double],
                  let x = rect["x"], let y = rect["y"], let w = rect["width"], let h = rect["height"],
                  [x, y, w, h].allSatisfy(\.isFinite) else { continue }
            let zoom = web.pageZoom
            let r = CGRect(x: x * zoom, y: y * zoom, width: w * zoom, height: h * zoom)
                .insetBy(dx: -snapshotPadding, dy: -snapshotPadding)
                .intersection(web.bounds)
            let note = pickNote(item, url: url, index: i + 1, of: min(items.count, maxPicks))
            snapshot(r.isEmpty ? nil : r) { [weak self] png in self?.onAttach?(Attachment(png: png, note: note)) }
        }
    }

    private func pickNote(_ body: [String: Any], url: String, index: Int, of total: Int) -> String {
        func field(_ k: String, _ n: Int) -> String {
            String(((body[k] as? String) ?? "").replacingOccurrences(of: "\n", with: " ").prefix(n))
        }
        let which = total > 1 ? "Element \(index) of \(total)" : "Element"
        var note = "\(which) on \(String(url.prefix(300))): \(field("selector", 300)) (\(field("tag", 40)))"
        let text = field("text", noteTextChars)
        if !text.isEmpty { note += "\nText: \"\(text)\"" }
        note += "\nHTML: \(field("html", noteHTMLChars))"
        return note
    }

    private func snapshot(_ rect: CGRect?, done: @escaping (Data) -> Void) {
        let config = WKSnapshotConfiguration()
        if let rect { config.rect = rect }
        web.takeSnapshot(with: config) { image, error in
            guard let image, let tiff = image.tiffRepresentation, let rep = NSBitmapImageRep(data: tiff),
                  let png = rep.representation(using: .png, properties: [:]) else {
                macLog("browser snapshot failed: \(error?.localizedDescription ?? "no image")")
                return
            }
            done(png)
        }
    }
}

extension BrowserPane {
    // The page's bar is this tall on screen (it grows with zoom); the
    // controls sit centred on it and the page starts under it.
    func setBar(_ height: CGFloat) {
        guard height.isFinite, height >= 0, height != bandHeight.constant else { return }
        bandHeight.constant = height
        sizeAddress(for: height)
    }

    fileprivate func sizeAddress(for bar: CGFloat) {
        guard let fit = addressSizes.first(where: { bar >= $0.minBar }), address.controlSize != fit.size else { return }
        address.controlSize = fit.size
        address.font = .systemFont(ofSize: fit.font)
    }
}
