package app.flick

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.app.DownloadManager
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.provider.OpenableColumns
import android.webkit.JavascriptInterface
import android.webkit.MimeTypeMap
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Toast
import androidx.core.content.FileProvider
import androidx.core.view.WindowCompat
import mobile.Mobile
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors

class MainActivity : Activity() {
    private lateinit var web: WebView
    private var pageReady = false
    private val pending = mutableListOf<String>()
    private val io = Executors.newSingleThreadExecutor()

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        web = WebView(this)
        web.setBackgroundColor(Color.TRANSPARENT)
        setContentView(web)
        with(web.settings) {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            mediaPlaybackRequiresUserGesture = true
        }
        web.addJavascriptInterface(Bridge(), "FlickAndroid")
        web.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                if (request.url.host == "127.0.0.1") return false
                openExternal(request.url)
                return true
            }

            override fun onPageFinished(view: WebView, url: String) {
                pageReady = true
                val queued = pending.toList()
                pending.clear()
                queued.forEach { deliver(it) }
            }
        }
        web.webChromeClient = WebChromeClient()
        askPermissions()
        startEngine()
        handleShare(intent)
    }

    private fun startEngine() {
        try {
            val svc = Intent(this, FlickService::class.java)
            if (Build.VERSION.SDK_INT >= 26) startForegroundService(svc) else startService(svc)
        } catch (_: Exception) {
        }
        io.execute {
            val url = FlickEngine.start(applicationContext)
            runOnUiThread {
                if (url != null) web.loadUrl(url)
                else web.loadData(
                    "<p style='font:18px sans-serif;padding:24px'>Flick couldn't start: " +
                        FlickEngine.lastError.replace("<", "&lt;") + "</p>",
                    "text/html", "utf-8",
                )
            }
        }
    }

    override fun onResume() {
        super.onResume()
        FlickEngine.activityVisible = true
        if (pageReady) deliver("""{"type":"resume"}""")
    }

    override fun onPause() {
        super.onPause()
        FlickEngine.activityVisible = false
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleShare(intent)
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        moveTaskToBack(true) // keep receiving in the background
    }

    override fun onDestroy() {
        web.destroy()
        super.onDestroy()
    }

    // ---------- talking to the interface ----------

    private fun deliver(json: String) {
        runOnUiThread {
            if (!pageReady) {
                pending.add(json)
                return@runOnUiThread
            }
            web.evaluateJavascript("window.flickNative && window.flickNative.receive($json)", null)
        }
    }

    private fun picked(arr: JSONArray) = deliver(JSONObject().put("type", "picked").put("sources", arr).toString())

    inner class Bridge {
        @JavascriptInterface
        fun caps(): String = """["pickFiles","pickMedia","pickFolder","open","share","reveal","copy","openUrl"]"""

        @JavascriptInterface
        fun call(json: String) {
            val o = try { JSONObject(json) } catch (_: Exception) { return }
            runOnUiThread { handle(o) }
        }
    }

    private fun handle(o: JSONObject) {
        when (o.optString("cmd")) {
            "pickFiles" -> pick(
                Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*")
                    .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true),
                REQ_FILES,
            )
            "pickMedia" -> pickMedia()
            "pickFolder" -> pick(Intent(Intent.ACTION_OPEN_DOCUMENT_TREE), REQ_TREE)
            "open" -> openFile(o.optString("path"))
            "share" -> shareFile(o.optString("path"))
            "reveal" -> openExternal(null, Intent(DownloadManager.ACTION_VIEW_DOWNLOADS))
            "copy" -> {
                val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                cm.setPrimaryClip(ClipData.newPlainText("Flick", o.optString("text")))
            }
            "openUrl" -> openExternal(Uri.parse(o.optString("url")))
            "theme" -> applyTheme(o.optBoolean("dark"))
        }
    }

    private fun pick(i: Intent, req: Int) {
        try {
            startActivityForResult(i, req)
        } catch (_: ActivityNotFoundException) {
            Toast.makeText(this, "No file picker found on this phone", Toast.LENGTH_LONG).show()
            deliver("""{"type":"cancelled"}""")
        }
    }

    private fun pickMedia() {
        val i = if (Build.VERSION.SDK_INT >= 33) {
            Intent(MediaStore.ACTION_PICK_IMAGES).putExtra(MediaStore.EXTRA_PICK_IMAGES_MAX, MediaStore.getPickImagesMaxLimit())
        } else {
            Intent(Intent.ACTION_GET_CONTENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*")
                .putExtra(Intent.EXTRA_MIME_TYPES, arrayOf("image/*", "video/*"))
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
        }
        pick(i, REQ_MEDIA)
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == REQ_PERMS) return
        if (resultCode != RESULT_OK || data == null) {
            deliver("""{"type":"cancelled"}""")
            return
        }
        when (requestCode) {
            REQ_FILES, REQ_MEDIA -> {
                val uris = mutableListOf<Uri>()
                val clip = data.clipData
                if (clip != null) for (i in 0 until clip.itemCount) clip.getItemAt(i).uri?.let { uris.add(it) }
                else data.data?.let { uris.add(it) }
                val persist = requestCode == REQ_FILES
                io.execute {
                    val arr = JSONArray()
                    for (u in uris) {
                        if (persist) {
                            try { contentResolver.takePersistableUriPermission(u, Intent.FLAG_GRANT_READ_URI_PERMISSION) } catch (_: Exception) {}
                        }
                        describe(u)?.let { arr.put(it) }
                    }
                    picked(arr)
                }
            }
            REQ_TREE -> {
                val tree = data.data ?: return
                try { contentResolver.takePersistableUriPermission(tree, Intent.FLAG_GRANT_READ_URI_PERMISSION) } catch (_: Exception) {}
                deliver("""{"type":"toast","level":"info","msg":"Reading folder…"}""")
                io.execute { picked(walkTree(tree)) }
            }
        }
    }

    /** Describes one picked document for the engine. */
    private fun describe(u: Uri): JSONObject? {
        var name = u.lastPathSegment ?: "file"
        var size = -1L
        var mtime = 0L
        try {
            contentResolver.query(u, null, null, null, null)?.use { c ->
                if (c.moveToFirst()) {
                    c.getColumnIndex(OpenableColumns.DISPLAY_NAME).let { if (it >= 0 && !c.isNull(it)) name = c.getString(it) }
                    c.getColumnIndex(OpenableColumns.SIZE).let { if (it >= 0 && !c.isNull(it)) size = c.getLong(it) }
                    c.getColumnIndex(DocumentsContract.Document.COLUMN_LAST_MODIFIED).let { if (it >= 0 && !c.isNull(it)) mtime = c.getLong(it) }
                }
            }
        } catch (_: Exception) {
        }
        if (size < 0) {
            size = try { contentResolver.openFileDescriptor(u, "r")?.use { it.statSize } ?: -1L } catch (_: Exception) { -1L }
        }
        if (size < 0) {
            // Unknown size (some cloud apps): copy it locally first.
            return try {
                val dir = File(cacheDir, "picked").apply { mkdirs() }
                val f = File(dir, System.currentTimeMillis().toString() + "_" + name.replace('/', '_'))
                contentResolver.openInputStream(u)?.use { input -> f.outputStream().use { input.copyTo(it, 1 shl 20) } }
                JSONObject().put("kind", "path").put("ref", f.absolutePath).put("name", name).put("size", f.length()).put("mtime", mtime).put("rel", name)
            } catch (_: Exception) {
                null
            }
        }
        return JSONObject().put("kind", "uri").put("ref", u.toString()).put("name", name).put("size", size).put("mtime", mtime)
    }

    /** Lists every file in a picked folder, keeping the folder structure. */
    private fun walkTree(tree: Uri): JSONArray {
        val out = JSONArray()
        val rootId = DocumentsContract.getTreeDocumentId(tree)
        var rootName = "Folder"
        try {
            contentResolver.query(
                DocumentsContract.buildDocumentUriUsingTree(tree, rootId),
                arrayOf(DocumentsContract.Document.COLUMN_DISPLAY_NAME), null, null, null,
            )?.use { c -> if (c.moveToFirst() && !c.isNull(0)) rootName = c.getString(0) }
        } catch (_: Exception) {
        }
        val cols = arrayOf(
            DocumentsContract.Document.COLUMN_DOCUMENT_ID,
            DocumentsContract.Document.COLUMN_DISPLAY_NAME,
            DocumentsContract.Document.COLUMN_MIME_TYPE,
            DocumentsContract.Document.COLUMN_SIZE,
            DocumentsContract.Document.COLUMN_LAST_MODIFIED,
        )
        fun walk(docId: String, rel: String) {
            var any = false
            try {
                contentResolver.query(DocumentsContract.buildChildDocumentsUriUsingTree(tree, docId), cols, null, null, null)?.use { c ->
                    while (c.moveToNext()) {
                        any = true
                        val id = c.getString(0) ?: continue
                        val name = c.getString(1) ?: continue
                        val mime = c.getString(2)
                        if (mime == DocumentsContract.Document.MIME_TYPE_DIR) {
                            walk(id, "$rel/$name")
                            continue
                        }
                        val lower = name.lowercase()
                        if (lower == ".ds_store" || lower == "thumbs.db" || lower == "desktop.ini") continue
                        val u = DocumentsContract.buildDocumentUriUsingTree(tree, id)
                        out.put(
                            JSONObject().put("kind", "uri").put("ref", u.toString()).put("name", name)
                                .put("size", if (c.isNull(3)) 0L else c.getLong(3))
                                .put("mtime", if (c.isNull(4)) 0L else c.getLong(4))
                                .put("rel", "$rel/$name"),
                        )
                    }
                }
            } catch (_: Exception) {
            }
            if (!any && rel.contains('/')) {
                out.put(JSONObject().put("kind", "uri").put("ref", "dir:$rel").put("name", rel.substringAfterLast('/')).put("dir", true).put("rel", rel))
            }
        }
        walk(rootId, rootName)
        return out
    }

    // ---------- share sheet: "Send with Flick" from other apps ----------

    private fun handleShare(i: Intent?) {
        if (i == null) return
        val uris = mutableListOf<Uri>()
        when (i.action) {
            Intent.ACTION_SEND -> {
                @Suppress("DEPRECATION")
                val u = i.getParcelableExtra<Uri>(Intent.EXTRA_STREAM)
                if (u != null) uris.add(u)
                else i.getStringExtra(Intent.EXTRA_TEXT)?.let { t ->
                    deliver(JSONObject().put("type", "text").put("text", t).toString())
                }
            }
            Intent.ACTION_SEND_MULTIPLE -> {
                @Suppress("DEPRECATION")
                i.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM)?.let { uris.addAll(it) }
            }
            else -> return
        }
        i.action = null // don't handle twice
        if (uris.isEmpty()) return
        io.execute {
            val arr = JSONArray()
            uris.forEach { u -> describe(u)?.let { arr.put(it) } }
            if (arr.length() < uris.size) {
                deliver("""{"type":"error","msg":"Flick wasn't allowed to read ${if (uris.size == 1) "that file" else "some of those files"}. Try adding it with the Files button."}""")
            }
            if (arr.length() > 0) picked(arr)
        }
    }

    // ---------- files ----------

    private fun uriFor(path: String): Uri? = try {
        FileProvider.getUriForFile(this, "$packageName.files", File(path))
    } catch (_: Exception) {
        null
    }

    private fun mimeOf(path: String): String =
        MimeTypeMap.getSingleton().getMimeTypeFromExtension(File(path).extension.lowercase()) ?: "*/*"

    private fun openFile(path: String) {
        val u = uriFor(path) ?: return
        openExternal(null, Intent(Intent.ACTION_VIEW).setDataAndType(u, mimeOf(path)).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION))
    }

    private fun shareFile(path: String) {
        val u = uriFor(path) ?: return
        val send = Intent(Intent.ACTION_SEND).setType(mimeOf(path)).putExtra(Intent.EXTRA_STREAM, u)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        openExternal(null, Intent.createChooser(send, "Share"))
    }

    private fun openExternal(u: Uri?, intent: Intent? = null) {
        try {
            startActivity(intent ?: Intent(Intent.ACTION_VIEW, u))
        } catch (_: Exception) {
            Toast.makeText(this, "No app can open this", Toast.LENGTH_SHORT).show()
        }
    }

    private fun applyTheme(dark: Boolean) {
        val bar = if (dark) Color.parseColor("#12161F") else Color.parseColor("#F3F4EF")
        val nav = if (dark) Color.parseColor("#181D29") else Color.parseColor("#FBFBF8")
        @Suppress("DEPRECATION")
        window.statusBarColor = bar
        @Suppress("DEPRECATION")
        window.navigationBarColor = nav
        val c = WindowCompat.getInsetsController(window, window.decorView)
        c.isAppearanceLightStatusBars = !dark
        c.isAppearanceLightNavigationBars = !dark
    }

    // ---------- permissions ----------

    private fun askPermissions() {
        val need = mutableListOf<String>()
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            need += Manifest.permission.POST_NOTIFICATIONS
        }
        if (Build.VERSION.SDK_INT <= 29 && checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) != PackageManager.PERMISSION_GRANTED) {
            need += Manifest.permission.WRITE_EXTERNAL_STORAGE
        }
        if (need.isNotEmpty()) requestPermissions(need.toTypedArray(), REQ_PERMS)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        val i = permissions.indexOf(Manifest.permission.WRITE_EXTERNAL_STORAGE)
        if (i >= 0 && grantResults.getOrNull(i) == PackageManager.PERMISSION_GRANTED) {
            io.execute { Mobile.setDownloadDir(FlickEngine.downloadDir(applicationContext).absolutePath) }
        }
    }

    companion object {
        private const val REQ_FILES = 1
        private const val REQ_MEDIA = 2
        private const val REQ_TREE = 3
        private const val REQ_PERMS = 9
    }
}
