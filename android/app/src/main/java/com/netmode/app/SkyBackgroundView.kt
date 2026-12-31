package com.netmode.app

import android.content.Context
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.RadialGradient
import android.graphics.Shader
import android.util.AttributeSet
import android.view.View
import androidx.core.content.ContextCompat

/**
 * Paints the NetMode background: a vertical gradient with two soft radial
 * washes. Colors come from the active theme resources, so Light shows the
 * signature sky blue and Dark shows the sky-night navy-slate palette.
 */
class SkyBackgroundView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null
) : View(context, attrs) {

    private val basePaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val washPaint = Paint(Paint.ANTI_ALIAS_FLAG)

    private var baseShader: LinearGradient? = null
    private var whiteWash: RadialGradient? = null
    private var mintWash: RadialGradient? = null

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        buildShaders(w, h)
    }

    private fun buildShaders(w: Int, h: Int) {
        if (w <= 0 || h <= 0) return
        val top = ContextCompat.getColor(context, R.color.sky_top)
        val mid = ContextCompat.getColor(context, R.color.sky_mid)
        val bottom = ContextCompat.getColor(context, R.color.sky_bottom)
        baseShader = LinearGradient(
            0f, 0f, 0f, h.toFloat(),
            intArrayOf(top, mid, bottom),
            floatArrayOf(0f, 0.45f, 1f),
            Shader.TileMode.CLAMP
        )
        // Soft wash in the top-left corner.
        whiteWash = RadialGradient(
            w * 0.08f, h * 0.05f, w * 0.90f,
            intArrayOf(
                ContextCompat.getColor(context, R.color.sky_wash),
                ContextCompat.getColor(context, R.color.sky_wash_end)
            ),
            null,
            Shader.TileMode.CLAMP
        )
        // Subtle mint wash near the top-right.
        mintWash = RadialGradient(
            w * 0.95f, h * 0.02f, w * 0.55f,
            intArrayOf(
                ContextCompat.getColor(context, R.color.sky_glow),
                ContextCompat.getColor(context, R.color.sky_glow_end)
            ),
            null,
            Shader.TileMode.CLAMP
        )
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return
        if (baseShader == null) buildShaders(width, height)

        basePaint.shader = baseShader
        canvas.drawRect(0f, 0f, w, h, basePaint)

        washPaint.shader = whiteWash
        canvas.drawRect(0f, 0f, w, h, washPaint)

        washPaint.shader = mintWash
        canvas.drawRect(0f, 0f, w, h, washPaint)
    }
}
