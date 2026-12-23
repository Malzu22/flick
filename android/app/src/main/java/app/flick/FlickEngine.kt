package app.flick

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.MediaScannerConnection
import android.net.Uri
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Environment
import android.provider.Settings
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import mobile.Mobile
import mobile.Platform
import java.io.File
import java.net.Inet4Address
import java.net.NetworkInterface

/** Runs the shared Flick engine inside the app process. */
object FlickEngine {
    const val CH_SERVICE = "ready"
    const val CH_EVENTS = "transfers"

    @Volatile var url: String? = null
    @Volatile var lastError: String = ""
    @Volatile var activityVisible = false
    lateinit var app: Context
        private set
    private var multicastLock: WifiManager.MulticastLock? = null
    private var wifiLock: WifiManager.WifiLock? = null
    private var noticeId = 100

    @Synchronized
    fun start(ctx: Context): String? {
        url?.let { return it }
        app = ctx.applicationContext
        createChannels()
        val data = File(app.filesDir, "flick").absolutePath
        val result = Mobile.start(
            data,
            downloadDir(app).absolutePath,
            app.cacheDir.absolutePath,
            deviceName(),
            Build.MANUFACTURER.replaceFirstChar { it.uppercase() } + " " + Build.MODEL,
            "android",
            Hooks,
        )
        if (result.isNullOrEmpty() || result.startsWith("error")) {
            lastError = result ?: ""
            return null
        }
        url = result
        acquireLocks()
        return result
    }

    @Synchronized
    fun stop() {
        try { Mobile.stop() } catch (_: Throwable) {}
        url = null
        try { multicastLock?.release() } catch (_: Throwable) {}
        try { wifiLock?.release() } catch (_: Throwable) {}
    }

    /** Download/Flick when the app may write there, otherwise the app's own folder. */
    fun downloadDir(ctx: Context): File {
        @Suppress("DEPRECATION")
        val pub = File(Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS), "Flick")
        if (canWrite(pub)) return pub
        val own = File(ctx.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: ctx.filesDir, "Flick")
        own.mkdirs()
        return own
    }

    private fun canWrite(dir: File): Boolean = try {
        dir.mkdirs()
        val t = File(dir, ".flick-write-test")
        t.writeText("ok")
        t.delete()
        true
    } catch (_: Exception) {
        false
    }

    private fun deviceName(): String {
        val n = try { Settings.Global.getString(app.contentResolver, "device_name") } catch (_: Exception) { null }
        return if (!n.isNullOrBlank()) n else Build.MODEL
    }

    private fun acquireLocks() {
        val wm = app.getSystemService(Context.WIFI_SERVICE) as? WifiManager ?: return
        try {
            // Without this Android drops the discovery packets other devices send.
            multicastLock = wm.createMulticastLock("flick").apply { setReferenceCounted(false); acquire() }
        } catch (_: Exception) {}
        try {
            @Suppress("DEPRECATION")
            val mode = if (Build.VERSION.SDK_INT >= 29) WifiManager.WIFI_MODE_FULL_LOW_LATENCY else WifiManager.WIFI_MODE_FULL_HIGH_PERF
            wifiLock = wm.createWifiLock(mode, "flick").apply { setReferenceCounted(false); acquire() }
        } catch (_: Exception) {}
    }

    private fun createChannels() {
        if (Build.VERSION.SDK_INT < 26) return
        val nm = app.getSystemService(NotificationManager::class.java) ?: return
        nm.createNotificationChannel(NotificationChannel(CH_SERVICE, "Ready to receive", NotificationManager.IMPORTANCE_MIN).apply {
            description = "Shown while Flick can receive files in the background"
        })
        nm.createNotificationChannel(NotificationChannel(CH_EVENTS, "Incoming files", NotificationManager.IMPORTANCE_HIGH).apply {
            description = "Requests to send you files, and finished transfers"
        })
    }

    fun openAppIntent(ctx: Context): PendingIntent {
        val i = Intent(ctx, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        return PendingIntent.getActivity(ctx, 0, i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    fun notify(title: String, body: String) {
        if (Build.VERSION.SDK_INT >= 33 &&
            ContextCompat.checkSelfPermission(app, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) return
        val n = NotificationCompat.Builder(app, CH_EVENTS)
            .setSmallIcon(R.drawable.ic_notify)
            .setColor(0xFF2F55E4.toInt())
            .setContentTitle(title)
            .setContentText(body)
            .setAutoCancel(true)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setContentIntent(openAppIntent(app))
            .build()
        try {
            NotificationManagerCompat.from(app).notify(noticeId++, n)
        } catch (_: SecurityException) {}
    }
}

/** Callbacks from the engine. */
object Hooks : Platform {
    override fun openFD(uri: String?): Long = try {
        FlickEngine.app.contentResolver.openFileDescriptor(Uri.parse(uri), "r")?.detachFd()?.toLong() ?: -1L
    } catch (_: Exception) {
        -1L
    }

    override fun fileReceived(path: String?) {
        if (path != null) {
            try { MediaScannerConnection.scanFile(FlickEngine.app, arrayOf(path), null, null) } catch (_: Exception) {}
        }
    }

    /** Wi-Fi, hotspot and cable addresses. Mobile data is left out: nobody nearby is on it. */
    override fun addresses(): String = try {
        NetworkInterface.getNetworkInterfaces().asSequence()
            .filter { it.isUp && !it.isLoopback && !it.isPointToPoint && !MOBILE.containsMatchIn(it.name) }
            .flatMap { it.interfaceAddresses.asSequence() }
            .filter { it.address is Inet4Address }
            .joinToString("\n") { "${it.address.hostAddress}/${it.networkPrefixLength}" }
    } catch (_: Exception) {
        ""
    }

    private val MOBILE = Regex("rmnet|ccmni|pdp|clat|dummy")

    override fun showNotice(title: String?, body: String?) {
        if (!FlickEngine.activityVisible) FlickEngine.notify(title ?: "Flick", body ?: "")
    }
}
