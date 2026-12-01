// Diagnostic file logging, page error forwarding, and engine-origin check
// for the Mac app. Keeps a size-capped log at ~/.local/state/agentdesk/mac.log
// so WebKit process crashes and JS errors leave a trail without needing Console.app.
import Foundation
import WebKit

let pageLogHandlerName = "agentdeskLog"
private let macLogQueue = DispatchQueue(label: "agentdesk.maclog")
private let macLogMaxBytes: UInt64 = 256 * 1024
private let macLogMaxChars = 500

func isEngineMainFrame(_ message: WKScriptMessage) -> Bool {
    let origin = message.frameInfo.securityOrigin
    return message.frameInfo.isMainFrame && origin.host == engineHost && origin.port == enginePort
}

let pageLogScript = """
(() => {
  const post = (msg) => {
    try { window.webkit?.messageHandlers?.agentdeskLog?.postMessage(String(msg || "")); } catch {}
  };
  window.addEventListener("error", (e) => {
    const loc = e.filename ? " @" + e.filename + ":" + e.lineno : "";
    post("error: " + (e.message || e.error || "unknown") + loc);
  });
  window.addEventListener("unhandledrejection", (e) => {
    const r = e.reason;
    post("rejection: " + ((r && (r.stack || r.message)) || r || "unknown"));
  });
})();
"""

private func macLogPath() -> String {
    if let xdg = ProcessInfo.processInfo.environment["XDG_STATE_HOME"]?.trimmingCharacters(in: .whitespacesAndNewlines),
       !xdg.isEmpty {
        return (xdg as NSString).appendingPathComponent("agentdesk/mac.log")
    }
    return (NSHomeDirectory() as NSString).appendingPathComponent(".local/state/agentdesk/mac.log")
}

// Append one sanitized timestamped line to mac.log (mode 0600, rotated at 256 KB).
// Never pass tokens, cookies, or secrets here.
func macLog(_ message: String) {
    let singleLine = message
        .replacingOccurrences(of: "\r", with: " ")
        .replacingOccurrences(of: "\n", with: " ")
        .trimmingCharacters(in: .whitespacesAndNewlines)
    let clean = String(singleLine.prefix(macLogMaxChars))
    guard !clean.isEmpty else { return }
    NSLog("Agent Desk: %@", clean)
    let stamp = ISO8601DateFormatter().string(from: Date())
    let line = "\(stamp) \(clean)\n"
    guard let data = line.data(using: .utf8) else { return }
    macLogQueue.async {
        let path = macLogPath()
        let fm = FileManager.default
        let dir = (path as NSString).deletingLastPathComponent
        try? fm.createDirectory(atPath: dir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        if let attrs = try? fm.attributesOfItem(atPath: path),
           let size = attrs[.size] as? UInt64, size >= macLogMaxBytes {
            let prev = path + ".prev"
            try? fm.removeItem(atPath: prev)
            try? fm.moveItem(atPath: path, toPath: prev)
        }
        if !fm.fileExists(atPath: path) {
            fm.createFile(atPath: path, contents: data, attributes: [.posixPermissions: 0o600])
            return
        }
        do {
            let fh = try FileHandle(forWritingTo: URL(fileURLWithPath: path))
            defer { try? fh.close() }
            try fh.seekToEnd()
            try fh.write(contentsOf: data)
        } catch {
            NSLog("Agent Desk: writing mac.log failed: %@", error.localizedDescription)
        }
    }
}

// Receives uncaught JS errors and promise rejections from the main Agent Desk page.
final class PageLogGlue: NSObject, WKScriptMessageHandler {
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard isEngineMainFrame(message),
              let text = message.body as? String, !text.isEmpty
        else { return }
        macLog("page: \(text)")
    }
}
