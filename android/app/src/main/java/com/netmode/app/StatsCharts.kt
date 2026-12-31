package com.netmode.app

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.Path
import android.graphics.RectF
import android.graphics.Shader
import android.util.AttributeSet
import android.view.View
import androidx.core.content.ContextCompat
import kotlin.math.max

/**
 * Native, theme-aware mini charts for the Live Stats dialog. Drawn directly
 * with Canvas (no external chart library) using the NetMode mint/sky accent.
 * Nothing here stores or logs any data; the views only draw the arrays they
 * are handed from the in-memory Go stats snapshot.
 */

/** Sky/mint sparkline for the most recent DNS response times (ms). */
class SparklineView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null
) : View(context, attrs) {

    private val density = context.resources.displayMetrics.density
    private val accent = ContextCompat.getColor(context, R.color.mint)
    private val gridColor = ContextCompat.getColor(context, R.color.chip_border)
    private val linePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = 2.2f * density
        strokeCap = Paint.Cap.ROUND
        strokeJoin = Paint.Join.ROUND
        color = accent
    }
    private val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val gridPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = 1f * density
        color = gridColor
    }
    private val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
        color = accent
    }
    private var samples: List<Int> = emptyList()

    fun setSamples(values: List<Int>) {
        samples = values
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return
        val pad = 6f * density
        for (i in 0..2) {
            val y = pad + (h - 2 * pad) * i / 2f
            canvas.drawLine(pad, y, w - pad, y, gridPaint)
        }
        if (samples.size < 2) return
        val maxV = max(samples.maxOrNull() ?: 1, 1).toFloat()
        val n = samples.size
        val stepX = (w - 2 * pad) / (n - 1)
        val line = Path()
        val fill = Path()
        samples.forEachIndexed { i, v ->
            val x = pad + stepX * i
            val y = pad + (h - 2 * pad) * (1f - v.coerceAtLeast(0).toFloat() / maxV)
            if (i == 0) {
                line.moveTo(x, y)
                fill.moveTo(x, h - pad)
                fill.lineTo(x, y)
            } else {
                line.lineTo(x, y)
                fill.lineTo(x, y)
            }
        }
        fill.lineTo(pad + stepX * (n - 1), h - pad)
        fill.close()
        fillPaint.shader = LinearGradient(
            0f, pad, 0f, h - pad,
            Color.argb(110, Color.red(accent), Color.green(accent), Color.blue(accent)),
            Color.TRANSPARENT,
            Shader.TileMode.CLAMP
        )
        canvas.drawPath(fill, fillPaint)
        canvas.drawPath(line, linePaint)
        val lastX = pad + stepX * (n - 1)
        val lastY = pad + (h - 2 * pad) * (1f - samples.last().coerceAtLeast(0).toFloat() / maxV)
        canvas.drawCircle(lastX, lastY, 3.2f * density, dotPaint)
    }
}

/** Mint mini bar chart for blocked ads per interval (oldest to newest). */
class BarChartView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null
) : View(context, attrs) {

    private val density = context.resources.displayMetrics.density
    private val accent = ContextCompat.getColor(context, R.color.mint)
    private val idleColor = ContextCompat.getColor(context, R.color.chip_border)
    private val barPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val gridPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = 1f * density
        color = idleColor
    }
    private var bars: List<Int> = emptyList()

    fun setBars(values: List<Int>) {
        bars = values
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return
        val pad = 6f * density
        val baseline = h - pad
        canvas.drawLine(pad, baseline, w - pad, baseline, gridPaint)
        val n = bars.size
        if (n == 0) return
        val gap = 3f * density
        val barW = ((w - 2 * pad) - gap * (n - 1)) / n
        if (barW <= 0f) return
        val maxV = max(bars.maxOrNull() ?: 0, 1).toFloat()
        val radius = barW / 2f
        for (i in 0 until n) {
            val v = bars[i]
            val x = pad + i * (barW + gap)
            if (v <= 0) {
                // Empty interval: a small tick marks the slot.
                barPaint.color = idleColor
                canvas.drawRoundRect(RectF(x, baseline - 1.5f * density, x + barW, baseline), 1f * density, 1f * density, barPaint)
                continue
            }
            val barH = max((h - 2 * pad) * v / maxV, 3f * density)
            barPaint.color = if (i == n - 1) accent else Color.argb(150, Color.red(accent), Color.green(accent), Color.blue(accent))
            canvas.drawRoundRect(RectF(x, baseline - barH, x + barW, baseline), radius, radius, barPaint)
        }
    }
}
