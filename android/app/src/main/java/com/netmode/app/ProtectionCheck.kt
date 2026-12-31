package com.netmode.app

import android.app.Activity
import android.content.DialogInterface
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.appcompat.app.AlertDialog
import com.netmode.core.mobile.Mobile
import org.json.JSONObject
import java.util.concurrent.Executors

/** One scored line of the one-tap protection self-check (25 points each). */
data class ProtectionItem(
    val title: String,
    val detail: String,
    val status: Status,
    val points: Int,
    val maxPoints: Int = POINTS_PER_CHECK
) {
    enum class Status { PASS, WARN, FAIL }

    companion object {
        const val POINTS_PER_CHECK = 25
    }
}

/** Result of one protection self-check run. */
data class ProtectionReport(val items: List<ProtectionItem>) {
    val score: Int get() = items.sumOf { it.points }
    val maxScore: Int get() = items.sumOf { it.maxPoints }
}

/**
 * One-tap protection self-check: four honest, live checks worth 25 points each.
 *
 *  1. Encrypted DNS (DoH): a live DoH lookup through the running engine, with
 *     the active winner and its round-trip time.
 *  2. SNI protection: the active mode is SNI Split or ECH (DoH mode encrypts
 *     DNS only, so it gets no points here), including the random split state.
 *  3. Ad & tracker blocking: the toggle is on and the embedded blocklist
 *     covers a known ad domain. Purely local — no network traffic.
 *  4. Leak & tunnel scope: full-device tunnel 25, proxy fallback 15,
 *     disconnected 0. Never inflated.
 */
object ProtectionCheck {
    const val AD_PROBE_DOMAIN = "doubleclick.net"

    fun run(activity: Activity, config: NetModeConfig): ProtectionReport {
        val snapshot = NetModeState.snapshot
        val connected = snapshot.phase == NetModeState.Phase.CONNECTED
        val mode = NetModeConfig.normalizeMode(config.mode)

        // 1. Encrypted DNS (DoH): one live lookup through the active engine.
        val dnsTitle = activity.getString(R.string.protect_item_dns)
        val dnsItem = if (!connected) {
            ProtectionItem(dnsTitle, activity.getString(R.string.protect_not_connected), ProtectionItem.Status.FAIL, 0)
        } else {
            val probe = parseJson(safe { Mobile.probeDNS() })
            val ok = probe.optBoolean("ok", false)
            if (ok) {
                val name = probe.optString("name", "").ifBlank { "Auto" }
                val rtt = probe.optLong("rtt_ms", -1L)
                val detail = if (rtt >= 0) {
                    activity.getString(R.string.protect_dns_ok_fmt, name, rtt)
                } else {
                    activity.getString(R.string.protect_dns_ok_nofmt, name)
                }
                ProtectionItem(dnsTitle, detail, ProtectionItem.Status.PASS, ProtectionItem.POINTS_PER_CHECK)
            } else {
                ProtectionItem(dnsTitle, activity.getString(R.string.protect_dns_failed), ProtectionItem.Status.FAIL, 0)
            }
        }

        // 2. SNI protection (Split / ECH) + random split state.
        val sniTitle = activity.getString(R.string.protect_item_sni)
        val sniItem = when (mode) {
            NetModeConfig.MODE_SPLIT -> {
                val random = activity.getString(if (config.randomSplitPattern) R.string.protect_on else R.string.protect_off)
                ProtectionItem(
                    sniTitle,
                    activity.getString(R.string.protect_sni_split_fmt, random),
                    ProtectionItem.Status.PASS,
                    ProtectionItem.POINTS_PER_CHECK
                )
            }
            NetModeConfig.MODE_ECH -> ProtectionItem(
                sniTitle,
                activity.getString(R.string.protect_sni_ech),
                ProtectionItem.Status.PASS,
                ProtectionItem.POINTS_PER_CHECK
            )
            else -> ProtectionItem(
                sniTitle,
                activity.getString(R.string.protect_sni_doh_only),
                ProtectionItem.Status.WARN,
                0
            )
        }

        // 3. Ad & tracker blocking: toggle on + embedded blocklist hits the
        // probe ad domain. Local only, zero network traffic.
        val adTitle = activity.getString(R.string.protect_item_adblock)
        val ad = parseJson(safe { Mobile.probeAdBlock(AD_PROBE_DOMAIN) })
        val running = ad.optBoolean("running", false)
        val enabled = if (running) ad.optBoolean("enabled", config.adBlockEnabled) else config.adBlockEnabled
        val matched = ad.optBoolean("match", false)
        val adItem = when {
            !enabled -> ProtectionItem(adTitle, activity.getString(R.string.protect_adblock_off), ProtectionItem.Status.FAIL, 0)
            matched -> ProtectionItem(
                adTitle,
                activity.getString(R.string.protect_adblock_ok_fmt, AD_PROBE_DOMAIN),
                ProtectionItem.Status.PASS,
                ProtectionItem.POINTS_PER_CHECK
            )
            else -> ProtectionItem(
                adTitle,
                activity.getString(R.string.protect_adblock_nomatch_fmt, AD_PROBE_DOMAIN),
                ProtectionItem.Status.WARN,
                0
            )
        }

        // 4. Leak & tunnel scope: honest points by actual protection scope.
        val scopeTitle = activity.getString(R.string.protect_item_scope)
        val scopeItem = when {
            connected && snapshot.fullTunnel -> ProtectionItem(
                scopeTitle,
                activity.getString(R.string.protect_scope_tunnel),
                ProtectionItem.Status.PASS,
                ProtectionItem.POINTS_PER_CHECK
            )
            connected -> ProtectionItem(
                scopeTitle,
                activity.getString(R.string.protect_scope_proxy),
                ProtectionItem.Status.WARN,
                15
            )
            else -> ProtectionItem(
                scopeTitle,
                activity.getString(R.string.protect_scope_disconnected),
                ProtectionItem.Status.FAIL,
                0
            )
        }

        return ProtectionReport(listOf(dnsItem, sniItem, adItem, scopeItem))
    }

    private inline fun safe(block: () -> String): String = try {
        block()
    } catch (_: Throwable) {
        "{}"
    }

    private fun parseJson(raw: String): JSONObject = try {
        if (raw.isBlank() || raw == "{}") JSONObject() else JSONObject(raw)
    } catch (_: Throwable) {
        JSONObject()
    }
}

/**
 * Result dialog for the protection self-check: score out of 100, pass / warn /
 * fail badges per item, an honest one-line ad-block note, Close and Re-check.
 */
class ProtectionCheckDialog(
    private val activity: Activity,
    private val config: NetModeConfig
) {
    private val main = Handler(Looper.getMainLooper())
    private val worker = Executors.newSingleThreadExecutor { runnable ->
        Thread(runnable, "netmode-protect-check").apply { isDaemon = true }
    }
    private lateinit var scoreView: TextView
    private lateinit var itemsView: LinearLayout
    private lateinit var dialog: AlertDialog
    private var generation = 0

    fun show() {
        val root = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(10), dp(20), dp(6))
        }
        scoreView = TextView(activity).apply {
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 32f)
            setTypeface(typeface, Typeface.BOLD)
            setTextColor(activity.getColor(R.color.navy_ink))
            text = activity.getString(R.string.protect_checking)
        }
        root.addView(scoreView)
        val note = TextView(activity).apply {
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            setTextColor(activity.getColor(R.color.muted))
            text = activity.getString(R.string.protect_note_adblock)
            setPadding(0, dp(6), 0, dp(12))
        }
        root.addView(note)
        itemsView = LinearLayout(activity).apply { orientation = LinearLayout.VERTICAL }
        root.addView(itemsView)

        val scroll = ScrollView(activity).apply { addView(root) }

        dialog = AlertDialog.Builder(activity)
            .setTitle(R.string.protect_check_title)
            .setView(scroll)
            .setPositiveButton(R.string.protect_action_close, null)
            .setNeutralButton(R.string.protect_action_recheck, null)
            .create()
        dialog.setOnShowListener {
            dialog.getButton(DialogInterface.BUTTON_NEUTRAL).setOnClickListener { runCheck() }
        }
        dialog.setOnDismissListener { stopWorker() }
        dialog.show()
        runCheck()
    }

    private fun stopWorker() {
        try {
            worker.shutdownNow()
        } catch (_: Throwable) {
        }
    }

    private fun runCheck() {
        val gen = ++generation
        scoreView.text = activity.getString(R.string.protect_checking)
        scoreView.setTextColor(activity.getColor(R.color.navy_ink))
        itemsView.removeAllViews()
        worker.execute {
            val report = try {
                ProtectionCheck.run(activity, config)
            } catch (_: Throwable) {
                null
            }
            main.post {
                if (gen != generation || !dialog.isShowing || report == null) return@post
                render(report)
            }
        }
    }

    private fun render(report: ProtectionReport) {
        scoreView.text = activity.getString(R.string.protect_score_fmt, report.score, report.maxScore)
        scoreView.setTextColor(
            activity.getColor(
                when {
                    report.score >= 90 -> R.color.protect_pass
                    report.score >= 50 -> R.color.protect_warn
                    else -> R.color.protect_fail
                }
            )
        )
        itemsView.removeAllViews()
        for (item in report.items) {
            itemsView.addView(buildItemView(item))
        }
    }

    private fun buildItemView(item: ProtectionItem): LinearLayout {
        val (badgeText, badgeColor) = when (item.status) {
            ProtectionItem.Status.PASS -> activity.getString(R.string.protect_status_pass) to R.color.protect_pass
            ProtectionItem.Status.WARN -> activity.getString(R.string.protect_status_warn) to R.color.protect_warn
            ProtectionItem.Status.FAIL -> activity.getString(R.string.protect_status_fail) to R.color.protect_fail
        }
        val container = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(12), dp(10), dp(12), dp(10))
            background = GradientDrawable().apply {
                cornerRadius = dp(14).toFloat()
                setColor(activity.getColor(R.color.chip_idle))
            }
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(8) }
        }
        val row = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        val title = TextView(activity).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
            setTypeface(typeface, Typeface.BOLD)
            setTextColor(activity.getColor(R.color.navy_ink))
            text = "${item.title}  ·  ${item.points}/${item.maxPoints}"
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }
        val badge = TextView(activity).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            setTypeface(typeface, Typeface.BOLD)
            setTextColor(activity.getColor(badgeColor))
            text = badgeText
            setPadding(dp(8), dp(2), 0, dp(2))
        }
        row.addView(title)
        row.addView(badge)
        container.addView(row)
        val detail = TextView(activity).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
            setTextColor(activity.getColor(R.color.muted))
            text = item.detail
            setPadding(0, dp(3), 0, 0)
        }
        container.addView(detail)
        return container
    }

    private fun dp(value: Int): Int =
        (value * activity.resources.displayMetrics.density).toInt()
}
