package com.netmode.app

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.widget.RemoteViews

/**
 * 2x1 home screen widget styled in NetMode's sky-blue palette.
 * Shows the current mode and connection state, and toggles the VPN on tap.
 *
 * v0.5.8: this provider stays exported because the launcher/system must be
 * able to send APPWIDGET_UPDATE, but it no longer accepts WIDGET_TOGGLE.
 * Taps are delivered as an explicit, immutable PendingIntent to the
 * non-exported [NetModeWidgetToggleReceiver], so other apps cannot toggle
 * the VPN.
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

            // Explicit, immutable PendingIntent to the non-exported toggle
            // receiver: only this app's widget can trigger the toggle.
            val toggleIntent = Intent(context, NetModeWidgetToggleReceiver::class.java)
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
