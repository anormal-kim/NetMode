package com.netmode.app

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.provider.OpenableColumns
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.core.content.ContextCompat
import com.netmode.core.mobile.Mobile
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * The NetSend tab (v0.6.0): nearby device list (LAN UDP discovery + Android
 * Nearby Bluetooth), direct IP input (for WireGuard VPN / other subnets),
 * file and text/link sending, and the 6-digit SAS PIN accept/reject dialogs.
 *
 * All networking and cryptography happens in the shared Go core through
 * Mobile.netSend* bindings; this class only renders the JSON status snapshot
 * and forwards user actions. The transfer service starts only when the tab is
 * opened, and Bluetooth runtime permissions are requested only at that point.
 */
class NetSendPanel(private val activity: MainActivity, private val container: FrameLayout) {

    private val main = Handler(Looper.getMainLooper())
    private val density = activity.resources.displayMetrics.density

    private var visible = false
    private var polling = false
    private var started = false
    private var bluetooth: NetSendBluetooth? = null
    private var btPermissionRequested = false

    private var mode = "file"
    private var pickedPath = ""
    private var pickedName = ""
    private var selectedTarget = ""
    private var selectedLabel = ""
    private var lastStatus = ""
    private var lastPeersKey = ""
    private var dialogOfferId = ""

    private lateinit var tvStatus: TextView
    private lateinit var statusDot: View
    private lateinit var btnScan: TextView
    private lateinit var tvDeviceName: TextView
    private lateinit var addressRow: LinearLayout
    private lateinit var peersBox: LinearLayout
    private lateinit var btnBt: TextView
    private lateinit var tvBtStatus: TextView
    private lateinit var etTarget: EditText
    private lateinit var chipFile: TextView
    private lateinit var chipText: TextView
    private lateinit var fileSection: LinearLayout
    private lateinit var textSection: LinearLayout
    private lateinit var btnPickFile: TextView
    private lateinit var tvPickedFile: TextView
    private lateinit var btnSendFile: TextView
    private lateinit var etText: EditText
    private lateinit var btnSendText: TextView
    private lateinit var transferBox: LinearLayout
    private lateinit var scroll: ScrollView

    private var offerDialog: android.app.Dialog? = null

    init {
        buildUi()
    }

    private fun dp(value: Int): Int = (value * density).toInt()
    private fun color(id: Int): Int = ContextCompat.getColor(activity, id)

    private fun rounded(bgColor: Int, radiusDp: Int, strokeColor: Int? = null, strokeDp: Int = 1): GradientDrawable {
        val drawable = GradientDrawable()
        drawable.shape = GradientDrawable.RECTANGLE
        drawable.cornerRadius = dp(radiusDp).toFloat()
        drawable.setColor(bgColor)
        if (strokeColor != null) {
            drawable.setStroke(dp(strokeDp), strokeColor)
        }
        return drawable
    }

    private fun label(text: String, sizeSp: Float, colorInt: Int, bold: Boolean = false): TextView =
        TextView(activity).apply {
            this.text = text
            textSize = sizeSp
            setTextColor(colorInt)
            if (bold) setTypeface(typeface, Typeface.BOLD)
        }

    private fun card(titleRes: Int): LinearLayout {
        val card = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundResource(R.drawable.bg_card)
            setPadding(dp(16), dp(14), dp(16), dp(14))
        }
        card.addView(label(activity.getString(titleRes).uppercase(Locale.getDefault()), 11f, color(R.color.slate), true).apply {
            letterSpacing = 0.08f
        })
        return card
    }

    private fun cardParams(topDp: Int = 12): LinearLayout.LayoutParams =
        LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(topDp) }

    // ------------------------------------------------------------------
    // Layout
    // ------------------------------------------------------------------

    private fun buildUi() {
        scroll = ScrollView(activity).apply {
            isFillViewport = true
            overScrollMode = View.OVER_SCROLL_NEVER
            setBackgroundColor(android.graphics.Color.TRANSPARENT)
        }
        val column = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(4), dp(18), dp(24))
        }
        scroll.addView(column)
        container.addView(
            scroll,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
        )

        // Header: title + pulsing status dot + Scan button
        column.addView(label(activity.getString(R.string.netsend_title), 26f, color(R.color.on_sky), true))
        column.addView(label(activity.getString(R.string.netsend_subtitle), 13.5f, color(R.color.on_sky), false).apply {
            alpha = 0.9f
            setPadding(0, dp(2), 0, dp(10))
        })

        val statusRow = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        statusDot = View(activity).apply {
            setBackgroundResource(R.drawable.bg_dot_off)
        }
        statusRow.addView(statusDot, LinearLayout.LayoutParams(dp(10), dp(10)))
        tvStatus = label(activity.getString(R.string.netsend_status_ready), 13.5f, color(R.color.on_sky), true).apply {
            setPadding(dp(8), 0, dp(8), 0)
            alpha = 0.95f
        }
        statusRow.addView(tvStatus, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        btnScan = label(activity.getString(R.string.netsend_scan), 13.5f, color(R.color.on_sky), true).apply {
            gravity = Gravity.CENTER
            setBackgroundResource(R.drawable.bg_pill)
            isClickable = true
            isFocusable = true
            setPadding(dp(16), dp(8), dp(16), dp(8))
            setOnClickListener { onScanTapped() }
        }
        statusRow.addView(btnScan)
        column.addView(statusRow)

        // This device card (name + LAN/VPN IP chips so the other device can type it)
        val deviceCard = card(R.string.netsend_this_device)
        tvDeviceName = label("", 17f, color(R.color.navy_ink), true).apply {
            setPadding(0, dp(6), 0, 0)
        }
        deviceCard.addView(tvDeviceName)
        addressRow = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(6), 0, 0)
        }
        deviceCard.addView(addressRow)
        column.addView(deviceCard, cardParams())

        // Nearby devices card
        val peersCard = card(R.string.netsend_nearby_title)
        val btRow = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(8), 0, 0)
        }
        btnBt = label("", 12.5f, color(R.color.navy_ink), true).apply {
            gravity = Gravity.CENTER
            setBackgroundResource(R.drawable.bg_secondary_button)
            isClickable = true
            isFocusable = true
            setPadding(dp(12), dp(7), dp(12), dp(7))
            setOnClickListener { onBluetoothToggle() }
        }
        btRow.addView(btnBt)
        tvBtStatus = label("", 12f, color(R.color.muted), false).apply {
            setPadding(dp(10), 0, 0, 0)
        }
        btRow.addView(tvBtStatus, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        peersCard.addView(btRow)
        peersBox = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(0, dp(6), 0, 0)
        }
        peersCard.addView(peersBox)
        column.addView(peersCard, cardParams())

        // Direct IP + send composer
        val sendCard = card(R.string.netsend_direct_title)
        etTarget = EditText(activity).apply {
            hint = activity.getString(R.string.netsend_direct_hint)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            isSingleLine = true
            textSize = 15f
            setTextColor(color(R.color.navy_ink))
            setHintTextColor(color(R.color.input_hint))
            setBackgroundResource(R.drawable.bg_edittext)
            setPadding(dp(12), dp(10), dp(12), dp(10))
        }
        sendCard.addView(etTarget, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(8) })

        val chipRow = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(10), 0, 0)
        }
        chipFile = modeChip(activity.getString(R.string.netsend_mode_file))
        chipText = modeChip(activity.getString(R.string.netsend_mode_text))
        chipFile.setOnClickListener { setMode("file") }
        chipText.setOnClickListener { setMode("text") }
        chipRow.addView(chipFile, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
            marginEnd = dp(4)
        })
        chipRow.addView(chipText, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
            marginStart = dp(4)
        })
        sendCard.addView(chipRow)

        // File section
        fileSection = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(0, dp(10), 0, 0)
        }
        btnPickFile = label(activity.getString(R.string.netsend_pick_file), 14f, color(R.color.navy_ink), true).apply {
            gravity = Gravity.CENTER
            setBackgroundResource(R.drawable.bg_secondary_button)
            isClickable = true
            isFocusable = true
            minHeight = dp(46)
            setPadding(dp(10), dp(11), dp(10), dp(11))
            setOnClickListener { activity.launchNetSendFilePicker() }
        }
        fileSection.addView(btnPickFile, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ))
        tvPickedFile = label("", 13f, color(R.color.muted), false).apply {
            setPadding(0, dp(6), 0, 0)
        }
        fileSection.addView(tvPickedFile)
        btnSendFile = primaryButton(activity.getString(R.string.netsend_send_file))
        btnSendFile.setOnClickListener { sendFile() }
        fileSection.addView(btnSendFile, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, dp(50)
        ).apply { topMargin = dp(10) })
        sendCard.addView(fileSection)

        // Text / link section
        textSection = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(0, dp(10), 0, 0)
        }
        etText = EditText(activity).apply {
            hint = activity.getString(R.string.netsend_text_hint)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE
            isSingleLine = false
            minLines = 3
            maxLines = 6
            gravity = Gravity.TOP or Gravity.START
            textSize = 14.5f
            setTextColor(color(R.color.navy_ink))
            setHintTextColor(color(R.color.input_hint))
            setBackgroundResource(R.drawable.bg_edittext)
            setPadding(dp(12), dp(10), dp(12), dp(10))
        }
        textSection.addView(etText, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ))
        btnSendText = primaryButton(activity.getString(R.string.netsend_send_text))
        btnSendText.setOnClickListener { sendText() }
        textSection.addView(btnSendText, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, dp(50)
        ).apply { topMargin = dp(10) })
        sendCard.addView(textSection)

        column.addView(sendCard, cardParams())

        // Active transfer / result cards
        transferBox = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
        }
        column.addView(transferBox, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ))

        setMode("file")
    }

    private fun modeChip(text: String): TextView = TextView(activity).apply {
        this.text = text
        gravity = Gravity.CENTER
        textSize = 14f
        setTypeface(typeface, Typeface.BOLD)
        isClickable = true
        isFocusable = true
        setPadding(dp(8), dp(10), dp(8), dp(10))
    }

    private fun primaryButton(text: String): TextView = label(text, 15.5f, color(R.color.cta_text), true).apply {
        gravity = Gravity.CENTER
        setBackgroundResource(R.drawable.bg_navy_button)
        isClickable = true
        isFocusable = true
    }

    private fun setMode(next: String) {
        mode = next
        val selected = color(R.color.chip_selected)
        val idle = color(R.color.chip_idle)
        val borderSel = color(R.color.mint)
        val borderIdle = color(R.color.chip_border)
        chipFile.background = rounded(if (mode == "file") selected else idle, 12, if (mode == "file") borderSel else borderIdle, 1)
        chipText.background = rounded(if (mode == "text") selected else idle, 12, if (mode == "text") borderSel else borderIdle, 1)
        chipFile.setTextColor(color(R.color.navy_ink))
        chipText.setTextColor(color(R.color.navy_ink))
        fileSection.visibility = if (mode == "file") View.VISIBLE else View.GONE
        textSection.visibility = if (mode == "text") View.VISIBLE else View.GONE
    }

    // ------------------------------------------------------------------
    // Lifecycle from MainActivity
    // ------------------------------------------------------------------

    fun onShown() {
        visible = true
        ensureStarted()
        requestBluetoothIfNeeded()
        startBluetooth()
        schedulePoll(0)
    }

    fun onHidden() {
        visible = false
        polling = false
        main.removeCallbacksAndMessages(null)
        bluetooth?.stop()
        dismissOfferDialog(respond = false)
    }

    fun onActivityStopped() {
        polling = false
        main.removeCallbacksAndMessages(null)
        bluetooth?.stop()
        dismissOfferDialog(respond = false)
    }

    private fun ensureStarted() {
        if (started) return
        started = true
        val deviceName = try {
            Build.MODEL?.takeIf { it.isNotBlank() } ?: "Android device"
        } catch (_: Throwable) {
            "Android device"
        }
        val dir = try {
            val base = activity.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: activity.filesDir
            File(base, "NetSend").apply { mkdirs() }.absolutePath
        } catch (_: Throwable) {
            File(activity.filesDir, "NetSend").apply { mkdirs() }.absolutePath
        }
        Thread {
            Mobile.netSendStart(deviceName, "android", dir, 0, 0, BuildConfig.VERSION_NAME)
            main.post { if (visible) schedulePoll(0) }
        }.start()
    }

    private fun requestBluetoothIfNeeded() {
        if (btPermissionRequested) return
        if (!NetSendBluetooth.hasPermissions(activity)) {
            btPermissionRequested = true
            activity.requestNetSendBluetoothPermissions()
        }
    }

    /** Called by MainActivity after the permission dialog closes. */
    fun onBluetoothPermissionsResult() {
        if (visible) startBluetooth()
    }

    private fun requestBluetoothPermissionAgain() {
        if (!NetSendBluetooth.hasPermissions(activity)) {
            activity.requestNetSendBluetoothPermissions()
        }
    }

    private fun startBluetooth() {
        val helper = bluetooth ?: NetSendBluetooth(activity) {
            if (visible) {
                lastPeersKey = ""
                schedulePoll(0)
            }
        }.also { bluetooth = it }
        if (!helper.isSupported()) {
            updateBluetoothUi()
            return
        }
        if (visible) {
            helper.start()
            lastPeersKey = ""
        }
        updateBluetoothUi()
    }

    private fun updateBluetoothUi() {
        val helper = bluetooth
        btnBt.text = activity.getString(R.string.netsend_bluetooth_toggle)
        if (helper == null) {
            tvBtStatus.text = ""
            return
        }
        val statusText = when (helper.status) {
            "unsupported" -> activity.getString(R.string.netsend_bluetooth_unsupported)
            "off" -> activity.getString(R.string.netsend_bluetooth_off)
            "denied" -> activity.getString(R.string.netsend_bluetooth_denied)
            "scanning" -> activity.getString(R.string.netsend_bluetooth_scanning)
            else -> {
                val count = helper.peers().size
                if (count > 0) activity.getString(R.string.netsend_peer_selected_fmt, "$count BT") else ""
            }
        }
        tvBtStatus.text = statusText
    }

    private fun onBluetoothToggle() {
        val helper = bluetooth ?: return
        if (!helper.isSupported()) {
            Toast.makeText(activity, R.string.netsend_bluetooth_unsupported, Toast.LENGTH_SHORT).show()
            return
        }
        if (!NetSendBluetooth.hasPermissions(activity)) {
            requestBluetoothPermissionAgain()
            return
        }
        if (!helper.isEnabled()) {
            Toast.makeText(activity, R.string.netsend_bluetooth_off, Toast.LENGTH_SHORT).show()
            updateBluetoothUi()
            return
        }
        helper.start()
        updateBluetoothUi()
        schedulePoll(0)
    }

    private fun onScanTapped() {
        activity.haptic(btnScan)
        Mobile.netSendRefresh()
        val helper = bluetooth
        if (helper != null) {
            if (!NetSendBluetooth.hasPermissions(activity)) {
                requestBluetoothPermissionAgain()
            } else {
                helper.start()
            }
        }
        updateBluetoothUi()
        schedulePoll(0)
    }

    // ------------------------------------------------------------------
    // Polling + rendering
    // ------------------------------------------------------------------

    private fun schedulePoll(delayMs: Long) {
        if (!visible) return
        main.removeCallbacks(pollRunnable)
        main.postDelayed(pollRunnable, delayMs)
    }

    private val pollRunnable = object : Runnable {
        override fun run() {
            if (!visible || polling) return
            polling = true
            Thread {
                val json = try {
                    Mobile.netSendStatusJSON()
                } catch (_: Throwable) {
                    ""
                }
                main.post {
                    polling = false
                    if (!visible) return@post
                    if (json.isNotEmpty()) applyStatus(json)
                    main.postDelayed(this, 350)
                }
            }.start()
        }
    }

    private fun applyStatus(json: String) {
        val obj = try {
            JSONObject(json)
        } catch (_: Throwable) {
            return
        }
        val running = obj.optBoolean("running", false)
        statusDot.setBackgroundResource(if (running) R.drawable.bg_dot_mint else R.drawable.bg_dot_off)
        tvStatus.text = if (running) activity.getString(R.string.netsend_status_ready) else activity.getString(R.string.netsend_scanning)

        // This device card
        val deviceName = obj.optString("deviceName", "")
        tvDeviceName.text = deviceName
        val addresses = obj.optJSONArray("addresses") ?: JSONArray()
        val addrList = ArrayList<String>()
        for (i in 0 until addresses.length()) {
            val a = addresses.optString(i, "")
            if (a.isNotBlank()) addrList.add(a)
        }
        addressRow.removeAllViews()
        if (addrList.isEmpty()) {
            addressRow.addView(label(activity.getString(R.string.netsend_no_address), 12.5f, color(R.color.muted)))
        } else {
            for ((index, addr) in addrList.withIndex()) {
                if (index >= 3) break
                val chip = label(addr, 13f, color(R.color.navy_ink), true).apply {
                    setBackground(rounded(color(R.color.chip_idle), 999, color(R.color.chip_border), 1))
                    setPadding(dp(10), dp(5), dp(10), dp(5))
                    setOnClickListener {
                        copyToClipboard(addr)
                        Toast.makeText(activity, R.string.netsend_copied, Toast.LENGTH_SHORT).show()
                    }
                }
                addressRow.addView(chip, LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { marginEnd = dp(6) })
            }
        }
        if (selectedTarget.isEmpty() && addrList.isNotEmpty()) {
            // Keep the Bluetooth advertised address fresh.
        }
        val port = obj.optInt("port", 0)
        bluetooth?.let { helper ->
            helper.setAdvertisePayload(addrList.firstOrNull { !it.startsWith("10.") } ?: addrList.firstOrNull() ?: "", if (port > 0) port else 53319)
        }

        renderPeers(obj)
        renderTransfers(obj)
        handleIncoming(obj)
        lastStatus = json
    }

    private fun osLabel(osName: String): String = when (osName.lowercase(Locale.US)) {
        "windows" -> activity.getString(R.string.netsend_os_windows)
        "android" -> activity.getString(R.string.netsend_os_android)
        "linux" -> activity.getString(R.string.netsend_os_linux)
        "macos" -> activity.getString(R.string.netsend_os_macos)
        else -> activity.getString(R.string.netsend_os_unknown)
    }

    private data class PeerRow(val name: String, val os: String, val target: String, val source: String, val detail: String)

    private fun renderPeers(obj: JSONObject) {
        val rows = ArrayList<PeerRow>()
        val peers = obj.optJSONArray("peers") ?: JSONArray()
        for (i in 0 until peers.length()) {
            val p = peers.optJSONObject(i) ?: continue
            val ip = p.optString("ip", "")
            val port = p.optInt("port", 0)
            if (ip.isBlank() || port <= 0) continue
            rows.add(
                PeerRow(
                    name = p.optString("name", "Device"),
                    os = p.optString("os", "unknown"),
                    target = "$ip:$port",
                    source = "lan",
                    detail = "$ip · ${osLabel(p.optString("os", "unknown"))}"
                )
            )
        }
        val helper = bluetooth
        if (helper != null) {
            for (bp in helper.peers()) {
                val target = if (bp.ip.isNotBlank()) "${bp.ip}:${bp.port}" else ""
                rows.add(
                    PeerRow(
                        name = bp.name,
                        os = "android",
                        target = target,
                        source = "bt",
                        detail = if (bp.ip.isNotBlank()) "${bp.ip} · ${osLabel("android")}" else bp.address
                    )
                )
            }
        }
        val key = rows.joinToString("|") { "${it.name},${it.os},${it.target},${it.source},${it.detail}" } +
            "|" + (helper?.status ?: "") + "|" + (helper?.peers()?.size ?: 0) + "|" + selectedTarget
        updateBluetoothUi()
        if (key == lastPeersKey) return
        lastPeersKey = key
        peersBox.removeAllViews()
        if (rows.isEmpty()) {
            peersBox.addView(label(activity.getString(R.string.netsend_empty_title), 14.5f, color(R.color.navy_ink), true).apply {
                setPadding(0, dp(6), 0, 0)
            })
            peersBox.addView(label(activity.getString(R.string.netsend_empty_hint), 12.5f, color(R.color.muted), false).apply {
                setPadding(0, dp(4), 0, dp(2))
            })
            return
        }
        for (row in rows) {
            val item = LinearLayout(activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                setBackground(rounded(color(R.color.chip_idle), 14, if (row.target == selectedTarget && row.target.isNotEmpty()) color(R.color.mint) else color(R.color.chip_border), 1))
                setPadding(dp(12), dp(10), dp(12), dp(10))
                isClickable = true
                isFocusable = true
                setOnClickListener { selectPeer(row) }
            }
            val icon = label(if (row.os == "android") "↗" else "▣", 16f, color(R.color.navy), true).apply {
                gravity = Gravity.CENTER
                setBackground(rounded(color(R.color.note_mint), 12))
            }
            item.addView(icon, LinearLayout.LayoutParams(dp(38), dp(38)))
            val textColumn = LinearLayout(activity).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(dp(10), 0, dp(8), 0)
            }
            textColumn.addView(label(row.name, 15f, color(R.color.navy_ink), true))
            textColumn.addView(label(row.detail, 12f, color(R.color.muted)))
            item.addView(textColumn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            val badgeText = if (row.source == "bt") activity.getString(R.string.netsend_badge_bt) else activity.getString(R.string.netsend_badge_lan)
            val badge = label(badgeText, 11f, if (row.source == "bt") color(R.color.note_ink) else color(R.color.link), true).apply {
                setBackground(rounded(if (row.source == "bt") color(R.color.note_mint) else color(R.color.input_bg), 999, color(R.color.chip_border), 1))
                setPadding(dp(9), dp(4), dp(9), dp(4))
            }
            item.addView(badge)
            peersBox.addView(item, LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
            ).apply { topMargin = dp(7) })
        }
    }

    private fun selectPeer(row: PeerRow) {
        if (row.target.isBlank()) {
            Toast.makeText(activity, R.string.netsend_need_target, Toast.LENGTH_SHORT).show()
            return
        }
        selectedTarget = row.target
        selectedLabel = row.name
        etTarget.setText(row.target)
        activity.haptic(peersBox)
        Toast.makeText(activity, activity.getString(R.string.netsend_peer_selected_fmt, row.name), Toast.LENGTH_SHORT).show()
        lastPeersKey = ""
        renderPeersFromLast()
    }

    private fun renderPeersFromLast() {
        if (lastStatus.isNotEmpty()) {
            try {
                renderPeers(JSONObject(lastStatus))
            } catch (_: Throwable) {
            }
        }
    }

    private fun currentTarget(): String {
        val typed = etTarget.text?.toString()?.trim().orEmpty()
        return typed.ifEmpty { selectedTarget }
    }

    // ------------------------------------------------------------------
    // Sending
    // ------------------------------------------------------------------

    private fun sendFile() {
        val target = currentTarget()
        if (target.isEmpty()) {
            Toast.makeText(activity, R.string.netsend_need_target, Toast.LENGTH_SHORT).show()
            return
        }
        if (pickedPath.isBlank()) {
            Toast.makeText(activity, R.string.netsend_need_file, Toast.LENGTH_SHORT).show()
            return
        }
        activity.haptic(btnSendFile)
        Thread {
            val reply = try {
                Mobile.netSendSend(target, pickedPath)
            } catch (_: Throwable) {
                ""
            }
            main.post {
                if (!visible) return@post
                val err = parseError(reply)
                if (err != null) Toast.makeText(activity, err, Toast.LENGTH_LONG).show()
                schedulePoll(0)
            }
        }.start()
    }

    private fun sendText() {
        val target = currentTarget()
        if (target.isEmpty()) {
            Toast.makeText(activity, R.string.netsend_need_target, Toast.LENGTH_SHORT).show()
            return
        }
        val text = etText.text?.toString().orEmpty()
        if (text.trim().isEmpty()) {
            Toast.makeText(activity, R.string.netsend_need_text, Toast.LENGTH_SHORT).show()
            return
        }
        activity.haptic(btnSendText)
        Thread {
            val reply = try {
                Mobile.netSendSendText(target, text)
            } catch (_: Throwable) {
                ""
            }
            main.post {
                if (!visible) return@post
                val err = parseError(reply)
                if (err != null) Toast.makeText(activity, err, Toast.LENGTH_LONG).show()
                schedulePoll(0)
            }
        }.start()
    }

    private fun parseError(reply: String): String? {
        if (reply.isBlank()) return null
        return try {
            val obj = JSONObject(reply)
            if (obj.optBoolean("ok", true)) null else obj.optString("error", "").takeIf { it.isNotBlank() }
        } catch (_: Throwable) {
            null
        }
    }

    /** MainActivity hands back the SAF document chosen by the file picker. */
    fun onFilePicked(uri: Uri?) {
        if (uri == null) return
        var name = "file"
        try {
            activity.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val index = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (index >= 0) {
                        val value = cursor.getString(index)
                        if (!value.isNullOrBlank()) name = value
                    }
                }
            }
        } catch (_: Throwable) {
        }
        val safeName = name.replace('/', '_').replace('\\', '_').ifBlank { "file" }
        tvPickedFile.text = safeName
        btnPickFile.isEnabled = false
        Thread {
            var saved: File? = null
            try {
                val dir = File(activity.cacheDir, "netsend-out").apply { mkdirs() }
                dir.listFiles()?.forEach { it.delete() }
                val out = File(dir, safeName)
                activity.contentResolver.openInputStream(uri)?.use { input ->
                    out.outputStream().use { output -> input.copyTo(output) }
                }
                if (out.exists() && out.length() >= 0) saved = out
            } catch (_: Throwable) {
                saved = null
            }
            main.post {
                btnPickFile.isEnabled = true
                if (saved != null) {
                    pickedPath = saved.absolutePath
                    pickedName = safeName
                    tvPickedFile.text = safeName
                } else {
                    pickedPath = ""
                    pickedName = ""
                    tvPickedFile.text = ""
                    Toast.makeText(activity, R.string.netsend_need_file, Toast.LENGTH_SHORT).show()
                }
            }
        }.start()
    }

    // ------------------------------------------------------------------
    // Transfers: outgoing card, incoming progress/result, PIN dialog
    // ------------------------------------------------------------------

    private fun renderTransfers(obj: JSONObject) {
        transferBox.removeAllViews()
        val outgoing = obj.optJSONObject("outgoing")
        if (outgoing != null) {
            val kind = outgoing.optString("kind", "file")
            val state = outgoing.optString("state", "")
            val name = if (kind == "text") activity.getString(R.string.netsend_mode_text) else outgoing.optString("fileName", "")
            val card = transferCard()
            card.addView(label(activity.getString(if (kind == "text") R.string.netsend_mode_text else R.string.netsend_mode_file).uppercase(Locale.getDefault()), 11f, color(R.color.slate), true))
            card.addView(label(name, 15.5f, color(R.color.navy_ink), true).apply { setPadding(0, dp(3), 0, 0) })
            card.addView(label(outgoing.optString("peerName", ""), 12.5f, color(R.color.muted)).apply { setPadding(0, dp(2), 0, 0) })
            when (state) {
                "waiting_accept" -> {
                    addPinBlock(card, outgoing.optString("pin", ""))
                    card.addView(label(activity.getString(R.string.netsend_sending_pin_instruction), 12.5f, color(R.color.muted)).apply {
                        setPadding(0, dp(2), 0, 0)
                    })
                    card.addView(label(activity.getString(R.string.netsend_sending_status_waiting), 13f, color(R.color.navy_ink), true).apply {
                        setPadding(0, dp(8), 0, 0)
                    })
                    addCancelButton(card)
                }
                "preparing", "connecting" -> {
                    card.addView(label(activity.getString(if (state == "preparing") R.string.netsend_preparing else R.string.netsend_connecting), 13f, color(R.color.muted)).apply {
                        setPadding(0, dp(8), 0, 0)
                    })
                    addCancelButton(card)
                }
                "transferring" -> {
                    addProgressBlock(card, outgoing.optDouble("percent", 0.0), outgoing.optLong("speedBps", 0))
                    addCancelButton(card)
                }
                "done" -> {
                    card.addView(label(activity.getString(R.string.netsend_sent_done), 15f, color(R.color.protect_pass), true).apply {
                        setPadding(0, dp(8), 0, 0)
                    })
                }
                else -> {
                    val message = translateStateError(state, outgoing.optString("error", ""))
                    card.addView(label(message, 13f, color(R.color.protect_fail), true).apply { setPadding(0, dp(8), 0, 0) })
                    addDismissButton(card)
                }
            }
            transferBox.addView(card, cardParams(14))
        }

        val incoming = obj.optJSONObject("incoming")
        if (incoming != null) {
            val state = incoming.optString("state", "")
            val kind = incoming.optString("kind", "file")
            if (state == "receiving" || state == "done" || state == "error" || state == "cancelled" || state == "rejected") {
                val card = transferCard()
                val titleRes = if (kind == "text") R.string.netsend_incoming_text_title else R.string.netsend_incoming_file_title
                card.addView(label(activity.getString(titleRes), 12.5f, color(R.color.slate), true))
                card.addView(label(incoming.optString("fromName", ""), 15.5f, color(R.color.navy_ink), true).apply { setPadding(0, dp(3), 0, 0) })
                val fileName = incoming.optString("fileName", "")
                if (kind == "file" && fileName.isNotBlank()) {
                    card.addView(label(fileName, 13.5f, color(R.color.navy_ink)).apply { setPadding(0, dp(2), 0, 0) })
                }
                when (state) {
                    "receiving" -> {
                        addProgressBlock(card, incoming.optDouble("percent", 0.0), incoming.optLong("speedBps", 0))
                        addCancelButton(card)
                    }
                    "done" -> {
                        if (kind == "text") {
                            val text = incoming.optString("text", "")
                            card.addView(label(text, 14f, color(R.color.navy_ink)).apply {
                                setPadding(0, dp(8), 0, 0)
                                setTextIsSelectable(true)
                            })
                            val row = LinearLayout(activity).apply {
                                orientation = LinearLayout.HORIZONTAL
                                setPadding(0, dp(10), 0, 0)
                            }
                            val copy = label(activity.getString(R.string.netsend_copy), 13.5f, color(R.color.navy_ink), true).apply {
                                gravity = Gravity.CENTER
                                setBackgroundResource(R.drawable.bg_secondary_button)
                                setPadding(dp(14), dp(10), dp(14), dp(10))
                                isClickable = true
                                setOnClickListener {
                                    copyToClipboard(text)
                                    Toast.makeText(activity, R.string.netsend_copied, Toast.LENGTH_SHORT).show()
                                }
                            }
                            row.addView(copy, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                            val safeUrl = incoming.optString("safeUrl", "")
                            if (safeUrl.startsWith("http://") || safeUrl.startsWith("https://")) {
                                val open = label(activity.getString(R.string.netsend_open_link), 13.5f, color(R.color.cta_text), true).apply {
                                    gravity = Gravity.CENTER
                                    setBackgroundResource(R.drawable.bg_navy_button)
                                    setPadding(dp(14), dp(10), dp(14), dp(10))
                                    isClickable = true
                                    setOnClickListener { openSafeUrl(safeUrl) }
                                }
                                row.addView(open, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                                    marginStart = dp(8)
                                })
                            }
                            card.addView(row)
                        } else {
                            val saved = incoming.optString("savedPath", "")
                            card.addView(label(activity.getString(R.string.netsend_received_done), 15f, color(R.color.protect_pass), true).apply {
                                setPadding(0, dp(8), 0, 0)
                            })
                            if (saved.isNotBlank()) {
                                card.addView(label(activity.getString(R.string.netsend_received_saved_fmt, saved), 12f, color(R.color.muted)).apply {
                                    setPadding(0, dp(3), 0, 0)
                                })
                            }
                        }
                        addDismissButton(card)
                    }
                    "rejected" -> {
                        card.addView(label(activity.getString(R.string.netsend_declined), 13f, color(R.color.muted), true).apply { setPadding(0, dp(8), 0, 0) })
                    }
                    "cancelled" -> {
                        card.addView(label(activity.getString(R.string.netsend_cancelled), 13f, color(R.color.muted), true).apply { setPadding(0, dp(8), 0, 0) })
                    }
                    "error" -> {
                        val message = incoming.optString("error", activity.getString(R.string.netsend_error))
                        card.addView(label(message, 13f, color(R.color.protect_fail), true).apply { setPadding(0, dp(8), 0, 0) })
                    }
                }
                transferBox.addView(card, cardParams(14))
            }
        }
    }

    private fun transferCard(): LinearLayout = LinearLayout(activity).apply {
        orientation = LinearLayout.VERTICAL
        setBackgroundResource(R.drawable.bg_card)
        setPadding(dp(16), dp(14), dp(16), dp(14))
    }

    private fun addPinBlock(card: LinearLayout, pin: String) {
        val formatted = if (pin.length == 6) pin.substring(0, 3) + " " + pin.substring(3) else pin
        card.addView(label(activity.getString(R.string.netsend_pin_label), 11f, color(R.color.slate), true).apply {
            setPadding(0, dp(10), 0, 0)
        })
        card.addView(TextView(activity).apply {
            text = formatted
            textSize = 38f
            setTypeface(Typeface.MONOSPACE, Typeface.BOLD)
            setTextColor(color(R.color.navy_ink))
            letterSpacing = 0.12f
            gravity = Gravity.CENTER
            setBackground(rounded(color(R.color.note_mint), 16))
            setPadding(dp(10), dp(10), dp(10), dp(10))
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(6) })
    }

    private fun addProgressBlock(card: LinearLayout, percent: Double, speedBps: Long) {
        val progress = ProgressBar(activity, null, android.R.attr.progressBarStyleHorizontal).apply {
            max = 100
            this.progress = percent.toInt().coerceIn(0, 100)
            progressTintList = android.content.res.ColorStateList.valueOf(color(R.color.navy))
        }
        card.addView(progress, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, dp(10)
        ).apply { topMargin = dp(10) })
        val info = "${percent.toInt().coerceIn(0, 100)}%  ·  ${formatSpeed(speedBps)}"
        card.addView(label(info, 12.5f, color(R.color.muted), true).apply {
            setPadding(0, dp(6), 0, 0)
        })
    }

    private fun addCancelButton(card: LinearLayout) {
        val btn = label(activity.getString(R.string.netsend_cancel), 13.5f, color(R.color.navy_ink), true).apply {
            gravity = Gravity.CENTER
            setBackgroundResource(R.drawable.bg_secondary_button)
            isClickable = true
            setPadding(dp(12), dp(10), dp(12), dp(10))
            setOnClickListener {
                Thread {
                    Mobile.netSendCancel()
                    main.post { schedulePoll(0) }
                }.start()
            }
        }
        card.addView(btn, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(10) })
    }

    private fun addDismissButton(card: LinearLayout) {
        val btn = label(activity.getString(R.string.breach_watch_dismiss), 12.5f, color(R.color.link), true).apply {
            gravity = Gravity.END
            isClickable = true
            setPadding(0, dp(8), 0, 0)
            setOnClickListener {
                Thread {
                    Mobile.netSendClearFinished()
                    main.post { schedulePoll(0) }
                }.start()
            }
        }
        card.addView(btn, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ))
    }

    private fun translateStateError(state: String, error: String): String {
        if (error.isNotBlank()) return error
        return when (state) {
            "rejected" -> activity.getString(R.string.netsend_rejected_by_peer)
            "declined" -> activity.getString(R.string.netsend_declined)
            "cancelled" -> activity.getString(R.string.netsend_cancelled)
            "timeout" -> activity.getString(R.string.netsend_timed_out)
            "pin_mismatch" -> activity.getString(R.string.netsend_error)
            else -> activity.getString(R.string.netsend_error)
        }
    }

    private fun formatSpeed(bytesPerSecond: Long): String {
        if (bytesPerSecond < 1024) return "$bytesPerSecond B/s"
        val kb = bytesPerSecond / 1024.0
        if (kb < 1024) return String.format(Locale.US, "%.0f KB/s", kb)
        return String.format(Locale.US, "%.1f MB/s", kb / 1024.0)
    }

    private fun formatSize(bytes: Long): String {
        if (bytes < 1024) return "$bytes B"
        val kb = bytes / 1024.0
        if (kb < 1024) return String.format(Locale.US, "%.1f KB", kb)
        val mb = kb / 1024.0
        if (mb < 1024) return String.format(Locale.US, "%.1f MB", mb)
        return String.format(Locale.US, "%.2f GB", mb / 1024.0)
    }

    private fun copyToClipboard(text: String) {
        try {
            val manager = activity.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
            manager.setPrimaryClip(ClipData.newPlainText("NetSend", text))
        } catch (_: Throwable) {
        }
    }

    private fun openSafeUrl(url: String) {
        if (!(url.startsWith("http://") || url.startsWith("https://"))) return
        try {
            activity.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
        } catch (_: Throwable) {
            Toast.makeText(activity, R.string.netsend_error, Toast.LENGTH_SHORT).show()
        }
    }

    // ------------------------------------------------------------------
    // Incoming offer PIN dialog (identical 6-digit code on both devices)
    // ------------------------------------------------------------------

    private fun handleIncoming(obj: JSONObject) {
        val incoming = obj.optJSONObject("incoming") ?: run {
            if (dialogOfferId.isNotEmpty()) dismissOfferDialog(respond = false)
            return
        }
        val state = incoming.optString("state", "")
        val id = incoming.optString("id", "")
        if (state == "waiting_accept") {
            if (id == dialogOfferId && offerDialog?.isShowing == true) return
            showOfferDialog(incoming)
        } else if (dialogOfferId.isNotEmpty() && id == dialogOfferId) {
            dismissOfferDialog(respond = false)
        }
    }

    private fun showOfferDialog(incoming: JSONObject) {
        dismissOfferDialog(respond = false)
        val id = incoming.optString("id", "")
        dialogOfferId = id
        val dialog = android.app.Dialog(activity)
        val root = FrameLayout(activity).apply { setPadding(dp(18), dp(18), dp(18), dp(18)) }
        val card = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            background = rounded(color(R.color.sheet_bg), 24, color(R.color.card_border), 1)
            setPadding(dp(20), dp(18), dp(20), dp(16))
        }
        root.addView(card, FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ))

        val kind = incoming.optString("kind", "file")
        card.addView(label(activity.getString(R.string.netsend_pin_label), 11f, color(R.color.slate), true))
        card.addView(label(activity.getString(if (kind == "text") R.string.netsend_incoming_text_title else R.string.netsend_incoming_file_title), 21f, color(R.color.navy_ink), true).apply {
            setPadding(0, dp(2), 0, 0)
        })
        card.addView(label(activity.getString(R.string.netsend_incoming_from_fmt, incoming.optString("fromName", "")), 13.5f, color(R.color.muted)).apply {
            setPadding(0, dp(2), 0, 0)
        })

        // File name + human-readable size or text length
        val desc = if (kind == "text") {
            activity.getString(R.string.netsend_incoming_text_desc_fmt, incoming.optInt("chars", 0))
        } else {
            "${incoming.optString("fileName", "")} · ${formatSize(incoming.optLong("size", 0))}"
        }
        card.addView(label(desc, 14.5f, color(R.color.navy_ink), true).apply {
            setPadding(0, dp(8), 0, 0)
        })

        addPinBlock(card, incoming.optString("pin", ""))
        card.addView(label(activity.getString(R.string.netsend_pin_match), 12.5f, color(R.color.muted)).apply {
            setPadding(0, dp(8), 0, 0)
        })
        card.addView(label(activity.getString(R.string.netsend_no_bytes_note), 12.5f, color(R.color.note_ink), true).apply {
            setBackgroundResource(R.drawable.bg_note_mint)
            setPadding(dp(10), dp(8), dp(10), dp(8))
        }, LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { topMargin = dp(8) })

        val expiresAt = incoming.optLong("expiresAt", 0)
        val remaining = if (expiresAt > 0) ((expiresAt - System.currentTimeMillis()) / 1000).coerceAtLeast(0).toInt() else 60
        card.addView(label(activity.getString(R.string.netsend_timeout_hint_fmt, remaining), 12f, color(R.color.muted)).apply {
            setPadding(0, dp(8), 0, 0)
        })

        val buttons = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(12), 0, 0)
        }
        val reject = label(activity.getString(R.string.netsend_reject), 15.5f, color(R.color.protect_fail), true).apply {
            gravity = Gravity.CENTER
            setBackground(rounded(color(R.color.input_bg), 14, color(R.color.protect_fail), 1))
            isClickable = true
            isFocusable = true
            setOnClickListener {
                answerOffer(false)
            }
        }
        val accept = label(activity.getString(R.string.netsend_accept), 15.5f, color(R.color.cta_text), true).apply {
            gravity = Gravity.CENTER
            setBackgroundResource(R.drawable.bg_navy_button)
            isClickable = true
            isFocusable = true
            setOnClickListener {
                answerOffer(true)
            }
        }
        buttons.addView(reject, LinearLayout.LayoutParams(0, dp(50), 1f).apply { marginEnd = dp(5) })
        buttons.addView(accept, LinearLayout.LayoutParams(0, dp(50), 1f).apply { marginStart = dp(5) })
        card.addView(buttons)

        dialog.requestWindowFeature(android.view.Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCancelable(false)
        dialog.setCanceledOnTouchOutside(false)
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(android.graphics.drawable.ColorDrawable(android.graphics.Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            setGravity(Gravity.CENTER)
        }
        offerDialog = dialog
    }

    private fun answerOffer(accept: Boolean) {
        activity.haptic(container)
        dialogOfferId = ""
        val dialog = offerDialog
        offerDialog = null
        try {
            dialog?.dismiss()
        } catch (_: Throwable) {
        }
        Thread {
            Mobile.netSendRespond(accept)
            main.post { if (visible) schedulePoll(0) }
        }.start()
    }

    private fun dismissOfferDialog(respond: Boolean) {
        val dialog = offerDialog ?: return
        val shouldRespond = respond && dialogOfferId.isNotEmpty()
        offerDialog = null
        dialogOfferId = ""
        try {
            dialog.dismiss()
        } catch (_: Throwable) {
        }
        if (shouldRespond) {
            Thread { Mobile.netSendRespond(false) }.start()
        }
    }
}

