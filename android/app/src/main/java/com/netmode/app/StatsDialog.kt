package com.netmode.app

import android.app.Dialog
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.widget.TextView
import com.netmode.core.mobile.Mobile
import org.json.JSONObject

/**
 * In-memory snapshot of the Go core's live statistics
 * (Mobile.getStatsJSON()). Nothing here is persisted or uploaded: it mirrors
 * the core's ring buffers that live only in RAM and are dropped on disconnect.
 */
data class LiveStatsSnapshot(
    val running: Boolean,
    val totalQueries: Long,
    val blockedAds: Long,
    val allowedByException: Long,
    val rttSamplesMs: List<Int>,
    val blockedSamples: List<Int>,
    val bucketMs: Long
) {
    companion object {
        fun parse(raw: String): LiveStatsSnapshot? = try {
            val root = JSONObject(raw)
            val rtt = root.optJSONArray("rtt_samples_ms")
            val bars = root.optJSONArray("blocked_samples")
            val rttList = ArrayList<Int>()
            if (rtt != null) for (i in 0 until rtt.length()) rttList.add(rtt.optInt(i, 0))
            val barList = ArrayList<Int>()
            if (bars != null) for (i in 0 until bars.length()) barList.add(bars.optInt(i, 0))
            LiveStatsSnapshot(
                running = root.optBoolean("running", false),
                totalQueries = root.optLong("total_queries", 0L),
                blockedAds = root.optLong("blocked_ads", 0L),
                allowedByException = root.optLong("allowed_by_exception", 0L),
                rttSamplesMs = rttList,
                blockedSamples = barList,
                bucketMs = root.optLong("bucket_ms", 5000L)
            )
        } catch (_: Throwable) {
            null
        }

        fun read(): LiveStatsSnapshot? = try {
            parse(Mobile.getStatsJSON())
        } catch (_: Throwable) {
            null
        }
    }
}

/**
 * "Live stats" dialog: three KPI counters, a DNS response-time sparkline and
 * a blocked-ads bar chart, refreshed once a second while open. Light/dark
 * aware through the app's day/night color resources.
 */
class StatsDialog(private val activity: MainActivity) {

    private val dialog = Dialog(activity)
    private val main = Handler(Looper.getMainLooper())

    private lateinit var tvSubtitle: TextView
    private lateinit var tvTotal: TextView
    private lateinit var tvBlocked: TextView
    private lateinit var tvAllowed: TextView
    private lateinit var tvRttLatest: TextView
    private lateinit var tvBlockedLatest: TextView
    private lateinit var sparkline: SparklineView
    private lateinit var bars: BarChartView

    private var showing = false
    private val tick = object : Runnable {
        override fun run() {
            if (!showing) return
            refresh()
            main.postDelayed(this, REFRESH_MS)
        }
    }

    fun show() {
        val root = LayoutInflater.from(activity).inflate(R.layout.dialog_stats, null)
        tvSubtitle = root.findViewById(R.id.tvStatsSubtitle)
        tvTotal = root.findViewById(R.id.tvStatTotal)
        tvBlocked = root.findViewById(R.id.tvStatBlocked)
        tvAllowed = root.findViewById(R.id.tvStatAllowed)
        tvRttLatest = root.findViewById(R.id.tvRttLatest)
        tvBlockedLatest = root.findViewById(R.id.tvBlockedLatest)
        sparkline = root.findViewById(R.id.sparklineRtt)
        bars = root.findViewById(R.id.barsBlocked)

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
        root.findViewById<View>(R.id.btnStatsClose).setOnClickListener { dialog.dismiss() }

        showing = true
        refresh()
        main.postDelayed(tick, REFRESH_MS)
    }

    private fun refresh() {
        val snapshot = LiveStatsSnapshot.read()
        val running = snapshot?.running == true
        tvSubtitle.text = activity.getString(
            if (running) R.string.stats_dialog_subtitle else R.string.stats_offline
        )
        tvTotal.text = (snapshot?.totalQueries ?: 0L).toString()
        tvBlocked.text = (snapshot?.blockedAds ?: 0L).toString()
        tvAllowed.text = (snapshot?.allowedByException ?: 0L).toString()

        val rtt = snapshot?.rttSamplesMs.orEmpty()
        sparkline.setSamples(rtt)
        tvRttLatest.text = if (rtt.isNotEmpty()) {
            activity.getString(R.string.stats_rtt_latest_fmt, rtt.last())
        } else {
            activity.getString(R.string.stats_rtt_none)
        }

        val blockedBars = snapshot?.blockedSamples.orEmpty()
        bars.setBars(blockedBars)
        val latestBlocked = blockedBars.lastOrNull() ?: 0
        tvBlockedLatest.text = if (latestBlocked > 0) {
            activity.getString(R.string.stats_blocked_latest_fmt, latestBlocked)
        } else {
            activity.getString(R.string.stats_blocked_none)
        }
    }

    companion object {
        private const val REFRESH_MS = 1000L
    }
}
