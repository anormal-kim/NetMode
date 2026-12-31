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
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.core.content.ContextCompat
import com.netmode.core.mobile.Mobile

/**
 * "Allowed sites" (ad-block exceptions) dialog.
 *
 * The user types a domain (for example example.com) and every change is saved
 * in SharedPreferences and pushed straight into the running Go core with
 * Mobile.setAdBlockAllowlist(), so it applies to the live connection right
 * away without reconnecting. Allowing example.com also allows subdomains such
 * as sub.example.com (the core matches on domain boundaries, never on suffix
 * lookalikes).
 */
class AllowlistDialog(
    private val activity: MainActivity,
    private val config: NetModeConfig,
    private val onChanged: () -> Unit,
    private val mode: Mode = Mode.ALLOW
) {

    enum class Mode { ALLOW, BLOCK }

    private val isBlockMode: Boolean get() = mode == Mode.BLOCK

    private val dialog = Dialog(activity)
    private val main = Handler(Looper.getMainLooper())
    private val density = activity.resources.displayMetrics.density

    private lateinit var etDomain: EditText
    private lateinit var tvError: TextView
    private lateinit var tvCount: TextView
    private lateinit var scroll: ScrollView
    private lateinit var listContainer: LinearLayout

    fun show() {
        val root = LayoutInflater.from(activity).inflate(R.layout.dialog_allowlist, null)
        etDomain = root.findViewById(R.id.etAllowDomain)
        tvError = root.findViewById(R.id.tvAllowError)
        tvCount = root.findViewById(R.id.tvAllowCount)
        scroll = root.findViewById(R.id.allowScroll)
        listContainer = root.findViewById(R.id.allowListContainer)

        // Title / subtitle / button copy differs between Allowed sites and
        // My Blocklist; both share this dialog layout.
        root.findViewById<TextView>(R.id.tvAllowTitle).text = activity.getString(
            if (isBlockMode) R.string.blocklist_dialog_title else R.string.allowlist_dialog_title
        )
        root.findViewById<TextView>(R.id.tvAllowSubtitle).text = activity.getString(
            if (isBlockMode) R.string.blocklist_dialog_subtitle else R.string.allowlist_dialog_subtitle
        )
        root.findViewById<TextView>(R.id.btnAllowAdd).text = activity.getString(
            if (isBlockMode) R.string.blocklist_add else R.string.allowlist_add
        )

        root.findViewById<View>(R.id.btnAllowAdd).setOnClickListener { addFromInput() }
        root.findViewById<View>(R.id.btnAllowDone).setOnClickListener { dialog.dismiss() }
        etDomain.setOnEditorActionListener { _, actionId, _ ->
            if (actionId == EditorInfo.IME_ACTION_DONE) {
                addFromInput()
                true
            } else {
                false
            }
        }

        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCanceledOnTouchOutside(true)
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            setGravity(Gravity.CENTER)
            setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)
        }
        rebuild()
    }

    private fun addFromInput() {
        val raw = etDomain.text?.toString().orEmpty()
        val normalized = NetModeConfig.normalizeAllowDomain(raw)
        if (normalized == null) {
            showError(activity.getString(if (isBlockMode) R.string.blocklist_error_invalid else R.string.allowlist_error_invalid))
            return
        }
        val changed = if (isBlockMode) config.addCustomBlock(normalized) else config.addAdBlockAllow(normalized)
        etDomain.setText("")
        if (!changed) {
            showError(activity.getString(if (isBlockMode) R.string.blocklist_already else R.string.allowlist_already))
            rebuild()
            return
        }
        hideError()
        applyLive()
        rebuild()
        onChanged()
    }

    private fun removeDomain(domain: String) {
        val removed = if (isBlockMode) config.removeCustomBlock(domain) else config.removeAdBlockAllow(domain)
        if (removed) {
            hideError()
            applyLive()
            rebuild()
            onChanged()
        }
    }

    /** Pushes the saved list into the running engine immediately. */
    private fun applyLive() {
        try {
            if (isBlockMode) {
                Mobile.setCustomBlocklist(config.customBlocklist.joinToString(","))
            } else {
                Mobile.setAdBlockAllowlist(config.adBlockAllowlist.joinToString(","))
            }
        } catch (_: Throwable) {
            // The list is still saved and will be applied on the next connect.
        }
    }

    private fun showError(message: String) {
        tvError.text = message
        tvError.visibility = View.VISIBLE
    }

    private fun hideError() {
        tvError.visibility = View.GONE
    }

    private fun rebuild() {
        val domains = (if (isBlockMode) config.customBlocklist else config.adBlockAllowlist).toList()
        tvCount.text = activity.getString(
            if (isBlockMode) R.string.blocklist_count_fmt else R.string.allowlist_count_fmt,
            domains.size
        )
        listContainer.removeAllViews()

        if (domains.isEmpty()) {
            val empty = TextView(activity)
            empty.text = activity.getString(if (isBlockMode) R.string.blocklist_empty else R.string.allowlist_empty)
            empty.setTextColor(ContextCompat.getColor(activity, R.color.muted))
            empty.textSize = 14f
            empty.gravity = Gravity.CENTER
            val pad = (22 * density).toInt()
            empty.setPadding(0, pad, 0, pad)
            listContainer.addView(empty)
            capScrollHeight()
            return
        }

        val padH = (14 * density).toInt()
        val padV = (12 * density).toInt()
        val gap = (8 * density).toInt()
        for (domain in domains) {
            val row = LinearLayout(activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                setBackgroundResource(R.drawable.bg_secondary_button)
                setPadding(padH, 0, (6 * density).toInt(), 0)
                layoutParams = LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = gap }
                minimumHeight = (48 * density).toInt()
            }
            val name = TextView(activity).apply {
                text = domain
                textSize = 15f
                setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
                maxLines = 1
                layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    setPadding(0, padV, 0, padV)
                }
            }
            val remove = TextView(activity).apply {
                text = "✕"
                textSize = 16f
                gravity = Gravity.CENTER
                setTextColor(ContextCompat.getColor(activity, R.color.navy_ink))
                contentDescription = activity.getString(R.string.allowlist_remove_cd, domain)
                minWidth = (44 * density).toInt()
                minHeight = (44 * density).toInt()
                setPadding((10 * density).toInt(), 0, (10 * density).toInt(), 0)
                isClickable = true
                isFocusable = true
                setOnClickListener { removeDomain(domain) }
            }
            row.addView(name)
            row.addView(remove)
            listContainer.addView(row)
        }
        capScrollHeight()
    }

    /** Keeps the list compact when there are only a few entries. */
    private fun capScrollHeight() {
        main.post {
            if (!dialog.isShowing) return@post
            val maxPx = (250 * density).toInt()
            val lp = scroll.layoutParams
            lp.height = if (listContainer.height > maxPx) maxPx else ViewGroup.LayoutParams.WRAP_CONTENT
            scroll.layoutParams = lp
        }
    }
}
