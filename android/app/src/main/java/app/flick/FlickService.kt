package app.flick

import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import androidx.core.app.NotificationCompat

/** Keeps Flick running so other devices can send files while it's in the background. */
class FlickService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_OFF) {
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            FlickEngine.stop()
            android.os.Process.killProcess(android.os.Process.myPid())
            return START_NOT_STICKY
        }
        FlickEngine.start(this)
        val off = PendingIntent.getService(
            this, 1, Intent(this, FlickService::class.java).setAction(ACTION_OFF),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val n = NotificationCompat.Builder(this, FlickEngine.CH_SERVICE)
            .setSmallIcon(R.drawable.ic_notify)
            .setColor(0xFF2F55E4.toInt())
            .setContentTitle("Flick is ready")
            .setContentText("Nearby devices can send you files")
            .setOngoing(true)
            .setPriority(NotificationCompat.PRIORITY_MIN)
            .setContentIntent(FlickEngine.openAppIntent(this))
            .addAction(0, "Turn off", off)
            .build()
        try {
            if (Build.VERSION.SDK_INT >= 29) startForeground(1, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
            else startForeground(1, n)
        } catch (_: Exception) {
            // Not allowed right now (e.g. started from the background); the app still works while open.
        }
        return START_STICKY
    }

    companion object {
        const val ACTION_OFF = "app.flick.OFF"
    }
}
