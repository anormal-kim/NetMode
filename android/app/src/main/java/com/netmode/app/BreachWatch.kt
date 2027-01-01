package com.netmode.app

import android.Manifest
import android.app.AlarmManager
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import com.netmode.core.mobile.Mobile
import org.json.JSONObject
import java.util.Calendar

/**
 * Daily automatic email breach watch (v0.6.0, #13) on Android.
 *
 * The Go core stores only the SHA-256 hash of the registered address (plus the
 * display text locally) and enforces "at most once every 24 hours". This helper
 * wakes the check with AlarmManager (no new Gradle dependencies) and posts a
 * local notification only when the breach count increases. Runtime notification
 * permission on Android 13+ is respected: without it the check still updates
 * state and the in-app banner shows the alert instead.
 */
object BreachWatchManager {
    const val CHANNEL_ID = "breach_watch"
    private const val REQUEST_CODE = 4201
    private const val NOTIFICATION_ID = 4201
    const val ACTION_BREACH_WATCH = "com.netmode.app.action.BREACH_WATCH"

    /** Points the Go core at the app's private files directory. */
    fun setUp(context: Context) {
        try {
            Mobile.setDataDir(context.applicationContext.filesDir.absolutePath)
        } catch (_: Throwable) {
        }
    }

    fun statusJson(context: Context): String {
        setUp(context)
        return try {
            Mobile.breachWatchStatusJSON()
        } catch (_: Throwable) {
            "{}"
        }
    }

    /** Saves the email hash for daily monitoring ([등록]). */
    fun register(context: Context, email: String, enabled: Boolean): String {
        setUp(context)
        val raw = try {
            Mobile.breachWatchRegister(email, enabled)
        } catch (_: Throwable) {
            "{}"
        }
        syncSchedule(context)
        return raw
    }

    /** Clears the registration ([해제]) and cancels the scheduled alarm. */
    fun remove(context: Context): String {
        setUp(context)
        val raw = try {
            Mobile.breachWatchRemove()
        } catch (_: Throwable) {
            "{}"
        }
        cancelAlarm(context)
        return raw
    }

    fun setEnabled(context: Context, enabled: Boolean): String {
        setUp(context)
        val raw = try {
            Mobile.breachWatchSetEnabled(enabled)
        } catch (_: Throwable) {
            "{}"
        }
        syncSchedule(context)
        return raw
    }

    fun acknowledge(context: Context): String {
        setUp(context)
        return try {
            Mobile.breachWatchAck()
        } catch (_: Throwable) {
            "{}"
        }
    }

    private fun parse(raw: String): JSONObject = try {
        JSONObject(raw)
    } catch (_: Throwable) {
        JSONObject()
    }

    /** Schedules or cancels the next wake-up to match the saved watch state. */
    fun syncSchedule(context: Context) {
        val status = parse(statusJson(context))
        val enabled = status.optBoolean("registered", false) && status.optBoolean("enabled", false)
        if (!enabled) {
            cancelAlarm(context)
            return
        }
        val next = status.optLong("nextCheckAt", 0L)
        val now = System.currentTimeMillis()
        val triggerAt = if (next > now) next else now + 24L * 60L * 60L * 1000L
        try {
            val alarm = context.getSystemService(Context.ALARM_SERVICE) as AlarmManager
            alarm.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, triggerAt, pendingIntent(context))
        } catch (_: Throwable) {
        }
    }

    private fun pendingIntent(context: Context): PendingIntent {
        val intent = Intent(context.applicationContext, BreachWatchReceiver::class.java)
            .setAction(ACTION_BREACH_WATCH)
        return PendingIntent.getBroadcast(
            context.applicationContext,
            REQUEST_CODE,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
    }

    fun cancelAlarm(context: Context) {
        try {
            val alarm = context.getSystemService(Context.ALARM_SERVICE) as AlarmManager
            val existing = PendingIntent.getBroadcast(
                context.applicationContext,
                REQUEST_CODE,
                Intent(context.applicationContext, BreachWatchReceiver::class.java).setAction(ACTION_BREACH_WATCH),
                PendingIntent.FLAG_NO_CREATE or PendingIntent.FLAG_IMMUTABLE
            )
            if (existing != null) alarm.cancel(existing)
        } catch (_: Throwable) {
        }
    }

    private fun ensureChannel(context: Context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        try {
            val manager = context.getSystemService(NotificationManager::class.java)
            if (manager.getNotificationChannel(CHANNEL_ID) == null) {
                val channel = NotificationChannel(
                    CHANNEL_ID,
                    context.getString(R.string.breach_watch_channel),
                    NotificationManager.IMPORTANCE_DEFAULT
                )
                channel.description = context.getString(R.string.breach_watch_help)
                manager.createNotificationChannel(channel)
            }
        } catch (_: Throwable) {
        }
    }

    /** Posts a local alert notification for a newly detected breach increase. */
    fun notifyNewBreach(context: Context) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            // Without notification permission the in-app banner still appears.
            return
        }
        val status = parse(statusJson(context))
        val alert = status.optJSONObject("alert") ?: return
        val email = status.optString("email", "")
        val found = alert.optInt("found", 0)
        val previous = alert.optInt("previous", 0)
        val added = alert.optInt("newCount", (found - previous).coerceAtLeast(0))
        val text = context.getString(R.string.breach_watch_alert_fmt, email, previous, found, added)
        ensureChannel(context)
        val tapIntent = Intent(context.applicationContext, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        val contentIntent = PendingIntent.getActivity(
            context.applicationContext,
            REQUEST_CODE + 1,
            tapIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val builder = NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_netmode)
            .setContentTitle(context.getString(R.string.breach_watch_alert_title))
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setContentIntent(contentIntent)
            .setAutoCancel(true)
            .setPriority(NotificationCompat.PRIORITY_DEFAULT)
        try {
            val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            manager.notify(NOTIFICATION_ID, builder.build())
        } catch (_: Throwable) {
        }
    }

    /** Formats a millisecond timestamp for the watch status line. */
    fun formatTime(millis: Long): String {
        if (millis <= 0) return "-"
        return try {
            val format = java.text.SimpleDateFormat("yyyy-MM-dd HH:mm", java.util.Locale.getDefault())
            format.format(java.util.Date(millis))
        } catch (_: Throwable) {
            "-"
        }
    }

    /** The next 24-hour slot after an attempt that just finished. */
    fun nextSlotFromNow(): Long {
        val calendar = Calendar.getInstance()
        calendar.add(Calendar.HOUR_OF_DAY, 24)
        return calendar.timeInMillis
    }
}

/** Internal AlarmManager receiver for the daily breach watch. */
class BreachWatchReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        val pending = goAsync()
        val appContext = context.applicationContext
        Thread {
            try {
                BreachWatchManager.setUp(appContext)
                val raw = try {
                    Mobile.breachWatchCheckIfDueJSON()
                } catch (_: Throwable) {
                    ""
                }
                val result = try {
                    JSONObject(raw)
                } catch (_: Throwable) {
                    JSONObject()
                }
                if (result.optBoolean("alert", false)) {
                    BreachWatchManager.notifyNewBreach(appContext)
                }
                BreachWatchManager.syncSchedule(appContext)
            } catch (_: Throwable) {
            } finally {
                try {
                    pending.finish()
                } catch (_: Throwable) {
                }
            }
        }.start()
    }
}
