package com.netmode.app

import android.content.Context
import android.content.res.Configuration
import java.util.Locale

/**
 * Applies the user's saved app language to non-Activity contexts (VPN
 * service, Quick Settings tile, widget) so notifications, tiles and the home
 * screen widget follow the same language chosen in onboarding or Advanced
 * options. The Activity itself applies the same preference through
 * AppCompatDelegate.setApplicationLocales.
 */
object AppLocale {

    fun currentLanguage(context: Context): String {
        val prefs = context.getSharedPreferences(NetModeConfig.PREFS_NAME, Context.MODE_PRIVATE)
        return NetModeConfig.normalizeLanguage(
            prefs.getString(NetModeConfig.KEY_APP_LANGUAGE, NetModeConfig.LANGUAGE_SYSTEM)
        )
    }

    /** Returns a Context configured for the saved language (or base for System). */
    fun wrap(base: Context): Context {
        val lang = currentLanguage(base)
        if (lang == NetModeConfig.LANGUAGE_SYSTEM) return base
        val locale = Locale.forLanguageTag(lang)
        Locale.setDefault(locale)
        val config = Configuration(base.resources.configuration)
        config.setLocale(locale)
        return base.createConfigurationContext(config)
    }
}
