import Cocoa
import WebKit

/// Native Mac window around the shared Flick engine, which runs as a helper
/// process bundled inside the app (Contents/Resources/flick-engine).
@main
final class AppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate, WKScriptMessageHandler, WKNavigationDelegate {
    private var window: NSWindow!
    private var web: WKWebView!
    private var engine: Process?
    private var engineIn: Pipe?
    private var quitting = false
    private var buffer = ""

    static func main() {
        let app = NSApplication.shared
        let d = AppDelegate()
        app.delegate = d
        app.setActivationPolicy(.regular)
        app.run()
    }

    func applicationDidFinishLaunching(_ n: Notification) {
        buildMenu()
        makeWindow()
        startEngine()
        NSApp.activate(ignoringOtherApps: true)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        window.makeKeyAndOrderFront(nil)
        return true
    }

    func applicationWillTerminate(_ n: Notification) {
        quitting = true
        engine?.terminate()
        engine?.waitUntilExit()
    }

    // Closing the window keeps Flick receiving in the background (click the Dock icon to reopen).
    func windowShouldClose(_ sender: NSWindow) -> Bool {
        sender.orderOut(nil)
        return false
    }

    // ---------- window ----------

    private func makeWindow() {
        let cfg = WKWebViewConfiguration()
        let caps = "window.FlickNativeCaps=[\"pickFiles\",\"pickFolder\",\"open\",\"reveal\",\"copy\",\"openUrl\"];"
        cfg.userContentController.addUserScript(WKUserScript(source: caps, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        cfg.userContentController.add(self, name: "flick")
        web = WKWebView(frame: .zero, configuration: cfg)
        web.navigationDelegate = self
        web.setValue(false, forKey: "drawsBackground")
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1180, height: 800),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
        window.title = "Flick"
        window.minSize = NSSize(width: 420, height: 560)
        window.isReleasedWhenClosed = false
        window.delegate = self
        window.contentView = web
        window.setFrameAutosaveName("FlickMain")
        if !window.setFrameUsingName("FlickMain") { window.center() }
        window.makeKeyAndOrderFront(nil)
        web.loadHTMLString("<html><body style='background:transparent'></body></html>", baseURL: nil)
    }

    private func buildMenu() {
        let main = NSMenu()
        let appItem = NSMenuItem(); main.addItem(appItem)
        let appMenu = NSMenu()
        appMenu.addItem(withTitle: "About Flick", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: "Hide Flick", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: "Quit Flick", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appItem.submenu = appMenu

        let editItem = NSMenuItem(); main.addItem(editItem)
        let edit = NSMenu(title: "Edit")
        edit.addItem(withTitle: "Undo", action: Selector(("undo:")), keyEquivalent: "z")
        edit.addItem(withTitle: "Redo", action: Selector(("redo:")), keyEquivalent: "Z")
        edit.addItem(.separator())
        edit.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        edit.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        editItem.submenu = edit

        let winItem = NSMenuItem(); main.addItem(winItem)
        let win = NSMenu(title: "Window")
        win.addItem(withTitle: "Close Window", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
        win.addItem(withTitle: "Minimize", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        winItem.submenu = win
        NSApp.windowsMenu = win
        NSApp.mainMenu = main
    }

    // ---------- engine ----------

    private func startEngine() {
        guard let bin = Bundle.main.url(forResource: "flick-engine", withExtension: nil) else {
            fail("The Flick engine is missing from the app.")
            return
        }
        let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Flick")
        try? FileManager.default.createDirectory(at: support, withIntermediateDirectories: true)
        let p = Process()
        p.executableURL = bin
        p.arguments = ["-shell", "-data", support.path]
        let out = Pipe()
        let input = Pipe() // when this app exits the pipe closes and the engine stops
        p.standardOutput = out
        p.standardInput = input
        out.fileHandleForReading.readabilityHandler = { [weak self] h in
            let data = h.availableData
            guard !data.isEmpty, let s = String(data: data, encoding: .utf8) else { return }
            DispatchQueue.main.async { self?.engineSaid(s) }
        }
        p.terminationHandler = { [weak self] _ in
            DispatchQueue.main.async {
                guard let self = self, !self.quitting else { return }
                // Restart once after an unexpected exit.
                DispatchQueue.main.asyncAfter(deadline: .now() + 1) { self.startEngine() }
            }
        }
        do {
            try p.run()
            engine = p
            engineIn = input
        } catch {
            fail("Couldn't start the Flick engine: \(error.localizedDescription)")
        }
    }

    private func engineSaid(_ s: String) {
        buffer += s
        while let r = buffer.range(of: "\n") {
            let line = String(buffer[..<r.lowerBound]).trimmingCharacters(in: .whitespaces)
            buffer.removeSubrange(..<r.upperBound)
            if line.hasPrefix("FLICK_URL="), let u = URL(string: String(line.dropFirst(10))) {
                web.load(URLRequest(url: u))
            } else if line == "FLICK_SHOW" {
                window.makeKeyAndOrderFront(nil)
                NSApp.activate(ignoringOtherApps: true)
            }
        }
    }

    private func fail(_ msg: String) {
        let a = NSAlert()
        a.messageText = "Flick"
        a.informativeText = msg
        a.alertStyle = .critical
        a.runModal()
    }

    // ---------- requests from the interface ----------

    private func send(_ msg: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: msg), let json = String(data: data, encoding: .utf8) else { return }
        web.evaluateJavaScript("window.flickNative && window.flickNative.receive(\(json))", completionHandler: nil)
    }

    func userContentController(_ uc: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let body = message.body as? [String: Any], let cmd = body["cmd"] as? String else { return }
        let path = body["path"] as? String ?? ""
        switch cmd {
        case "pickFiles", "pickFolder":
            let folder = cmd == "pickFolder"
            let panel = NSOpenPanel()
            panel.canChooseFiles = !folder
            panel.canChooseDirectories = folder
            panel.allowsMultipleSelection = true
            panel.prompt = "Add"
            panel.message = folder ? "Choose folders to send" : "Choose files to send"
            panel.beginSheetModal(for: window) { r in
                guard r == .OK else { self.send(["type": "cancelled"]); return }
                let urls = panel.urls
                DispatchQueue.global().async {
                    let items = urls.map { self.describe($0, dir: folder) }
                    DispatchQueue.main.async { self.send(["type": "picked", "sources": items]) }
                }
            }
        case "open":
            NSWorkspace.shared.open(URL(fileURLWithPath: path))
        case "reveal":
            NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
        case "copy":
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(body["text"] as? String ?? "", forType: .string)
        case "openUrl":
            if let s = body["url"] as? String, let u = URL(string: s) { NSWorkspace.shared.open(u) }
        case "theme":
            let dark = body["dark"] as? Bool ?? false
            window.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
        default:
            break
        }
    }

    private func describe(_ u: URL, dir: Bool) -> [String: Any] {
        var size: Int64 = 0
        if dir {
            if let e = FileManager.default.enumerator(at: u, includingPropertiesForKeys: [.fileSizeKey]) {
                for case let f as URL in e { size += Int64((try? f.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0) }
            }
        } else {
            size = Int64((try? u.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0)
        }
        let m = (try? u.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate)?.timeIntervalSince1970 ?? 0
        return ["kind": "path", "ref": u.path, "name": u.lastPathComponent, "size": size, "mtime": Int64(m * 1000), "dir": dir]
    }

    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        if let u = navigationAction.request.url, let host = u.host, host != "127.0.0.1", u.scheme == "http" || u.scheme == "https" {
            NSWorkspace.shared.open(u)
            decisionHandler(.cancel)
            return
        }
        decisionHandler(.allow)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { webView.reload() }
}
