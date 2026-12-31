package com.netmode.app

import android.app.Dialog
import android.content.ActivityNotFoundException
import android.content.Intent
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Typeface
import android.graphics.drawable.ColorDrawable
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.core.content.ContextCompat
import com.netmode.core.mobile.Mobile
import org.json.JSONObject

/**
 * "Email breach check" dialog (v0.5.7): looks up an email address with the
 * LeakCheck Public API (https://leakcheck.io). The Go core trims, lower-cases
 * and SHA-256 hashes the address on the device — only the hash is sent, and
 * the address and its hash are never saved or logged. The dialog always shows
 * the clickable "Powered by LeakCheck" attribution link required by the
 * LeakCheck Public API.
 */
class EmailBreachDialog(private val activity: MainActivity) {

    private val dialog = Dialog(activity)
    private val main = Handler(Looper.getMainLooper())
    private val density = activity.resources.displayMetrics.density
    private var checking = false

    private lateinit var etEmail: EditText
    private lateinit var btnCheck: TextView
    private lateinit var tvStatus: TextView
    private lateinit var resultScroll: ScrollView
    private lateinit var resultBox: LinearLayout

    private fun dp(value: Int): Int = (value * density).toInt()

    fun show() {
        val root = FrameLayout(activity).apply {
            setPadding(dp(20), dp(20), dp(20), dp(20))
        }
        val card = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundResource(R.drawable.bg_dialog)
            setPadding(dp(18), dp(18), dp(18), dp(16))
        }
        root.addView(
            card,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        )

        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_title)
            setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
            textSize = 19f
            setTypeface(typeface, Typeface.BOLD)
        })
        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_subtitle)
            setTextColor(ContextCompat.getColor(activity, R.color.muted))
            textSize = 13f
            setPadding(0, dp(4), 0, 0)
        })

        // Email input + Check button
        val inputRow = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(12), 0, 0)
        }
        etEmail = EditText(activity).apply {
            hint = activity.getString(R.string.email_breach_hint)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_EMAIL_ADDRESS
            imeOptions = EditorInfo.IME_ACTION_SEARCH
            isSingleLine = true
            setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
            setHintTextColor(ContextCompat.getColor(activity, R.color.input_hint))
            textSize = 14.5f
            setBackgroundResource(R.drawable.bg_edittext)
            setPadding(dp(12), dp(10), dp(12), dp(10))
            setOnEditorActionListener { _, actionId, _ ->
                if (actionId == EditorInfo.IME_ACTION_SEARCH) {
                    runCheck()
                    true
                } else {
                    false
                }
            }
        }
        inputRow.addView(
            etEmail,
            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        )
        btnCheck = TextView(activity).apply {
            text = activity.getString(R.string.email_breach_check)
            gravity = Gravity.CENTER
            setTextColor(ContextCompat.getColor(activity, R.color.cta_text))
            textSize = 14.5f
            setTypeface(typeface, Typeface.BOLD)
            setBackgroundResource(R.drawable.bg_navy_button)
            isClickable = true
            isFocusable = true
            minWidth = dp(76)
            minHeight = dp(44)
            setPadding(dp(14), dp(10), dp(14), dp(10))
            setOnClickListener { runCheck() }
        }
        inputRow.addView(
            btnCheck,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            ).apply { leftMargin = dp(8) }
        )
        card.addView(inputRow)

        // Privacy note (always visible, before any lookup)
        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_privacy)
            setTextColor(ContextCompat.getColor(activity, R.color.note_ink))
            textSize = 12.5f
            setBackgroundResource(R.drawable.bg_note_mint)
            setPadding(dp(12), dp(10), dp(12), dp(10))
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(10) })

        tvStatus = TextView(activity).apply {
            setTextColor(ContextCompat.getColor(activity, R.color.muted))
            textSize = 13f
            setPadding(0, dp(10), 0, 0)
            visibility = View.GONE
        }
        card.addView(tvStatus)

        // Scrollable result area (shown only after a lookup completes)
        resultScroll = ScrollView(activity).apply {
            visibility = View.GONE
        }
        resultBox = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
        }
        resultScroll.addView(resultBox)
        card.addView(
            resultScroll,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(250)
            ).apply { topMargin = dp(8) }
        )

        // Mandatory visible, clickable attribution link (LeakCheck Public API terms).
        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_powered_by)
            setTextColor(ContextCompat.getColor(activity, R.color.link))
            textSize = 13.5f
            setTypeface(typeface, Typeface.BOLD)
            paintFlags = paintFlags or Paint.UNDERLINE_TEXT_FLAG
            isClickable = true
            isFocusable = true
            gravity = Gravity.CENTER
            setPadding(0, dp(12), 0, dp(2))
            setOnClickListener { openAttribution() }
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ))

        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_close)
            gravity = Gravity.CENTER
            setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
            textSize = 15f
            setTypeface(typeface, Typeface.BOLD)
            setBackgroundResource(R.drawable.bg_secondary_button)
            isClickable = true
            isFocusable = true
            minHeight = dp(48)
            setOnClickListener { dialog.dismiss() }
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            dp(48)
        ).apply { topMargin = dp(8) })

        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCanceledOnTouchOutside(true)
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            setGravity(Gravity.CENTER)
        }
    }

    private fun openAttribution() {
        try {
            activity.startActivity(
                Intent(Intent.ACTION_VIEW, Uri.parse(ATTRIBUTION_URL))
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            )
        } catch (_: ActivityNotFoundException) {
            // No browser installed; the link stays visible regardless.
        }
    }

    private fun hideKeyboard() {
        try {
            val imm = activity.getSystemService(InputMethodManager::class.java)
            imm?.hideSoftInputFromWindow(etEmail.windowToken, 0)
            etEmail.clearFocus()
        } catch (_: Throwable) {
        }
    }

    private fun runCheck() {
        if (checking) return
        checking = true
        hideKeyboard()
        btnCheck.isEnabled = false
        btnCheck.alpha = 0.6f
        tvStatus.visibility = View.VISIBLE
        tvStatus.setTextColor(ContextCompat.getColor(activity, R.color.muted))
        tvStatus.text = activity.getString(R.string.email_breach_checking)
        resultScroll.visibility = View.GONE
        resultBox.removeAllViews()
        val email = etEmail.text.toString()
        Thread {
            val raw = try {
                Mobile.checkEmailBreachJSON(email)
            } catch (_: Throwable) {
                ""
            }
            main.post {
                checking = false
                btnCheck.isEnabled = true
                btnCheck.alpha = 1f
                if (dialog.isShowing) render(raw)
            }
        }.start()
    }

    private fun render(raw: String) {
        val obj = try {
            JSONObject(raw)
        } catch (_: Throwable) {
            JSONObject()
        }
        if (!obj.optBoolean("ok", false)) {
            val message = when (obj.optString("error", "")) {
                "invalid_email" -> R.string.email_breach_error_invalid
                "rate_limited" -> R.string.email_breach_error_rate
                "network" -> R.string.email_breach_error_network
                "timeout" -> R.string.email_breach_error_timeout
                "server" -> R.string.email_breach_error_server
                else -> R.string.email_breach_error_generic
            }
            tvStatus.visibility = View.VISIBLE
            tvStatus.setTextColor(ContextCompat.getColor(activity, R.color.protect_fail))
            tvStatus.text = activity.getString(message)
            resultScroll.visibility = View.GONE
            return
        }
        tvStatus.visibility = View.GONE
        resultBox.removeAllViews()
        resultScroll.visibility = View.VISIBLE

        val clean = obj.optBoolean("clean", false)
        val found = obj.optInt("found", 0)
        val fieldsArray = obj.optJSONArray("fields")
        val sourcesArray = obj.optJSONArray("sources")
        val fields = ArrayList<String>()
        if (fieldsArray != null) {
            for (i in 0 until fieldsArray.length()) {
                val field = fieldsArray.optString(i, "").trim()
                if (field.isNotEmpty()) fields.add(field)
            }
        }
        data class Source(val name: String, val date: String)
        val sources = ArrayList<Source>()
        if (sourcesArray != null) {
            for (i in 0 until sourcesArray.length()) {
                val s = sourcesArray.optJSONObject(i) ?: continue
                val name = s.optString("name", "").trim()
                if (name.isNotEmpty()) sources.add(Source(name, s.optString("date", "").trim()))
            }
        }

        if (clean || (found <= 0 && sources.isEmpty())) {
            resultBox.addView(TextView(activity).apply {
                text = activity.getString(R.string.email_breach_result_clean)
                setTextColor(ContextCompat.getColor(activity, R.color.note_ink))
                textSize = 15f
                setTypeface(typeface, Typeface.BOLD)
                setBackgroundResource(R.drawable.bg_note_mint)
                setPadding(dp(12), dp(10), dp(12), dp(10))
            })
            resultBox.addView(TextView(activity).apply {
                text = activity.getString(R.string.email_breach_result_clean_detail)
                setTextColor(ContextCompat.getColor(activity, R.color.muted))
                textSize = 13f
                setPadding(0, dp(8), 0, 0)
            })
            return
        }

        resultBox.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_result_found_fmt, found)
            setTextColor(ContextCompat.getColor(activity, R.color.protect_fail))
            textSize = 16f
            setTypeface(typeface, Typeface.BOLD)
        })

        if (fields.isNotEmpty()) {
            resultBox.addView(TextView(activity).apply {
                text = activity.getString(R.string.email_breach_fields_label)
                setTextColor(ContextCompat.getColor(activity, R.color.slate))
                textSize = 12.5f
                setTypeface(typeface, Typeface.BOLD)
                setPadding(0, dp(12), 0, 0)
            })
            resultBox.addView(TextView(activity).apply {
                text = fields.joinToString(", ")
                setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
                textSize = 13.5f
                setPadding(0, dp(4), 0, 0)
            })
        }

        if (sources.isNotEmpty()) {
            resultBox.addView(TextView(activity).apply {
                text = activity.getString(R.string.email_breach_sources_label)
                setTextColor(ContextCompat.getColor(activity, R.color.slate))
                textSize = 12.5f
                setTypeface(typeface, Typeface.BOLD)
                setPadding(0, dp(12), 0, 0)
            })
            val shown = minOf(sources.size, MAX_SOURCES_SHOWN)
            for (i in 0 until shown) {
                val source = sources[i]
                val label = if (source.date.isNotEmpty()) {
                    "${source.name} · ${source.date}"
                } else {
                    source.name
                }
                resultBox.addView(TextView(activity).apply {
                    text = label
                    setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
                    textSize = 13f
                    setPadding(0, dp(5), 0, 0)
                })
            }
            if (sources.size > shown) {
                resultBox.addView(TextView(activity).apply {
                    text = activity.getString(
                        R.string.email_breach_sources_capped_fmt,
                        shown,
                        sources.size
                    )
                    setTextColor(ContextCompat.getColor(activity, R.color.muted))
                    textSize = 12.5f
                    setPadding(0, dp(8), 0, 0)
                })
            }
        }
    }

    private companion object {
        const val ATTRIBUTION_URL = "https://leakcheck.io"
        const val MAX_SOURCES_SHOWN = 50
    }
}
