package com.bulgaaw.crossaver.data

import android.content.Context
import android.os.Build
import com.bulgaaw.crossaver.model.ConfiguredEmulator
import com.bulgaaw.crossaver.model.ModelJson
import com.bulgaaw.crossaver.model.SyncReport

data class AppConfig(
    val serverUrl: String,
    val token: String,
    val deviceName: String,
    val emulators: List<ConfiguredEmulator>,
    val autoSyncEnabled: Boolean,
    val autoSyncMinutes: Long,
) {
    val isPaired: Boolean get() = token.isNotBlank()
}

class AppConfigStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun load(): AppConfig {
        val defaultName = Build.MODEL?.takeIf { it.isNotBlank() } ?: "Android"
        return AppConfig(
            serverUrl = prefs.getString(KEY_SERVER, null) ?: CoreBridge.defaultServer(),
            token = prefs.getString(KEY_TOKEN, "") ?: "",
            deviceName = prefs.getString(KEY_DEVICE_NAME, null) ?: defaultName,
            emulators = ModelJson.parseConfiguredEmulators(prefs.getString(KEY_EMULATORS, "") ?: ""),
            autoSyncEnabled = prefs.getBoolean(KEY_AUTO_SYNC, false),
            autoSyncMinutes = prefs.getLong(KEY_AUTO_SYNC_MINUTES, 30L).coerceAtLeast(15L),
        )
    }

    fun savePairing(serverUrl: String, deviceName: String, token: String) {
        prefs.edit()
            .putString(KEY_SERVER, serverUrl.trim().trimEnd('/'))
            .putString(KEY_DEVICE_NAME, deviceName.trim())
            .putString(KEY_TOKEN, token.trim())
            .apply()
    }

    fun clearPairing() {
        prefs.edit()
            .remove(KEY_TOKEN)
            .remove(KEY_LAST_REPORT)
            .apply()
    }

    fun saveEmulators(emulators: List<ConfiguredEmulator>) {
        prefs.edit()
            .putString(KEY_EMULATORS, ModelJson.encodeConfiguredEmulators(emulators))
            .apply()
    }

    fun saveAutoSync(enabled: Boolean, minutes: Long) {
        prefs.edit()
            .putBoolean(KEY_AUTO_SYNC, enabled)
            .putLong(KEY_AUTO_SYNC_MINUTES, minutes.coerceAtLeast(15L))
            .apply()
    }

    fun saveLastReportRaw(rawJson: String) {
        prefs.edit().putString(KEY_LAST_REPORT, rawJson).apply()
    }

    fun loadLastReport(): SyncReport? {
        val raw = prefs.getString(KEY_LAST_REPORT, null) ?: return null
        return try {
            ModelJson.parseSyncReport(raw)
        } catch (_: Exception) {
            null
        }
    }

    companion object {
        private const val PREFS_NAME = "crossaver_config"
        private const val KEY_SERVER = "server_url"
        private const val KEY_TOKEN = "device_token"
        private const val KEY_DEVICE_NAME = "device_name"
        private const val KEY_EMULATORS = "emulators_json"
        private const val KEY_AUTO_SYNC = "auto_sync_enabled"
        private const val KEY_AUTO_SYNC_MINUTES = "auto_sync_minutes"
        private const val KEY_LAST_REPORT = "last_sync_report"
    }
}
