package com.netmode.app

import android.app.Dialog
import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.graphics.drawable.Drawable
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.text.Editable
import android.text.TextWatcher
import android.view.Gravity
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.WindowManager
import android.widget.CheckBox
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import androidx.appcompat.widget.SwitchCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.updatePadding
import java.util.Locale
import java.util.concurrent.Executors

/**
 * "Bypass apps" picker (per-app split tunneling).
 *
 * Lists launchable installed apps (queried through the manifest `<queries>`
 * MAIN/LAUNCHER intent filter, so no QUERY_ALL_PACKAGES permission is needed),
 * lets the user search by label or package name, optionally reveal system apps,
 * and toggle which apps skip NetMode entirely. Selected package names are saved
 * in SharedPreferences and applied by NetModeVpnService on the next connect.
 *
 * The list is sorted with bypassed apps first, then alphabetically. The order
 * is refreshed when the list is rebuilt (open, search change, system toggle,
 * Clear all) so rows do not jump around under the user's finger while tapping.
 */
class BypassAppsDialog(
    private val activity: MainActivity,
    private val config: NetModeConfig,
    private val onFinished: (changed: Boolean) -> Unit
) {

    private data class InstalledApp(
        val label: String,
        val packageName: String,
        val icon: Drawable,
        val isSystem: Boolean
    )

    private val dialog = Dialog(activity)
    private val main = Handler(Looper.getMainLooper())
    private val loader = Executors.newSingleThreadExecutor { runnable ->
        Thread(runnable, "netmode-app-list").apply { isDaemon = true }
    }

    private lateinit var root: View
    private lateinit var etSearch: EditText
    private lateinit var switchSystem: SwitchCompat
    private lateinit var tvCount: TextView
    private lateinit var listContainer: LinearLayout
    private lateinit var btnClearAll: TextView
    private lateinit var btnDone: TextView

    private var allApps: List<InstalledApp>? = null
    private val selected: MutableSet<String> = config.bypassedPackages.toMutableSet()
    private var finished = false

    fun show() {
        root = LayoutInflater.from(activity).inflate(R.layout.dialog_bypass_apps, null)
        etSearch = root.findViewById(R.id.etBypassSearch)
        switchSystem = root.findViewById(R.id.switchShowSystem)
        tvCount = root.findViewById(R.id.tvBypassCount)
        listContainer = root.findViewById(R.id.bypassListContainer)
        btnClearAll = root.findViewById(R.id.btnBypassClearAll)
        btnDone = root.findViewById(R.id.btnBypassDone)

        applyInsets()
        setUpListeners()

        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCanceledOnTouchOutside(true)
        dialog.setOnDismissListener {
            // Dismissed without Done (Back or outside tap): changes are discarded.
            loader.shutdownNow()
        }
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
            setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)
        }
        updateCount()
        loadApps()
    }

    private fun applyInsets() {
        val density = activity.resources.displayMetrics.density
        val base = (14 * density).toInt()
        ViewCompat.setOnApplyWindowInsetsListener(root) { view, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars())
            val ime = insets.getInsets(WindowInsetsCompat.Type.ime())
            view.updatePadding(
                left = base,
                top = base + bars.top,
                right = base,
                bottom = base + maxOf(bars.bottom, ime.bottom)
            )
            insets
        }
    }

    private fun setUpListeners() {
        etSearch.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) {
                if (allApps != null) rebuild()
            }
        })
        switchSystem.setOnCheckedChangeListener { _, _ ->
            if (allApps != null) rebuild()
        }
        btnClearAll.setOnClickListener {
            selected.clear()
            rebuild()
            updateCount()
        }
        btnDone.setOnClickListener { finishWithChanges() }
    }

    private fun loadApps() {
        showMessage(activity.getString(R.string.bypass_loading))
        val appContext = activity.applicationContext
        loader.execute {
            val apps = try {
                queryInstalledApps(appContext)
            } catch (_: Throwable) {
                emptyList()
            }
            main.post {
                if (dialog.isShowing && !finished) {
                    allApps = apps
                    rebuild()
                }
            }
        }
    }

    /** Launchable apps visible through the manifest `<queries>` MAIN/LAUNCHER filter. */
    private fun queryInstalledApps(context: Context): List<InstalledApp> {
        val pm = context.packageManager
        val intent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        val resolved: List<ResolveInfo> = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            pm.queryIntentActivities(intent, PackageManager.ResolveInfoFlags.of(0))
        } else {
            @Suppress("DEPRECATION")
            pm.queryIntentActivities(intent, 0)
        }
        val self = context.packageName
        val seen = HashSet<String>()
        val out = ArrayList<InstalledApp>()
        for (info in resolved) {
            val activityInfo = info.activityInfo ?: continue
            val pkg = activityInfo.packageName ?: continue
            // NetMode is always excluded from its own VPN, so it is never listed.
            if (pkg == self || !seen.add(pkg)) continue
            val label = try {
                info.loadLabel(pm).toString().trim()
            } catch (_: Throwable) {
                ""
            }
            val icon = try {
                info.loadIcon(pm)
            } catch (_: Throwable) {
                pm.defaultActivityIcon
            }
            val isSystem = ((activityInfo.applicationInfo?.flags ?: 0) and ApplicationInfo.FLAG_SYSTEM) != 0
            out.add(
                InstalledApp(
                    label = label.ifEmpty { pkg },
                    packageName = pkg,
                    icon = icon,
                    isSystem = isSystem
                )
            )
        }
        return out
    }

    private fun rebuild() {
        if (!::listContainer.isInitialized) return
        val apps = allApps
        if (apps == null) {
            showMessage(activity.getString(R.string.bypass_loading))
            return
        }
        // Drop saved packages that are no longer launchable (e.g. uninstalled).
        val known = apps.mapTo(HashSet()) { it.packageName }
        selected.retainAll(known)

        val query = etSearch.text?.toString()?.trim().orEmpty()
        val showSystem = switchSystem.isChecked
        val visible = apps.asSequence()
            .filter { showSystem || !it.isSystem }
            .filter {
                query.isEmpty() ||
                    it.label.contains(query, ignoreCase = true) ||
                    it.packageName.contains(query, ignoreCase = true)
            }
            .sortedWith(
                compareBy<InstalledApp> { it.packageName !in selected }
                    .thenBy { it.label.lowercase(Locale.getDefault()) }
                    .thenBy { it.packageName }
            )
            .toList()

        listContainer.removeAllViews()
        if (visible.isEmpty()) {
            showMessage(
                activity.getString(
                    if (apps.isEmpty()) R.string.bypass_empty_none else R.string.bypass_empty_filtered
                )
            )
            updateCount()
            return
        }

        val inflater = LayoutInflater.from(activity)
        for (app in visible) {
            val row = inflater.inflate(R.layout.item_bypass_app, listContainer, false)
            row.findViewById<ImageView>(R.id.ivAppIcon).setImageDrawable(app.icon)
            row.findViewById<TextView>(R.id.tvAppLabel).text = app.label
            row.findViewById<TextView>(R.id.tvAppPackage).text = app.packageName
            val check = row.findViewById<CheckBox>(R.id.cbApp)
            check.isChecked = app.packageName in selected
            row.setOnClickListener {
                if (selected.contains(app.packageName)) {
                    selected.remove(app.packageName)
                } else {
                    selected.add(app.packageName)
                }
                check.isChecked = app.packageName in selected
                updateCount()
            }
            listContainer.addView(row)
        }
        updateCount()
    }

    private fun showMessage(message: String) {
        if (!::listContainer.isInitialized) return
        listContainer.removeAllViews()
        val tv = TextView(activity)
        tv.text = message
        tv.setTextColor(activity.getColor(R.color.muted))
        tv.textSize = 14.5f
        tv.gravity = Gravity.CENTER
        val pad = (32 * activity.resources.displayMetrics.density).toInt()
        tv.setPadding(0, pad, 0, pad)
        listContainer.addView(tv)
    }

    private fun updateCount() {
        tvCount.text = activity.getString(R.string.bypass_selected_count_fmt, selected.size)
        val hasSelection = selected.isNotEmpty()
        btnClearAll.isEnabled = hasSelection
        btnClearAll.alpha = if (hasSelection) 1f else 0.45f
    }

    private fun finishWithChanges() {
        if (finished) return
        finished = true
        val newSet = selected.toSet()
        val changed = newSet != config.bypassedPackages
        if (changed) config.bypassedPackages = newSet
        dialog.dismiss()
        onFinished(changed)
    }
}
