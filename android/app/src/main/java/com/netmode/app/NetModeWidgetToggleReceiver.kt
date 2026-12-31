package com.netmode.app

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.VpnService
import androidx.core.content.ContextCompat

/**
 * Handles the home screen widget tap (WIDGET_TOGGLE).
 *
 * v0.5.8 security fix: this receiver is declared with
 * `android:exported="false"` in AndroidManifest.xml and is only reached
 * through the widget's explicit, immutable PendingIntent created by
 * [NetModeWidgetProvider]. External apps can no longer deliver a
 * WIDGET_TOGGLE broadcast to NetMode and flip the VPN on or off.
 *
 * The standard [NetModeWidgetProvider] must stay exported because the
 * launcher/system sends `android.appwidget.action.APPWIDGET_UPDATE` to it,
 * but its intent filter no longer accepts WIDGET_TOGGLE.
 */
class NetModeWidgetToggleReceiver : BroadcastReceiver() {

    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != NetModeWidgetProvider.ACTION_WIDGET_TOGGLE) return
        toggleFromWidget(context)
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
}
