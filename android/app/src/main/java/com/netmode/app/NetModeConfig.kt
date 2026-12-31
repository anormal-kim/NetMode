package com.netmode.app

import android.content.Context
import android.content.SharedPreferences
import java.net.URI

/**
 * Persistent app settings, stored on this device only (SharedPreferences).
 * Nothing here is logged or sent anywhere.
 *
 * Defaults mirror the Go core (core/config.go) and the desktop app.
 */
class NetModeConfig(context: Context) {

    private val prefs: SharedPreferences =
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    var mode: String
        get() = normalizeMode(prefs.getString(KEY_MODE, MODE_DOH))
        set(value) = prefs.edit().putString(KEY_MODE, normalizeMode(value)).apply()

    var themeMode: String
        get() = normalizeThemeMode(prefs.getString(KEY_THEME_MODE, THEME_LIGHT))
        set(value) = prefs.edit().putString(KEY_THEME_MODE, normalizeThemeMode(value)).apply()

    var dohUrl: String
        get() = prefs.getString(KEY_DOH_URL, DEFAULT_DOH_URL)?.takeIf { it.isNotBlank() } ?: DEFAULT_DOH_URL
        set(value) = prefs.edit().putString(KEY_DOH_URL, value.trim()).apply()

    var splitSize: Int
        get() = prefs.getInt(KEY_SPLIT_SIZE, DEFAULT_SPLIT_SIZE).coerceIn(MIN_SPLIT_SIZE, MAX_SPLIT_SIZE)
        set(value) = prefs.edit().putInt(KEY_SPLIT_SIZE, value.coerceIn(MIN_SPLIT_SIZE, MAX_SPLIT_SIZE)).apply()

    var splitDelayMs: Int
        get() = prefs.getInt(KEY_SPLIT_DELAY_MS, DEFAULT_SPLIT_DELAY_MS).coerceIn(MIN_SPLIT_DELAY_MS, MAX_SPLIT_DELAY_MS)
        set(value) = prefs.edit().putInt(KEY_SPLIT_DELAY_MS, value.coerceIn(MIN_SPLIT_DELAY_MS, MAX_SPLIT_DELAY_MS)).apply()

    var proxyPort: Int
        get() = prefs.getInt(KEY_PROXY_PORT, DEFAULT_PORT).let { if (it in MIN_PORT..MAX_PORT) it else DEFAULT_PORT }
        set(value) = prefs.edit().putInt(KEY_PROXY_PORT, value.coerceIn(MIN_PORT, MAX_PORT)).apply()

    var autoUpdateCheck: Boolean
        get() = prefs.getBoolean(KEY_AUTO_UPDATE_CHECK, true)
        set(value) = prefs.edit().putBoolean(KEY_AUTO_UPDATE_CHECK, value).apply()

    /**
     * True routes all device traffic through NetMode's full-device TUN engine
     * (default). False keeps the system HTTP proxy fallback.
     */
    var tunnelMode: Boolean
        get() = prefs.getBoolean(KEY_TUNNEL_MODE, true)
        set(value) = prefs.edit().putBoolean(KEY_TUNNEL_MODE, value).apply()

    /**
     * Real-time DNS switching: when ON, every lookup races the built-in DoH
     * resolvers (Cloudflare, Google, Quad9) and uses the fastest one.
     * They can be watched switching live in Advanced options. When OFF, the
     * pinned [dohUrl] is used (Cloudflare by default, editable).
     */
    var autoDnsSwitch: Boolean
        get() = prefs.getBoolean(KEY_AUTO_DNS_SWITCH, true)
        set(value) = prefs.edit().putBoolean(KEY_AUTO_DNS_SWITCH, value).apply()

    /**
     * Randomized TLS ClientHello split pattern in split mode: cut points,
     * chunk count and a small timing jitter vary per connection.
     */
    var randomSplitPattern: Boolean
        get() = prefs.getBoolean(KEY_RANDOM_SPLIT_PATTERN, true)
        set(value) = prefs.edit().putBoolean(KEY_RANDOM_SPLIT_PATTERN, value).apply()

    /**
     * Built-in ad, tracker, malware and scam domain blocking (ShadowWhisperer
     * blocklist, Unlicense / public domain). On by default.
     */
    var adBlockEnabled: Boolean
        get() = prefs.getBoolean(KEY_AD_BLOCK_ENABLED, true)
        set(value) = prefs.edit().putBoolean(KEY_AD_BLOCK_ENABLED, value).apply()

    /** Built-in blocklist category: Ads (ShadowWhisperer Ads, Unlicense). On by default. */
    var adBlockAds: Boolean
        get() = prefs.getBoolean(KEY_AD_BLOCK_ADS, true)
        set(value) = prefs.edit().putBoolean(KEY_AD_BLOCK_ADS, value).apply()

    /** Built-in blocklist category: Tracking (ShadowWhisperer Tracking, Unlicense). On by default. */
    var adBlockTracking: Boolean
        get() = prefs.getBoolean(KEY_AD_BLOCK_TRACKING, true)
        set(value) = prefs.edit().putBoolean(KEY_AD_BLOCK_TRACKING, value).apply()

    /** Built-in blocklist category: Malware/Scam (ShadowWhisperer Malware + Scam, Unlicense). On by default. */
    var adBlockMalware: Boolean
        get() = prefs.getBoolean(KEY_AD_BLOCK_MALWARE, true)
        set(value) = prefs.edit().putBoolean(KEY_AD_BLOCK_MALWARE, value).apply()

    /**
     * My Blocklist (custom user denylist): normalized domains to block on top
     * of the built-in categories. Subdomains are blocked too. Stored on this
     * device only.
     */
    var customBlocklist: Set<String>
        get() = (prefs.getStringSet(KEY_CUSTOM_BLOCKLIST, null) ?: emptySet())
            .mapNotNull { normalizeAllowDomain(it) }
            .toSortedSet()
        set(value) = prefs.edit()
            .putStringSet(
                KEY_CUSTOM_BLOCKLIST,
                value.mapNotNull { normalizeAllowDomain(it) }.toSortedSet()
            )
            .apply()

    /** Adds one domain to My Blocklist. Returns true when the list changed. */
    fun addCustomBlock(domain: String): Boolean {
        val normalized = normalizeAllowDomain(domain) ?: return false
        val current = customBlocklist.toMutableSet()
        if (current.any { coversAllowDomain(it, normalized) }) return false
        current.removeAll { coversAllowDomain(normalized, it) }
        current.add(normalized)
        customBlocklist = current
        return true
    }

    /** Removes one domain from My Blocklist. Returns true when an entry was removed. */
    fun removeCustomBlock(domain: String): Boolean {
        val normalized = normalizeAllowDomain(domain) ?: return false
        val current = customBlocklist.toMutableSet()
        if (!current.remove(normalized)) return false
        customBlocklist = current
        return true
    }

    /**
     * App language: "system" follows the device language, otherwise an
     * explicit two-letter tag ("en", "ko", "ja"). Chosen during the first
     * launch onboarding step and changeable in Advanced options.
     */
    var appLanguage: String
        get() = normalizeLanguage(prefs.getString(KEY_APP_LANGUAGE, LANGUAGE_SYSTEM))
        set(value) = prefs.edit().putString(KEY_APP_LANGUAGE, normalizeLanguage(value)).apply()

    /**
     * Ad-block exceptions ("Allowed sites"): normalized domains that the
     * built-in ad/tracker blocklist must never block. A subdomain of a listed
     * domain is always allowed too. Stored on this device only.
     */
    var adBlockAllowlist: Set<String>
        get() = (prefs.getStringSet(KEY_AD_BLOCK_ALLOWLIST, null) ?: emptySet())
            .mapNotNull { normalizeAllowDomain(it) }
            .toSortedSet()
        set(value) = prefs.edit()
            .putStringSet(
                KEY_AD_BLOCK_ALLOWLIST,
                value.mapNotNull { normalizeAllowDomain(it) }.toSortedSet()
            )
            .apply()

    /**
     * Adds one allowlist domain ("example.com" or "https://example.com/x").
     * Returns true when the list changed. Entries already covered by a parent
     * entry are ignored, and a new parent entry replaces covered children.
     */
    fun addAdBlockAllow(domain: String): Boolean {
        val normalized = normalizeAllowDomain(domain) ?: return false
        val current = adBlockAllowlist.toMutableSet()
        if (current.any { coversAllowDomain(it, normalized) }) return false
        current.removeAll { coversAllowDomain(normalized, it) }
        current.add(normalized)
        adBlockAllowlist = current
        return true
    }

    /** Removes one allowlist domain. Returns true when an entry was removed. */
    fun removeAdBlockAllow(domain: String): Boolean {
        val normalized = normalizeAllowDomain(domain) ?: return false
        val current = adBlockAllowlist.toMutableSet()
        if (!current.remove(normalized)) return false
        adBlockAllowlist = current
        return true
    }

    /** True when [host] equals [parent] or is a subdomain of it. */
    fun coversAllowDomain(parent: String, host: String): Boolean =
        host == parent || host.endsWith(".$parent")

    var welcomeCompleted: Boolean
        get() = prefs.getBoolean(KEY_WELCOME_COMPLETED, false)
        set(value) = prefs.edit().putBoolean(KEY_WELCOME_COMPLETED, value).apply()

    /**
     * Package names of apps that bypass the VPN (per-app split tunneling).
     * Stored on this device only. Always returns a fresh, mutable-safe copy
     * because SharedPreferences.getStringSet exposes its internal set.
     */
    var bypassedPackages: Set<String>
        get() = prefs.getStringSet(KEY_BYPASSED_PACKAGES, null)
            ?.filterTo(LinkedHashSet()) { !it.isNullOrBlank() }
            ?: emptySet()
        set(value) = prefs.edit()
            .putStringSet(KEY_BYPASSED_PACKAGES, value.filter { it.isNotBlank() }.toSet())
            .apply()

    companion object {
        const val MODE_DOH = "doh"
        const val MODE_SPLIT = "split"
        const val MODE_ECH = "ech"

        const val THEME_LIGHT = "light"
        const val THEME_DARK = "dark"
        const val THEME_SYSTEM = "system"

        const val LANGUAGE_SYSTEM = "system"
        const val LANGUAGE_EN = "en"
        const val LANGUAGE_KO = "ko"
        const val LANGUAGE_JA = "ja"
        const val PREFS_NAME = "netmode_settings"
        const val KEY_APP_LANGUAGE = "app_language"

        const val MIN_SPLIT_SIZE = 2
        const val MAX_SPLIT_SIZE = 64
        const val DEFAULT_SPLIT_SIZE = 2

        const val MIN_SPLIT_DELAY_MS = 0
        const val MAX_SPLIT_DELAY_MS = 1000
        const val DEFAULT_SPLIT_DELAY_MS = 1

        const val MIN_PORT = 1024
        const val MAX_PORT = 65535
        const val DEFAULT_PORT = 8080

        const val DEFAULT_DOH_URL = "https://cloudflare-dns.com/dns-query"

        private const val KEY_MODE = "mode"
        private const val KEY_THEME_MODE = "theme_mode"
        private const val KEY_DOH_URL = "doh_url"
        private const val KEY_SPLIT_SIZE = "split_size"
        private const val KEY_SPLIT_DELAY_MS = "split_delay_ms"
        private const val KEY_PROXY_PORT = "proxy_port"
        private const val KEY_WELCOME_COMPLETED = "welcome_completed"
        private const val KEY_AUTO_UPDATE_CHECK = "auto_update_check"
        private const val KEY_TUNNEL_MODE = "tunnel_mode"
        private const val KEY_BYPASSED_PACKAGES = "bypassed_packages"
        private const val KEY_AUTO_DNS_SWITCH = "auto_dns_switch"
        private const val KEY_RANDOM_SPLIT_PATTERN = "random_split_pattern"
        private const val KEY_AD_BLOCK_ENABLED = "ad_block_enabled"
        private const val KEY_AD_BLOCK_ADS = "ad_block_ads"
        private const val KEY_AD_BLOCK_TRACKING = "ad_block_tracking"
        private const val KEY_AD_BLOCK_MALWARE = "ad_block_malware"
        private const val KEY_AD_BLOCK_ALLOWLIST = "ad_block_allowlist"
        private const val KEY_CUSTOM_BLOCKLIST = "ad_block_custom_blocklist"

        fun normalizeMode(raw: String?): String = when (raw?.lowercase()) {
            MODE_SPLIT -> MODE_SPLIT
            MODE_ECH -> MODE_ECH
            else -> MODE_DOH
        }

        fun normalizeThemeMode(raw: String?): String = when (raw?.lowercase()) {
            THEME_DARK -> THEME_DARK
            THEME_SYSTEM -> THEME_SYSTEM
            else -> THEME_LIGHT
        }

        fun normalizeLanguage(raw: String?): String = when (raw?.lowercase()) {
            LANGUAGE_EN -> LANGUAGE_EN
            LANGUAGE_KO -> LANGUAGE_KO
            LANGUAGE_JA -> LANGUAGE_JA
            else -> LANGUAGE_SYSTEM
        }

        fun modeLabel(mode: String): String = when (normalizeMode(mode)) {
            MODE_SPLIT -> "SNI Split"
            MODE_ECH -> "ECH"
            else -> "DoH"
        }

        /** A DoH URL must be http(s) with a host, like core.Config.Validate. */
        fun isValidDoHUrl(raw: String): Boolean {
            return try {
                val uri = URI(raw)
                val scheme = uri.scheme?.lowercase()
                (scheme == "http" || scheme == "https") && !uri.host.isNullOrBlank()
            } catch (_: Exception) {
                false
            }
        }

        private val ALLOW_LABEL = Regex("^[a-z0-9_-]{1,63}$")
        private val IPV4_LIKE = Regex("^[0-9.]+$")

        /**
         * Mirrors core.NormalizeAllowDomain: lowercases, strips a scheme, path,
         * port and leading "*."/"." and returns the canonical host, or null
         * when the input is not a usable domain name.
         */
        fun normalizeAllowDomain(raw: String?): String? {
            var s = raw?.trim()?.lowercase() ?: return null
            if (s.isEmpty()) return null
            if (s.contains("://")) {
                s = try {
                    URI(s).host?.lowercase() ?: return null
                } catch (_: Exception) {
                    return null
                }
            }
            val cut = s.indexOfAny(charArrayOf('/', '?', '#'))
            if (cut >= 0) s = s.substring(0, cut)
            val colon = s.lastIndexOf(':')
            if (colon >= 0 && s.indexOf(':') == colon && colon + 1 < s.length && s.substring(colon + 1).all { it.isDigit() }) {
                s = s.substring(0, colon)
            }
            if (s.startsWith("*.")) s = s.substring(2)
            s = s.trimStart('.').trim('[', ']').trimEnd('.')
            if (s.isEmpty() || s.length > 253) return null
            if (IPV4_LIKE.matches(s)) return null
            if (s.contains("..")) return null
            val labels = s.split('.')
            if (labels.size < 2) return null
            if (labels.any { !ALLOW_LABEL.matches(it) }) return null
            return s
        }
    }
}
