package com.netmode.app

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.net.VpnService
import android.widget.RemoteViews
import androidx.core.content.ContextCompat

/**
 * 2x1 home screen widget styled in NetMode's sky-blue palette.
 * Shows the current mode and connection state, and toggles the VPN on tap.
 */
class NetModeWidgetProvider : AppWidgetProvider() {

    override fun onUpdate(
        context: Context,
        appWidgetManager: AppWidgetManager,
        appWidgetIds: IntArray
    ) {
        for (appWidgetId in appWidgetIds) {
            updateWidget(context, appWidgetManager, appWidgetId)
        }
    }

    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == ACTION_WIDGET_TOGGLE) {
            toggleFromWidget(context)
            return
        }
        super.onReceive(context, intent)
    }

    private fun toggleFromWidget(context: Context) {
        val phase = NetModeState.snapshot.phase
        if (phase == NetModeState.Phase.CONNECTED || phase == NetModeState.Phase.CONNECTING) {
            try {
                context.startService(
                    Intent(context, NetModeVpnService::class.java).setAction(NetModeVpnService.ACTION_STOP)
                )
            } catch (_: Throwable) {
                // If the service is already gone there is nothing left to stop.
            }
            return
        }
        if (VpnService.prepare(context) == null) {
            val start = Intent(context, NetModeVpnService::class.java).setAction(NetModeVpnService.ACTION_START)
            try {
                ContextCompat.startForegroundService(context, start)
            } catch (_: Throwable) {
                // Fall back to the app if the OS declines a background start.
                openMainToConnect(context)
            }
        } else {
            openMainToConnect(context)
        }
    }

    private fun openMainToConnect(context: Context) {
        val open = Intent(context, MainActivity::class.java).apply {
            action = MainActivity.ACTION_CONNECT
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or
                Intent.FLAG_ACTIVITY_SINGLE_TOP or
                Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        context.startActivity(open)
    }

    companion object {
        const val ACTION_WIDGET_TOGGLE = "com.netmode.app.action.WIDGET_TOGGLE"

        /** Re-renders every placed widget after the connection state or mode changes. */
        fun refreshWidget(context: Context) {
            val app = context.applicationContext
            val manager = AppWidgetManager.getInstance(app) ?: return
            val ids = manager.getAppWidgetIds(ComponentName(app, NetModeWidgetProvider::class.java))
            if (ids == null || ids.isEmpty()) return
            for (id in ids) {
                updateWidget(app, manager, id)
            }
        }

        private fun updateWidget(context: Context, manager: AppWidgetManager, widgetId: Int) {
            val snapshot = NetModeState.snapshot
            val modeLabel = NetModeConfig.modeLabel(snapshot.mode)
            val connected = snapshot.phase == NetModeState.Phase.CONNECTED
            val connecting = snapshot.phase == NetModeState.Phase.CONNECTING
            val localized = AppLocale.wrap(context)

            val views = RemoteViews(context.packageName, R.layout.widget_netmode)
            views.setTextViewText(R.id.widgetTitle, localized.getString(R.string.widget_title_fmt, modeLabel))
            val status = when {
                connected -> localized.getString(R.string.widget_status_connected)
                connecting -> localized.getString(R.string.widget_status_connecting)
                else -> localized.getString(R.string.widget_status_tap_to_connect)
            }
            views.setTextViewText(R.id.widgetStatus, status)
            views.setImageViewResource(
                R.id.widgetDot,
                if (connected) R.drawable.bg_dot_mint else R.drawable.bg_dot_off
            )

            val toggleIntent = Intent(context, NetModeWidgetProvider::class.java)
                .setAction(ACTION_WIDGET_TOGGLE)
            val togglePending = PendingIntent.getBroadcast(
                context,
                widgetId,
                toggleIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            )
            views.setOnClickPendingIntent(R.id.widgetRoot, togglePending)
            manager.updateAppWidget(widgetId, views)
        }
    }
}
