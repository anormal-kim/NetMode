package com.netmode.app

import android.app.Dialog
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.res.ColorStateList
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
import androidx.appcompat.widget.SwitchCompat
import androidx.core.content.ContextCompat
import com.netmode.core.mobile.Mobile
import org.json.JSONObject

/**
 * "Email breach check" dialog (v0.5.7) with the daily automatic breach watch
 * (v0.6.0, #13).
 *
 * Manual lookup: the Go core trims, lower-cases and SHA-256 hashes the address
 * on the device — only the hash is sent to the LeakCheck Public API.
 *
 * Daily watch: the user types an email and taps [등록] (Register). Once
 * registered, the email input row is replaced in place by the registered email
 * text and a red [해제] (Remove) button. The watch checks at most once every 24
 * hours and notifies only when the number of breaches increases. Only the
 * SHA-256 hash is ever sent; the display text stays on this device.
 */
class EmailBreachDialog(private val activity: MainActivity) {

    private val dialog = Dialog(activity)
    private val main = Handler(Looper.getMainLooper())
    private val density = activity.resources.displayMetrics.density
    private var checking = false
    private var updatingWatchUi = false
    private var registered = false
    private var registeredEmail = ""
    private var pendingEnabled = false

    private lateinit var etEmail: EditText
    private lateinit var btnCheck: TextView
    private lateinit var btnManualCheck: TextView
    private lateinit var emailRowHost: LinearLayout
    private lateinit var btnRegister: TextView
    private lateinit var tvRegisteredEmail: TextView
    private lateinit var btnRemove: TextView
    private lateinit var switchDaily: SwitchCompat
    private lateinit var tvWatchStatus: TextView
    private lateinit var tvWatchAlert: TextView
    private lateinit var tvStatus: TextView
    private lateinit var resultScroll: ScrollView
    private lateinit var resultBox: LinearLayout

    private fun dp(value: Int): Int = (value * density).toInt()
    private fun color(id: Int): Int = ContextCompat.getColor(activity, id)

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
            setTextColor(color(R.color.navy_ink))
            textSize = 19f
            setTypeface(typeface, Typeface.BOLD)
        })
        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_subtitle)
            setTextColor(color(R.color.muted))
            textSize = 13f
            setPadding(0, dp(4), 0, 0)
        })

        // Email input row: replaced in place by the registered email + red
        // [해제] button once an address is registered for daily monitoring.
        emailRowHost = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(12), 0, 0)
        }
        etEmail = EditText(activity).apply {
            hint = activity.getString(R.string.email_breach_hint)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_EMAIL_ADDRESS
            imeOptions = EditorInfo.IME_ACTION_SEARCH
            isSingleLine = true
            setTextColor(color(R.color.navy_ink))
            setHintTextColor(color(R.color.input_hint))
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
        btnRegister = actionButton(activity.getString(R.string.breach_watch_register), primary = true)
        btnRegister.setOnClickListener { registerWatch() }
        tvRegisteredEmail = TextView(activity).apply {
            setTextColor(color(R.color.navy_ink))
            textSize = 14.5f
            setTypeface(typeface, Typeface.BOLD)
            isSingleLine = true
            ellipsize = android.text.TextUtils.TruncateAt.MIDDLE
            setBackgroundResource(R.drawable.bg_edittext)
            setPadding(dp(12), dp(10), dp(12), dp(10))
        }
        btnRemove = TextView(activity).apply {
            text = activity.getString(R.string.breach_watch_remove)
            gravity = Gravity.CENTER
            setTextColor(color(R.color.protect_fail))
            textSize = 14.5f
            setTypeface(typeface, Typeface.BOLD)
            setBackgroundResource(R.drawable.bg_secondary_button)
            isClickable = true
            isFocusable = true
            minWidth = dp(68)
            minHeight = dp(44)
            setPadding(dp(14), dp(10), dp(14), dp(10))
            setOnClickListener { removeWatch() }
        }
        card.addView(emailRowHost)

        // Manual lookup button ("Check now") — uses the registered email when
        // one is registered, otherwise the text typed into the input.
        btnManualCheck = TextView(activity).apply {
            text = activity.getString(R.string.breach_watch_check_now)
            gravity = Gravity.CENTER
            setTextColor(color(R.color.navy_ink))
            textSize = 13.5f
            setTypeface(typeface, Typeface.BOLD)
            setBackgroundResource(R.drawable.bg_secondary_button)
            isClickable = true
            isFocusable = true
            minHeight = dp(42)
            setPadding(dp(12), dp(9), dp(12), dp(9))
            setOnClickListener { runCheck() }
        }
        card.addView(btnManualCheck, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(8) })

        // Daily automatic alert section (#13)
        val watchCard = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundResource(R.drawable.bg_card)
            setPadding(dp(14), dp(12), dp(14), dp(12))
        }
        val watchRow = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        watchRow.addView(TextView(activity).apply {
            text = activity.getString(R.string.breach_watch_title)
            setTextColor(color(R.color.navy_ink))
            textSize = 14.5f
            setTypeface(typeface, Typeface.BOLD)
        }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        switchDaily = SwitchCompat(activity).apply {
            tintThemedSwitch(this)
            setOnCheckedChangeListener { _, checked ->
                if (updatingWatchUi) return@setOnCheckedChangeListener
                if (registered) {
                    Thread {
                        val raw = BreachWatchManager.setEnabled(activity, checked)
                        main.post { if (dialog.isShowing) renderWatch(parse(raw)) }
                    }.start()
                } else {
                    pendingEnabled = checked
                    renderWatchStatus(null)
                }
            }
        }
        watchRow.addView(switchDaily)
        watchCard.addView(watchRow)

        tvWatchStatus = TextView(activity).apply {
            setTextColor(color(R.color.muted))
            textSize = 12.5f
            setPadding(0, dp(6), 0, 0)
            visibility = View.GONE
        }
        watchCard.addView(tvWatchStatus)

        tvWatchAlert = TextView(activity).apply {
            setTextColor(color(R.color.protect_fail))
            textSize = 13f
            setTypeface(typeface, Typeface.BOLD)
            setBackgroundResource(R.drawable.bg_note_mint)
            setPadding(dp(10), dp(8), dp(10), dp(8))
            visibility = View.GONE
            isClickable = true
            setOnClickListener {
                Thread {
                    val raw = BreachWatchManager.acknowledge(activity)
                    main.post { if (dialog.isShowing) renderWatch(parse(raw)) }
                }.start()
            }
        }
        watchCard.addView(tvWatchAlert, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(8) })

        watchCard.addView(TextView(activity).apply {
            text = activity.getString(R.string.breach_watch_help)
            setTextColor(color(R.color.muted))
            textSize = 11.5f
            setPadding(0, dp(6), 0, 0)
        })
        card.addView(watchCard, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(10) })

        // Privacy note (always visible, before any lookup)
        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_privacy)
            setTextColor(color(R.color.note_ink))
            textSize = 12.5f
            setBackgroundResource(R.drawable.bg_note_mint)
            setPadding(dp(12), dp(10), dp(12), dp(10))
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(10) })

        tvStatus = TextView(activity).apply {
            setTextColor(color(R.color.muted))
            textSize = 13f
            setPadding(0, dp(10), 0, 0)
            visibility = View.GONE
        }
        card.addView(tvStatus)

        // Scrollable manual lookup result area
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
                dp(220)
            ).apply { topMargin = dp(8) }
        )

        // Mandatory visible, clickable attribution link (LeakCheck Public API terms).
        card.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_powered_by)
            setTextColor(color(R.color.link))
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
            setTextColor(color(R.color.navy_ink))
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

        // Load the saved watch state (hash/registration is in the Go core).
        Thread {
            val raw = BreachWatchManager.statusJson(activity)
            main.post { if (dialog.isShowing) renderWatch(parse(raw)) }
        }.start()
    }

    /** Matches the Menu switches: theme accent when on, muted tone when off. */
    private fun tintThemedSwitch(sw: SwitchCompat) {
        val states = arrayOf(intArrayOf(android.R.attr.state_checked), intArrayOf())
        val on = color(R.color.navy)
        val off = color(R.color.muted)
        val onTrack = Color.argb(0x80, Color.red(on), Color.green(on), Color.blue(on))
        val offTrack = Color.argb(0x4D, Color.red(off), Color.green(off), Color.blue(off))
        sw.thumbTintList = ColorStateList(states, intArrayOf(on, off))
        sw.trackTintList = ColorStateList(states, intArrayOf(onTrack, offTrack))
    }

    private fun actionButton(text: String, primary: Boolean): TextView = TextView(activity).apply {
        this.text = text
        gravity = Gravity.CENTER
        setTextColor(color(if (primary) R.color.cta_text else R.color.navy_ink))
        textSize = 14.5f
        setTypeface(typeface, Typeface.BOLD)
        setBackgroundResource(if (primary) R.drawable.bg_navy_button else R.drawable.bg_secondary_button)
        isClickable = true
        isFocusable = true
        minWidth = dp(68)
        minHeight = dp(44)
        setPadding(dp(14), dp(10), dp(14), dp(10))
    }

    private fun parse(raw: String): JSONObject = try {
        JSONObject(raw)
    } catch (_: Throwable) {
        JSONObject()
    }

    private fun isRegisteredObj(obj: JSONObject): Boolean =
        obj.optBoolean("registered", false) && obj.optString("email", "").isNotEmpty()

    private fun renderWatch(obj: JSONObject) {
        val reg = isRegisteredObj(obj)
        registered = reg
        registeredEmail = if (reg) obj.optString("email", "") else ""
        if (reg) etEmail.setText("")
        pendingEnabled = obj.optBoolean("enabled", false)
        renderWatchRow()
        renderWatchStatus(obj)
    }

    private fun renderWatchRow() {
        emailRowHost.removeAllViews()
        if (registered) {
            tvRegisteredEmail.text = registeredEmail
            emailRowHost.addView(
                tvRegisteredEmail,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
            )
            emailRowHost.addView(
                btnRemove,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { leftMargin = dp(8) }
            )
        } else {
            emailRowHost.addView(
                etEmail,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
            )
            emailRowHost.addView(
                btnRegister,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { leftMargin = dp(8) }
            )
        }
    }

    private fun renderWatchStatus(obj: JSONObject?) {
        updatingWatchUi = true
        switchDaily.isChecked = if (obj != null && obj.optBoolean("registered", false)) {
            obj.optBoolean("enabled", false)
        } else {
            pendingEnabled
        }
        updatingWatchUi = false
        if (obj == null) {
            tvWatchAlert.visibility = View.GONE
            if (pendingEnabled) {
                tvWatchStatus.text = activity.getString(R.string.breach_watch_register_hint)
                tvWatchStatus.visibility = View.VISIBLE
            } else {
                tvWatchStatus.visibility = View.GONE
            }
            return
        }
        if (!isRegisteredObj(obj)) {
            tvWatchAlert.visibility = View.GONE
            if (switchDaily.isChecked) {
                tvWatchStatus.text = activity.getString(R.string.breach_watch_register_hint)
                tvWatchStatus.visibility = View.VISIBLE
            } else {
                tvWatchStatus.visibility = View.GONE
            }
            return
        }
        val lastChecked = obj.optLong("lastChecked", 0L)
        val lastFound = obj.optInt("lastFound", 0)
        val foundText = if (lastChecked > 0) {
            activity.getString(R.string.breach_watch_last_checked_fmt, BreachWatchManager.formatTime(lastChecked), lastFound)
        } else {
            activity.getString(R.string.breach_watch_never)
        }
        val enabled = obj.optBoolean("enabled", false)
        val nextAt = obj.optLong("nextCheckAt", 0L)
        val nextText = if (enabled && nextAt > 0) {
            " · " + activity.getString(R.string.breach_watch_next_fmt, BreachWatchManager.formatTime(nextAt))
        } else if (enabled) {
            " · " + activity.getString(R.string.breach_watch_next_fmt, activity.getString(R.string.email_breach_checking).replace("…", ""))
        } else {
            ""
        }
        tvWatchStatus.text = foundText + nextText
        tvWatchStatus.visibility = View.VISIBLE
        val alert = obj.optJSONObject("alert")
        if (alert != null) {
            val found = alert.optInt("found", 0)
            val previous = alert.optInt("previous", 0)
            val added = alert.optInt("newCount", (found - previous).coerceAtLeast(0))
            tvWatchAlert.text = activity.getString(R.string.breach_watch_alert_title) + "\n" +
                activity.getString(R.string.breach_watch_alert_fmt, registeredEmail, previous, found, added) +
                "\n" + activity.getString(R.string.breach_watch_dismiss)
            tvWatchAlert.visibility = View.VISIBLE
        } else {
            tvWatchAlert.visibility = View.GONE
        }
    }

    private fun registerWatch() {
        val email = etEmail.text?.toString().orEmpty()
        val enable = pendingEnabled || switchDaily.isChecked
        hideKeyboard()
        btnRegister.isEnabled = false
        btnRegister.alpha = 0.6f
        Thread {
            val raw = BreachWatchManager.register(activity, email, enable)
            main.post {
                btnRegister.isEnabled = true
                btnRegister.alpha = 1f
                if (!dialog.isShowing) return@post
                val obj = parse(raw)
                if (isRegisteredObj(obj)) {
                    tvStatus.visibility = View.GONE
                    renderWatch(obj)
                } else {
                    tvStatus.visibility = View.VISIBLE
                    tvStatus.setTextColor(color(R.color.protect_fail))
                    tvStatus.text = activity.getString(R.string.email_breach_error_invalid)
                }
            }
        }.start()
    }

    private fun removeWatch() {
        hideKeyboard()
        Thread {
            val raw = BreachWatchManager.remove(activity)
            main.post {
                if (!dialog.isShowing) return@post
                pendingEnabled = false
                tvWatchAlert.visibility = View.GONE
                renderWatch(parse(raw))
            }
        }.start()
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
        btnCheck = btnManualCheck
        btnCheck.isEnabled = false
        btnCheck.alpha = 0.6f
        tvStatus.visibility = View.VISIBLE
        tvStatus.setTextColor(color(R.color.muted))
        tvStatus.text = activity.getString(R.string.email_breach_checking)
        resultScroll.visibility = View.GONE
        resultBox.removeAllViews()
        val email = if (registered) registeredEmail else etEmail.text?.toString().orEmpty()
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
        val obj = parse(raw)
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
            tvStatus.setTextColor(color(R.color.protect_fail))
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
                setTextColor(color(R.color.note_ink))
                textSize = 15f
                setTypeface(typeface, Typeface.BOLD)
                setBackgroundResource(R.drawable.bg_note_mint)
                setPadding(dp(12), dp(10), dp(12), dp(10))
            })
            resultBox.addView(TextView(activity).apply {
                text = activity.getString(R.string.email_breach_result_clean_detail)
                setTextColor(color(R.color.muted))
                textSize = 13f
                setPadding(0, dp(8), 0, 0)
            })
            return
        }

        resultBox.addView(TextView(activity).apply {
            text = activity.getString(R.string.email_breach_result_found_fmt, found)
            setTextColor(color(R.color.protect_fail))
            textSize = 16f
            setTypeface(typeface, Typeface.BOLD)
        })

        if (fields.isNotEmpty()) {
            resultBox.addView(TextView(activity).apply {
                text = activity.getString(R.string.email_breach_fields_label)
                setTextColor(color(R.color.slate))
                textSize = 12.5f
                setTypeface(typeface, Typeface.BOLD)
                setPadding(0, dp(12), 0, 0)
            })
            resultBox.addView(TextView(activity).apply {
                text = fields.joinToString(", ")
                setTextColor(color(R.color.navy_ink))
                textSize = 13.5f
                setPadding(0, dp(4), 0, 0)
            })
        }

        if (sources.isNotEmpty()) {
            resultBox.addView(TextView(activity).apply {
                text = activity.getString(R.string.email_breach_sources_label)
                setTextColor(color(R.color.slate))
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
                    setTextColor(color(R.color.navy_ink))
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
                    setTextColor(color(R.color.muted))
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
