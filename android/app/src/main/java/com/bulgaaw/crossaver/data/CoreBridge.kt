package com.bulgaaw.crossaver.data

import com.bulgaaw.crossaver.core.mobile.Mobile
import com.bulgaaw.crossaver.model.ConfiguredEmulator
import com.bulgaaw.crossaver.model.DiscoveredEmulator
import com.bulgaaw.crossaver.model.EmulatorSpec
import com.bulgaaw.crossaver.model.ModelJson
import com.bulgaaw.crossaver.model.PairPoll
import com.bulgaaw.crossaver.model.PairStart
import com.bulgaaw.crossaver.model.ProbeResult
import com.bulgaaw.crossaver.model.SyncReport
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * Typed Kotlin facade over the gomobile-compiled Go core (com.bulgaaw.crossaver.core.mobile.Mobile).
 * All network and filesystem operations run on Dispatchers.IO.
 */
object CoreBridge {
    fun defaultServer(): String = Mobile.defaultServer()

    fun supportedEmulators(): List<EmulatorSpec> =
        ModelJson.parseSpecs(Mobile.supportedEmulatorsJSON())

    suspend fun discoverEmulators(storageRoot: String = "/storage/emulated/0"): List<DiscoveredEmulator> =
        withContext(Dispatchers.IO) {
            ModelJson.parseDiscovered(Mobile.discoverEmulatorsJSON(storageRoot))
        }

    /** Whether the device is rooted. Doesn't ask the root manager. */
    fun rootAvailable(): Boolean = Mobile.rootAvailable()

    /** Looks in emulators' private folders with root. The root manager may ask first. */
    suspend fun discoverRoot(): List<DiscoveredEmulator> =
        withContext(Dispatchers.IO) {
            ModelJson.parseDiscovered(Mobile.discoverRootJSON())
        }

    suspend fun probeEmulator(type: String, path: String): ProbeResult =
        withContext(Dispatchers.IO) {
            val raw = Mobile.probeEmulator(type, path)
            ModelJson.parseProbe(raw)
        }

    suspend fun startPairing(serverUrl: String, deviceName: String): PairStart =
        withContext(Dispatchers.IO) {
            val raw = Mobile.startPairing(serverUrl, deviceName)
            ModelJson.parsePairStart(raw)
        }

    suspend fun pollPairing(serverUrl: String, pollSecret: String): PairPoll =
        withContext(Dispatchers.IO) {
            val raw = Mobile.pollPairing(serverUrl, pollSecret)
            ModelJson.parsePairPoll(raw)
        }

    suspend fun sync(
        serverUrl: String,
        token: String,
        emulators: List<ConfiguredEmulator>,
        skipTypes: List<String> = emptyList(),
    ): Pair<SyncReport, String> = withContext(Dispatchers.IO) {
        val cfg = ModelJson.encodeSyncConfig(serverUrl, token, emulators, skipTypes)
        val raw = Mobile.sync(cfg)
        ModelJson.parseSyncReport(raw) to raw
    }
}
