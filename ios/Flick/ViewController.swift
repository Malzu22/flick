import UIKit
import WebKit
import PhotosUI
import Photos
import QuickLook
import UniformTypeIdentifiers
import Mobile

final class ViewController: UIViewController, WKScriptMessageHandler, WKNavigationDelegate,
    UIDocumentPickerDelegate, PHPickerViewControllerDelegate, QLPreviewControllerDataSource {

    private var web: WKWebView!
    private var pickMode = ""
    private var previewURL: URL?
    private var scoped: [URL] = []
    private var dark = false
    private var bgTask: UIBackgroundTaskIdentifier = .invalid

    private static let paper = UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.07, green: 0.086, blue: 0.12, alpha: 1) : UIColor(red: 0.953, green: 0.957, blue: 0.937, alpha: 1) }

    override func loadView() {
        let cfg = WKWebViewConfiguration()
        let caps = "window.FlickNativeCaps=[\"pickFiles\",\"pickMedia\",\"pickFolder\",\"open\",\"share\",\"reveal\",\"copy\",\"openUrl\",\"saveMedia\"];"
        cfg.userContentController.addUserScript(WKUserScript(source: caps, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        cfg.userContentController.add(self, name: "flick")
        web = WKWebView(frame: .zero, configuration: cfg)
        web.navigationDelegate = self
        web.isOpaque = false
        web.backgroundColor = Self.paper
        web.scrollView.backgroundColor = Self.paper
        web.scrollView.contentInsetAdjustmentBehavior = .never
        web.scrollView.bounces = false
        view = web
        view.backgroundColor = Self.paper
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        let nc = NotificationCenter.default
        nc.addObserver(self, selector: #selector(foreground), name: UIApplication.willEnterForegroundNotification, object: nil)
        nc.addObserver(self, selector: #selector(background), name: UIApplication.didEnterBackgroundNotification, object: nil)
        DispatchQueue.global(qos: .userInitiated).async {
            let fm = FileManager.default
            let support = fm.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Flick")
            let docs = fm.urls(for: .documentDirectory, in: .userDomainMask)[0]
            let caches = fm.urls(for: .cachesDirectory, in: .userDomainMask)[0]
            try? fm.createDirectory(at: support, withIntermediateDirectories: true)
            let name = UIDevice.current.name
            let result = MobileStart(support.path, docs.path, caches.path, name, UIDevice.current.model, "ios", nil)
            DispatchQueue.main.async {
                if result.hasPrefix("http"), let u = URL(string: result) {
                    self.web.load(URLRequest(url: u))
                } else {
                    self.web.loadHTMLString("<p style='font:18px -apple-system;padding:40px'>Flick couldn't start: \(result)</p>", baseURL: nil)
                }
            }
        }
    }

    override var preferredStatusBarStyle: UIStatusBarStyle { dark ? .lightContent : .darkContent }

    // ---------- app lifecycle ----------

    @objc private func foreground() {
        endBackgroundTask()
        DispatchQueue.global().async {
            MobileResume() // iOS closes listening sockets while the app is suspended
            DispatchQueue.main.async { self.send(["type": "resume"]) }
        }
    }

    @objc private func background() {
        // Ask for extra time so running transfers can finish.
        bgTask = UIApplication.shared.beginBackgroundTask(withName: "flick-transfers") { [weak self] in self?.endBackgroundTask() }
        func check() {
            DispatchQueue.main.asyncAfter(deadline: .now() + 2) { [weak self] in
                guard let self = self, self.bgTask != .invalid else { return }
                if MobileActiveTransfers() == 0 { self.endBackgroundTask() } else { check() }
            }
        }
        check()
    }

    private func endBackgroundTask() {
        if bgTask != .invalid {
            UIApplication.shared.endBackgroundTask(bgTask)
            bgTask = .invalid
        }
    }

    // ---------- talking to the interface ----------

    private func send(_ msg: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: msg), let json = String(data: data, encoding: .utf8) else { return }
        web.evaluateJavaScript("window.flickNative && window.flickNative.receive(\(json))", completionHandler: nil)
    }

    private func picked(_ items: [[String: Any]]) { send(["type": "picked", "sources": items]) }

    func userContentController(_ uc: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let body = message.body as? [String: Any], let cmd = body["cmd"] as? String else { return }
        let path = body["path"] as? String ?? ""
        switch cmd {
        case "pickFiles":
            pickMode = "files"
            let p = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: true)
            p.allowsMultipleSelection = true
            p.delegate = self
            present(p, animated: true)
        case "pickFolder":
            pickMode = "folder"
            let p = UIDocumentPickerViewController(forOpeningContentTypes: [.folder])
            p.delegate = self
            present(p, animated: true)
        case "pickMedia":
            var c = PHPickerConfiguration()
            c.selectionLimit = 0
            c.filter = .any(of: [.images, .videos])
            c.preferredAssetRepresentationMode = .current // originals, no re-encoding
            let p = PHPickerViewController(configuration: c)
            p.delegate = self
            present(p, animated: true)
        case "open":
            previewURL = URL(fileURLWithPath: path)
            let q = QLPreviewController()
            q.dataSource = self
            present(q, animated: true)
        case "share":
            let a = UIActivityViewController(activityItems: [URL(fileURLWithPath: path)], applicationActivities: nil)
            a.popoverPresentationController?.sourceView = view
            a.popoverPresentationController?.sourceRect = CGRect(x: view.bounds.midX, y: view.bounds.midY, width: 1, height: 1)
            present(a, animated: true)
        case "reveal":
            let enc = path.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? path
            if let u = URL(string: "shareddocuments://" + enc) { UIApplication.shared.open(u) }
        case "copy":
            UIPasteboard.general.string = body["text"] as? String ?? ""
        case "openUrl":
            if let s = body["url"] as? String, let u = URL(string: s) { UIApplication.shared.open(u) }
        case "saveMedia":
            saveToPhotos(URL(fileURLWithPath: path))
        case "theme":
            dark = body["dark"] as? Bool ?? false
            overrideUserInterfaceStyle = dark ? .dark : .light
            setNeedsStatusBarAppearanceUpdate()
        default:
            break
        }
    }

    // ---------- pickers ----------

    private func describe(_ u: URL, dir: Bool = false) -> [String: Any] {
        let attrs = try? FileManager.default.attributesOfItem(atPath: u.path)
        let size = (attrs?[.size] as? NSNumber)?.int64Value ?? 0
        let mtime = Int64(((attrs?[.modificationDate] as? Date)?.timeIntervalSince1970 ?? 0) * 1000)
        return ["kind": "path", "ref": u.path, "name": u.lastPathComponent, "size": dir ? folderSize(u) : size, "mtime": mtime, "dir": dir]
    }

    private func folderSize(_ u: URL) -> Int64 {
        var total: Int64 = 0
        if let e = FileManager.default.enumerator(at: u, includingPropertiesForKeys: [.fileSizeKey]) {
            for case let f as URL in e {
                total += Int64((try? f.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0)
            }
        }
        return total
    }

    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        if pickMode == "folder", let u = urls.first {
            _ = u.startAccessingSecurityScopedResource() // kept open while Flick runs
            scoped.append(u)
            send(["type": "toast", "level": "info", "msg": "Reading folder…"])
            DispatchQueue.global().async {
                let item = self.describe(u, dir: true)
                DispatchQueue.main.async { self.picked([item]) }
            }
        } else {
            picked(urls.map { describe($0) })
        }
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) { send(["type": "cancelled"]) }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        picker.dismiss(animated: true)
        if results.isEmpty { send(["type": "cancelled"]); return }
        send(["type": "toast", "level": "info", "msg": results.count == 1 ? "Getting it ready…" : "Getting \(results.count) items ready…"])
        let fm = FileManager.default
        let dir = fm.temporaryDirectory.appendingPathComponent("picked-" + UUID().uuidString)
        try? fm.createDirectory(at: dir, withIntermediateDirectories: true)
        let group = DispatchGroup()
        let lock = NSLock()
        var items: [[String: Any]] = []
        for r in results {
            let p = r.itemProvider
            let ids = p.registeredTypeIdentifiers
            let type = ids.first { UTType($0)?.conforms(to: .movie) == true }
                ?? ids.first { UTType($0)?.conforms(to: .image) == true }
                ?? ids.first
            guard let t = type else { continue }
            group.enter()
            p.loadFileRepresentation(forTypeIdentifier: t) { url, _ in
                defer { group.leave() }
                guard let url = url else { return }
                var name = p.suggestedName ?? url.deletingPathExtension().lastPathComponent
                let ext = url.pathExtension
                if !ext.isEmpty && !name.lowercased().hasSuffix("." + ext.lowercased()) { name += "." + ext }
                var dest = dir.appendingPathComponent(name)
                var n = 1
                while fm.fileExists(atPath: dest.path) {
                    dest = dir.appendingPathComponent("\((name as NSString).deletingPathExtension) (\(n)).\(ext)")
                    n += 1
                }
                // The system deletes `url` when this returns, so link or copy it now.
                do { try fm.linkItem(at: url, to: dest) } catch {
                    do { try fm.copyItem(at: url, to: dest) } catch { return }
                }
                let item = self.describe(dest)
                lock.lock(); items.append(item); lock.unlock()
            }
        }
        group.notify(queue: .main) {
            if items.isEmpty { self.send(["type": "error", "msg": "Couldn't read those items"]) } else { self.picked(items) }
        }
    }

    // ---------- files ----------

    func numberOfPreviewItems(in controller: QLPreviewController) -> Int { previewURL == nil ? 0 : 1 }
    func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> QLPreviewItem { (previewURL ?? URL(fileURLWithPath: "/")) as NSURL }

    private func saveToPhotos(_ u: URL) {
        PHPhotoLibrary.requestAuthorization(for: .addOnly) { status in
            guard status == .authorized || status == .limited else {
                DispatchQueue.main.async { self.send(["type": "error", "msg": "Allow Flick to add photos in Settings"]) }
                return
            }
            let isVideo = UTType(filenameExtension: u.pathExtension)?.conforms(to: .movie) ?? false
            PHPhotoLibrary.shared().performChanges({
                if isVideo { PHAssetChangeRequest.creationRequestForAssetFromVideo(atFileURL: u) }
                else { PHAssetChangeRequest.creationRequestForAssetFromImage(atFileURL: u) }
            }) { ok, _ in
                DispatchQueue.main.async { self.send(["type": "toast", "level": ok ? "ok" : "error", "msg": ok ? "Saved to Photos" : "Couldn't save to Photos"]) }
            }
        }
    }

    // ---------- navigation ----------

    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        if let u = navigationAction.request.url, let host = u.host, host != "127.0.0.1", u.scheme == "http" || u.scheme == "https" {
            UIApplication.shared.open(u)
            decisionHandler(.cancel)
            return
        }
        decisionHandler(.allow)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { webView.reload() }
}
