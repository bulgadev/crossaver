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
) {
    val isPaired: Boolean get() = token.isNotBlank()
}

class AppConfigStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun load(): AppConfig {
        val defaultName = Build.MODEL?.takeIf { it.isNotBlank() } ?: "Android"
        return AppConfig(
            serverUrl = prefs.getString(KEY_SERVER, null) ?: CoreBridge.defaultServer(),
            token = loadToken(),
            deviceName = prefs.getString(KEY_DEVICE_NAME, null) ?: defaultName,
            emulators = ModelJson.parseConfiguredEmulators(prefs.getString(KEY_EMULATORS, "") ?: ""),
        )
    }

    private fun loadToken(): String {
        val encrypted = prefs.getString(KEY_TOKEN_ENC, null)
        if (encrypted != null) {
            val token = TokenCipher.decrypt(encrypted)
            if (token == null) {
                // The keystore key is gone or invalidated, so this device has to pair again.
                prefs.edit().remove(KEY_TOKEN_ENC).apply()
                TokenCipher.reset()
            }
            return token.orEmpty()
        }

        // Older versions stored the token in plaintext. Encrypt it and drop the plaintext copy.
        val legacy = prefs.getString(KEY_LEGACY_TOKEN, null)?.takeIf { it.isNotBlank() } ?: return ""
        runCatching { TokenCipher.encrypt(legacy) }.onSuccess { sealed ->
            prefs.edit()
                .putString(KEY_TOKEN_ENC, sealed)
                .remove(KEY_LEGACY_TOKEN)
                .apply()
        }
        return legacy
    }

    fun savePairing(serverUrl: String, deviceName: String, token: String) {
        prefs.edit()
            .putString(KEY_SERVER, serverUrl.trim().trimEnd('/'))
            .putString(KEY_DEVICE_NAME, deviceName.trim())
            .putString(KEY_TOKEN_ENC, TokenCipher.encrypt(token.trim()))
            .remove(KEY_LEGACY_TOKEN)
            .apply()
    }

    fun clearPairing() {
        prefs.edit()
            .remove(KEY_TOKEN_ENC)
            .remove(KEY_LEGACY_TOKEN)
            .remove(KEY_LAST_REPORT)
            .apply()
    }

    fun saveEmulators(emulators: List<ConfiguredEmulator>) {
        prefs.edit()
            .putString(KEY_EMULATORS, ModelJson.encodeConfiguredEmulators(emulators))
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
        private const val KEY_TOKEN_ENC = "device_token_enc"
        private const val KEY_LEGACY_TOKEN = "device_token"
        private const val KEY_DEVICE_NAME = "device_name"
        private const val KEY_EMULATORS = "emulators_json"
        private const val KEY_LAST_REPORT = "last_sync_report"
    }
}
