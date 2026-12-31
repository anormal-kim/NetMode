package com.netmode.app

import android.app.Dialog
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.os.Handler
import android.os.Looper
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
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * "Recent blocks" dialog (v0.5.6): the in-memory ring buffer of the last 100
 * blocked queries from Mobile.getBlockedLogJSON(). Each row shows the domain,
 * the matched category and — for deep CNAME cloaking blocks — the CNAME target
 * that matched. Tapping "Allow" adds the domain to Allowed sites and applies
 * it to the live connection right away (no reconnect). Nothing here is
 * written to disk.
 */
class BlockedLogDialog(
    private val activity: MainActivity,
    private val config: NetModeConfig,
    private val onChanged: () -> Unit
) {

    data class Entry(
        val timeMs: Long,
        val domain: String,
        val category: String,
        val source: String,
        val cname: String
    )

    private val dialog = Dialog(activity)
    private val main = Handler(Looper.getMainLooper())
    private val density = activity.resources.displayMetrics.density
    private var showing = false

    private lateinit var tvSubtitle: TextView
    private lateinit var tvCount: TextView
    private lateinit var listContainer: LinearLayout

    private val tick = object : Runnable {
        override fun run() {
            if (!showing) return
            refresh()
            main.postDelayed(this, REFRESH_MS)
        }
    }

    fun show() {
        val root = FrameLayout(activity).apply {
            setPadding((20 * density).toInt(), (20 * density).toInt(), (20 * density).toInt(), (20 * density).toInt())
        }
        val card = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundResource(R.drawable.bg_dialog)
            val p = (18 * density).toInt()
            setPadding(p, p, p, (16 * density).toInt())
        }
        root.addView(card, FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ))

        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.blocked_log_dialog_title)
            setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
            textSize = 19f
            setTypeface(typeface, android.graphics.Typeface.BOLD)
        })
        tvSubtitle = TextView(activity).apply {
            text = activity.getString(R.string.blocked_log_dialog_subtitle)
            setTextColor(ContextCompat.getColor(activity, R.color.muted))
            textSize = 13f
            setPadding(0, (4 * density).toInt(), 0, 0)
        }
        card.addView(tvSubtitle)
        tvCount = TextView(activity).apply {
            setTextColor(ContextCompat.getColor(activity, R.color.muted))
            textSize = 12.5f
            setPadding(0, (8 * density).toInt(), 0, 0)
        }
        card.addView(tvCount)

        val scroll = ScrollView(activity)
        listContainer = LinearLayout(activity).apply { orientation = LinearLayout.VERTICAL }
        scroll.addView(listContainer)
        card.addView(scroll, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            (330 * density).toInt()
        ).apply { topMargin = (8 * density).toInt() })

        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.blocked_log_note)
            setTextColor(ContextCompat.getColor(activity, R.color.note_ink))
            textSize = 12.5f
            setBackgroundResource(R.drawable.bg_note_mint)
            val ph = (12 * density).toInt()
            val pv = (10 * density).toInt()
            setPadding(ph, pv, ph, pv)
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = (10 * density).toInt() })

        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.allowlist_done)
            gravity = Gravity.CENTER
            setTextColor(ContextCompat.getColor(activity, R.color.cta_text))
            textSize = 15f
            setTypeface(typeface, android.graphics.Typeface.BOLD)
            setBackgroundResource(R.drawable.bg_navy_button)
            isClickable = true
            isFocusable = true
            minHeight = (48 * density).toInt()
            setOnClickListener { dialog.dismiss() }
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            (48 * density).toInt()
        ).apply { topMargin = (12 * density).toInt() })

        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCanceledOnTouchOutside(true)
        dialog.setOnDismissListener {
            showing = false
            main.removeCallbacks(tick)
        }
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            setGravity(Gravity.CENTER)
        }

        showing = true
        refresh()
        main.postDelayed(tick, REFRESH_MS)
    }

    private fun readEntries(): Pair<Boolean, List<Entry>> {
        return try {
            val root = JSONObject(Mobile.getBlockedLogJSON())
            val running = root.optBoolean("running", false)
            val arr = root.optJSONArray("entries")
            val list = ArrayList<Entry>()
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val o = arr.optJSONObject(i) ?: continue
                    list.add(
                        Entry(
                            timeMs = o.optLong("time_ms", 0L),
                            domain = o.optString("domain", ""),
                            category = o.optString("category", ""),
                            source = o.optString("source", ""),
                            cname = o.optString("cname_target", "")
                        )
                    )
                }
            }
            running to list
        } catch (_: Throwable) {
            false to emptyList()
        }
    }

    private fun refresh() {
        val (running, entries) = readEntries()
        tvSubtitle.text = activity.getString(
            if (running) R.string.blocked_log_dialog_subtitle else R.string.blocked_log_offline
        )
        tvCount.text = activity.getString(R.string.blocked_log_count_fmt, entries.size)
        listContainer.removeAllViews()

        if (entries.isEmpty()) {
            listContainer.addView(TextView(activity).apply {
                text = activity.getString(R.string.blocked_log_empty)
                setTextColor(ContextCompat.getColor(activity, R.color.muted))
                textSize = 14f
                gravity = Gravity.CENTER
                val pad = (26 * density).toInt()
                setPadding(0, pad, 0, pad)
            })
            return
        }

        val timeFormat = SimpleDateFormat("HH:mm:ss", Locale.getDefault())
        val gap = (8 * density).toInt()
        for (e in entries) {
            listContainer.addView(buildRow(e, timeFormat), LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = gap })
        }
    }

    private fun buildRow(e: Entry, timeFormat: SimpleDateFormat): View {
        val row = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setBackgroundResource(R.drawable.bg_secondary_button)
            val ph = (12 * density).toInt()
            setPadding(ph, (8 * density).toInt(), (8 * density).toInt(), (8 * density).toInt())
        }
        val texts = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }
        texts.addView(TextView(activity).apply {
            text = e.domain
            setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
            textSize = 14.5f
            setTypeface(typeface, android.graphics.Typeface.BOLD)
            maxLines = 1
        })
        val catLabel = when (e.category) {
            "ads" -> activity.getString(R.string.block_cat_ads)
            "tracking" -> activity.getString(R.string.block_cat_tracking)
            "malware" -> activity.getString(R.string.block_cat_malware)
            "custom" -> activity.getString(R.string.block_cat_custom)
            else -> e.category
        }
        val timeText = if (e.timeMs > 0) timeFormat.format(Date(e.timeMs)) else ""
        var detail = if (e.source == "cname" && e.cname.isNotEmpty()) {
            activity.getString(R.string.blocked_log_cname_fmt, catLabel, e.cname)
        } else {
            catLabel
        }
        if (timeText.isNotEmpty()) detail += " · $timeText"
        texts.addView(TextView(activity).apply {
            text = detail
            setTextColor(ContextCompat.getColor(activity, R.color.muted))
            textSize = 12f
            maxLines = 2
        })
        row.addView(texts)

        val alreadyAllowed = config.adBlockAllowlist.any { config.coversAllowDomain(it, e.domain) }
        val allow = TextView(activity).apply {
            text = activity.getString(if (alreadyAllowed) R.string.blocked_log_allowed else R.string.blocked_log_allow)
            gravity = Gravity.CENTER
            textSize = 13f
            setTypeface(typeface, android.graphics.Typeface.BOLD)
            setTextColor(ContextCompat.getColor(activity, if (alreadyAllowed) R.color.muted else R.color.cta_text))
            setBackgroundResource(if (alreadyAllowed) R.drawable.bg_secondary_button else R.drawable.bg_navy_button)
            minWidth = (64 * density).toInt()
            minHeight = (38 * density).toInt()
            val ph = (12 * density).toInt()
            setPadding(ph, 0, ph, 0)
            isClickable = !alreadyAllowed
            isFocusable = !alreadyAllowed
            if (!alreadyAllowed) {
                setOnClickListener { allowDomain(e.domain) }
            }
        }
        row.addView(allow, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            (38 * density).toInt()
        ).apply { marginStart = (8 * density).toInt() })
        return row
    }

    /** One-tap allow: adds the domain to Allowed sites and applies it live. */
    private fun allowDomain(domain: String) {
        if (!config.addAdBlockAllow(domain)) {
            refresh()
            return
        }
        try {
            Mobile.setAdBlockAllowlist(config.adBlockAllowlist.joinToString(","))
        } catch (_: Throwable) {
            // Still saved; the list is pushed again on the next connect.
        }
        onChanged()
        refresh()
    }

    companion object {
        private const val REFRESH_MS = 1500L
    }
}
