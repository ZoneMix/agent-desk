// Mac notifications for Agent Desk. The page posts {type: "notify", key,
// title, body} to window.webkit.messageHandlers.agentdesk when an agent needs
// you or finishes while the app is in the background; clicking the
// notification brings the app forward and opens that chat.
import AppKit
import UserNotifications
import WebKit

let notifyHandlerName = "agentdesk"
private let maxTitle = 120
private let maxBody = 300
private let chatKeyPattern = "^agent:[A-Za-z0-9:._-]+$"

final class Notifier: NSObject, WKScriptMessageHandler, UNUserNotificationCenterDelegate {
    weak var webView: WKWebView?
    private var authorized = false

    func start() {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        center.requestAuthorization(options: [.alert, .sound]) { granted, error in
            if let error = error { macLog("notification permission failed: \(error.localizedDescription)") }
            DispatchQueue.main.async { self.authorized = granted }
        }
    }

    // Untrusted input from the page: check every field before using it.
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard authorized,
              let body = message.body as? [String: Any],
              body["type"] as? String == "notify",
              let key = body["key"] as? String, key.range(of: chatKeyPattern, options: .regularExpression) != nil,
              let title = body["title"] as? String
        else { return }
        let content = UNMutableNotificationContent()
        content.title = String(title.prefix(maxTitle))
        content.body = String((body["body"] as? String ?? "").prefix(maxBody))
        content.sound = .default
        content.userInfo = ["key": key]
        // One notification per chat: a newer one replaces the older.
        let request = UNNotificationRequest(identifier: key, content: content, trigger: nil)
        UNUserNotificationCenter.current().add(request) { error in
            if let error = error { macLog("posting a notification failed: \(error.localizedDescription)") }
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler done: @escaping () -> Void) {
        defer { done() }
        guard let key = response.notification.request.content.userInfo["key"] as? String,
              key.range(of: chatKeyPattern, options: .regularExpression) != nil,
              let data = try? JSONSerialization.data(withJSONObject: [key]),
              let json = String(data: data, encoding: .utf8)
        else { return }
        DispatchQueue.main.async {
            NSApp.activate(ignoringOtherApps: true)
            self.webView?.window?.makeKeyAndOrderFront(nil)
            // json is a one-element array literal, so the key reaches the page as a string, never as code.
            self.webView?.evaluateJavaScript("window.agentDeskOpenChat?.(\(json)[0])") { _, error in
                if let error = error { macLog("opening the chat failed: \(error.localizedDescription)") }
            }
        }
    }

    // Shown even if the app is in front; the page only asks while it's in the background.
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void) {
        done([.banner, .sound])
    }
}
