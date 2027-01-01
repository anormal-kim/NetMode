package com.netmode.app

import android.app.Activity
import android.app.Dialog
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.ColorDrawable
import android.graphics.drawable.GradientDrawable
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.core.content.ContextCompat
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
data class ProtectionReport(
    val items: List<ProtectionItem>,
    val connected: Boolean = true
) {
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
 *     While disconnected the tunnel is not routing traffic, so this fails.
 *  3. Ad & tracker blocking: only active while the tunnel is running. While
 *     disconnected it fails; when connected the toggle must be on and the
 *     embedded blocklist must cover a known ad domain. Purely local — no
 *     network traffic.
 *  4. Leak & tunnel scope: full-device tunnel 25, proxy fallback 15,
 *     disconnected 0. Never inflated.
 *
 * When disconnected every check fails and the score is 0/100, so an inactive
 * VPN is never reported as half protected.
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

        // 2. SNI protection (Split / ECH) + random split state. The mode only
        // protects traffic while the tunnel is actually connected.
        val sniTitle = activity.getString(R.string.protect_item_sni)
        val sniItem = if (!connected) {
            ProtectionItem(
                sniTitle,
                activity.getString(R.string.protect_sni_disconnected),
                ProtectionItem.Status.FAIL,
                0
            )
        } else when (mode) {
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

        // 3. Ad & tracker blocking: active only while connected; then the
        // toggle must be on and the embedded blocklist must hit the probe ad
        // domain. Local only, zero network traffic.
        val adTitle = activity.getString(R.string.protect_item_adblock)
        val adItem = if (!connected) {
            ProtectionItem(
                adTitle,
                activity.getString(R.string.protect_adblock_disconnected),
                ProtectionItem.Status.FAIL,
                0
            )
        } else {
            val ad = parseJson(safe { Mobile.probeAdBlock(AD_PROBE_DOMAIN) })
            val running = ad.optBoolean("running", false)
            val enabled = if (running) ad.optBoolean("enabled", config.adBlockEnabled) else config.adBlockEnabled
            val matched = ad.optBoolean("match", false)
            when {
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

        return ProtectionReport(listOf(dnsItem, sniItem, adItem, scopeItem), connected)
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
 *
 * Built as a custom dialog card on @drawable/bg_dialog with the app's day/night
 * color resources, so dark mode never shows a bright white AlertDialog.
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
    private lateinit var disconnectedView: TextView
    private lateinit var itemsView: LinearLayout
    private lateinit var dialog: Dialog
    private var generation = 0

    fun show() {
        val root = FrameLayout(activity).apply {
            setPadding(dp(20), dp(20), dp(20), dp(20))
        }
        val card = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundResource(R.drawable.bg_dialog)
            setPadding(dp(18), dp(18), dp(18), dp(14))
        }
        root.addView(
            card,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        )

        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.protect_check_title)
            setTextColor(color(R.color.navy_ink))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 19f)
            setTypeface(typeface, Typeface.BOLD)
        })

        scoreView = TextView(activity).apply {
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 32f)
            setTypeface(typeface, Typeface.BOLD)
            setTextColor(color(R.color.navy_ink))
            setPadding(0, dp(8), 0, 0)
            text = activity.getString(R.string.protect_checking)
        }
        card.addView(scoreView)

        disconnectedView = TextView(activity).apply {
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
            setTypeface(typeface, Typeface.BOLD)
            setTextColor(color(R.color.protect_fail))
            setPadding(0, dp(2), 0, 0)
            visibility = View.GONE
        }
        card.addView(disconnectedView)

        card.addView(TextView(activity).apply {
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            setTextColor(color(R.color.muted))
            text = activity.getString(R.string.protect_note_adblock)
            setPadding(0, dp(6), 0, dp(12))
        })

        itemsView = LinearLayout(activity).apply { orientation = LinearLayout.VERTICAL }
        val scroll = ScrollView(activity).apply {
            overScrollMode = View.OVER_SCROLL_NEVER
            addView(itemsView)
        }
        card.addView(
            scroll,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        )

        val buttons = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(8), 0, 0)
        }
        val recheck = actionButton(activity.getString(R.string.protect_action_recheck), primary = false)
        recheck.setOnClickListener { runCheck() }
        val close = actionButton(activity.getString(R.string.protect_action_close), primary = true)
        close.setOnClickListener { dialog.dismiss() }
        buttons.addView(
            recheck,
            LinearLayout.LayoutParams(0, dp(46), 1f).apply { marginEnd = dp(5) }
        )
        buttons.addView(
            close,
            LinearLayout.LayoutParams(0, dp(46), 1f).apply { marginStart = dp(5) }
        )
        card.addView(buttons)

        dialog = Dialog(activity)
        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCanceledOnTouchOutside(true)
        dialog.setOnDismissListener { stopWorker() }
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            setGravity(Gravity.CENTER)
        }
        runCheck()
    }

    private fun actionButton(text: String, primary: Boolean): TextView = TextView(activity).apply {
        this.text = text
        gravity = Gravity.CENTER
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
        setTypeface(typeface, Typeface.BOLD)
        setTextColor(color(if (primary) R.color.cta_text else R.color.navy_ink))
        setBackgroundResource(if (primary) R.drawable.bg_navy_button else R.drawable.bg_secondary_button)
        isClickable = true
        isFocusable = true
        setPadding(dp(10), dp(10), dp(10), dp(10))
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
        scoreView.setTextColor(color(R.color.navy_ink))
        disconnectedView.visibility = View.GONE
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
            color(
                when {
                    report.score >= 90 -> R.color.protect_pass
                    report.score >= 50 -> R.color.protect_warn
                    else -> R.color.protect_fail
                }
            )
        )
        if (report.connected) {
            disconnectedView.visibility = View.GONE
        } else {
            disconnectedView.text = activity.getString(R.string.protect_disconnected_hint)
            disconnectedView.visibility = View.VISIBLE
        }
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
                setColor(color(R.color.card_bg))
                setStroke(dp(1), color(R.color.chip_border))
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
            setTextColor(color(R.color.navy_ink))
            text = "${item.title}  ·  ${item.points}/${item.maxPoints}"
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }
        val badge = TextView(activity).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            setTypeface(typeface, Typeface.BOLD)
            setTextColor(color(badgeColor))
            text = badgeText
            setPadding(dp(8), dp(2), 0, dp(2))
        }
        row.addView(title)
        row.addView(badge)
        container.addView(row)
        val detail = TextView(activity).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
            setTextColor(color(R.color.muted))
            text = item.detail
            setPadding(0, dp(3), 0, 0)
        }
        container.addView(detail)
        return container
    }

    private fun color(id: Int): Int = ContextCompat.getColor(activity, id)

    private fun dp(value: Int): Int =
        (value * activity.resources.displayMetrics.density).toInt()
}
