package com.bulgaaw.crossaver.ui

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.bulgaaw.crossaver.data.AppConfig
import com.bulgaaw.crossaver.data.AppConfigStore
import com.bulgaaw.crossaver.data.CoreBridge
import com.bulgaaw.crossaver.model.ConfiguredEmulator
import com.bulgaaw.crossaver.model.EmulatorSpec
import com.bulgaaw.crossaver.model.PairStart
import com.bulgaaw.crossaver.model.ProbeResult
import com.bulgaaw.crossaver.model.SyncReport
import com.bulgaaw.crossaver.model.needFileAccess
import com.bulgaaw.crossaver.util.StorageHelper
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class MainUiState(
    val config: AppConfig,
    val specs: List<EmulatorSpec> = emptyList(),
    val hasStorageAccess: Boolean = false,
    val rootAvailable: Boolean = false,
    val pairing: PairStart? = null,
    val pairingBusy: Boolean = false,
    val pairingError: String? = null,
    val syncing: Boolean = false,
    val syncError: String? = null,
    val lastReport: SyncReport? = null,
    val probing: Boolean = false,
    val probeResult: ProbeResult? = null,
    val probeError: String? = null,
    val bannerMessage: String? = null,
) {
    /** File access is missing for an emulator folder that needs it. */
    val fileAccessMissing: Boolean get() = !hasStorageAccess && config.emulators.needFileAccess()
}

class MainViewModel(application: Application) : AndroidViewModel(application) {
    private val store = AppConfigStore(application)
    private var pollJob: Job? = null
    private var activePairingServer: String = ""
    private var activePairingDeviceName: String = ""

    private val _state = MutableStateFlow(
        MainUiState(
            config = store.load(),
            specs = runCatching { CoreBridge.supportedEmulators() }.getOrDefault(emptyList()),
            hasStorageAccess = StorageHelper.hasStorageAccess(application),
            rootAvailable = runCatching { CoreBridge.rootAvailable() }.getOrDefault(false),
            lastReport = store.loadLastReport(),
        ),
    )
    val state: StateFlow<MainUiState> = _state.asStateFlow()

    fun refreshPermissionsAndReport() {
        val ctx = getApplication<Application>()
        _state.update {
            it.copy(
                hasStorageAccess = StorageHelper.hasStorageAccess(ctx),
                rootAvailable = runCatching { CoreBridge.rootAvailable() }.getOrDefault(it.rootAvailable),
                lastReport = store.loadLastReport() ?: it.lastReport,
            )
        }
    }

    fun clearBanner() {
        _state.update { it.copy(bannerMessage = null) }
    }

    fun startPairing(serverUrl: String, deviceName: String, onOpenLink: (String) -> Unit) {
        val cleanServer = serverUrl.trim().trimEnd('/').ifEmpty { CoreBridge.defaultServer() }
        val cleanName = deviceName.trim().ifEmpty { "Android" }

        pollJob?.cancel()
        activePairingServer = cleanServer
        activePairingDeviceName = cleanName
        _state.update { it.copy(pairingBusy = true, pairingError = null) }

        viewModelScope.launch {
            try {
                val start = CoreBridge.startPairing(cleanServer, cleanName)
                _state.update {
                    it.copy(
                        pairing = start,
                        pairingBusy = false,
                        pairingError = null,
                    )
                }
                if (start.linkUrl.isNotBlank()) {
                    onOpenLink(start.linkUrl)
                }
                beginPolling(cleanServer, cleanName, start)
            } catch (e: Exception) {
                _state.update {
                    it.copy(
                        pairingBusy = false,
                        pairingError = e.message ?: "Could not connect to server",
                    )
                }
            }
        }
    }

    fun onReturnedFromPairingDeepLink() {
        val current = _state.value.pairing ?: return
        val server = activePairingServer.ifBlank { _state.value.config.serverUrl }
        val name = activePairingDeviceName.ifBlank { _state.value.config.deviceName }
        viewModelScope.launch {
            tryPollOnce(server, name, current)
        }
    }

    fun cancelPairing() {
        pollJob?.cancel()
        pollJob = null
        _state.update { it.copy(pairing = null, pairingBusy = false, pairingError = null) }
    }

    private fun beginPolling(serverUrl: String, deviceName: String, start: PairStart) {
        pollJob?.cancel()
        pollJob = viewModelScope.launch {
            val intervalMs = (start.interval.coerceAtLeast(2)) * 1000L
            val deadline = System.currentTimeMillis() + start.expiresIn * 1000L
            while (System.currentTimeMillis() < deadline) {
                delay(intervalMs)
                if (tryPollOnce(serverUrl, deviceName, start)) {
                    return@launch
                }
            }
            _state.update {
                it.copy(
                    pairing = null,
                    pairingError = "Pairing code expired. Start again to get a new code.",
                )
            }
        }
    }

    private suspend fun tryPollOnce(serverUrl: String, deviceName: String, start: PairStart): Boolean {
        return try {
            val poll = CoreBridge.pollPairing(serverUrl, start.pollSecret)
            if (poll.status == "approved" && poll.token.isNotBlank()) {
                store.savePairing(serverUrl, deviceName, poll.token)
                val updated = store.load()
                _state.update {
                    it.copy(
                        config = updated,
                        pairing = null,
                        pairingError = null,
                        bannerMessage = "Device linked! Add your emulators and tap Sync.",
                    )
                }
                if (_state.value.hasStorageAccess && updated.emulators.isEmpty()) {
                    autoDiscoverEmulators(silent = true)
                }
                true
            } else {
                false
            }
        } catch (e: Exception) {
            val msg = e.message.orEmpty()
            if (msg.contains("not_found") || msg.contains("404")) {
                _state.update {
                    it.copy(
                        pairing = null,
                        pairingError = "Pairing code expired or was already used.",
                    )
                }
                true
            } else {
                false
            }
        }
    }

    /** Finds emulator folders by path, and with root unless [silent], so the root manager only asks when the user tapped. */
    fun autoDiscoverEmulators(silent: Boolean = false) {
        val st = _state.value
        viewModelScope.launch {
            val byPath = if (st.hasStorageAccess) {
                runCatching { CoreBridge.discoverEmulators() }.getOrDefault(emptyList())
            } else {
                emptyList()
            }
            var rootError: String? = null
            val byRoot = if (st.rootAvailable && !silent) {
                runCatching { CoreBridge.discoverRoot() }
                    .onFailure { e -> rootError = e.message?.replaceFirstChar { c -> c.uppercase() } }
                    .getOrDefault(emptyList())
            } else {
                emptyList()
            }
            // An emulator found both ways keeps its shared-storage folder.
            val found = byPath + byRoot.filter { r -> byPath.none { it.type == r.type } }
            val existing = _state.value.config.emulators
            val existingKeys = existing.map { "${it.type}\u0000${it.path}" }.toSet()
            val added = found.filter { "${it.type}\u0000${it.path}" !in existingKeys }
                .map {
                    ConfiguredEmulator(
                        type = it.type,
                        path = it.path,
                        enabled = true,
                        label = it.path.removePrefix(ConfiguredEmulator.ROOT_PREFIX),
                    )
                }

            if (added.isNotEmpty()) {
                val merged = existing + added
                store.saveEmulators(merged)
                _state.update {
                    it.copy(
                        config = store.load(),
                        bannerMessage = "Found ${added.size} emulator folder(s).",
                    )
                }
            } else if (!silent) {
                _state.update {
                    it.copy(
                        bannerMessage = when {
                            rootError != null -> rootError
                            found.isNotEmpty() -> "All detected emulators are already added."
                            st.rootAvailable -> "No emulator folders found."
                            else -> "No emulator folders found. On a rooted phone, allow crossaver in your root manager first."
                        },
                    )
                }
            }
        }
    }

    fun probeFolder(type: String, path: String) {
        if (path.isBlank()) {
            _state.update { it.copy(probeResult = null, probeError = null) }
            return
        }
        _state.update { it.copy(probing = true, probeError = null, probeResult = null) }
        viewModelScope.launch {
            try {
                val res = CoreBridge.probeEmulator(type, path.trim())
                _state.update { it.copy(probing = false, probeResult = res, probeError = null) }
            } catch (e: Exception) {
                _state.update { it.copy(probing = false, probeResult = null, probeError = e.message) }
            }
        }
    }

    fun clearProbe() {
        _state.update { it.copy(probing = false, probeResult = null, probeError = null) }
    }

    fun addEmulator(type: String, path: String, label: String) {
        val cleanPath = path.trim()
        if (cleanPath.isBlank()) return
        val current = _state.value.config.emulators
        if (current.any { it.type == type && it.path == cleanPath }) {
            _state.update { it.copy(bannerMessage = "That emulator folder is already configured.") }
            return
        }
        val updated = current + ConfiguredEmulator(type = type, path = cleanPath, enabled = true, label = label)
        store.saveEmulators(updated)
        _state.update {
            it.copy(
                config = store.load(),
                probeResult = null,
                probeError = null,
                bannerMessage = "Emulator added.",
            )
        }
    }

    fun toggleEmulator(index: Int, enabled: Boolean) {
        val list = _state.value.config.emulators.toMutableList()
        if (index !in list.indices) return
        list[index] = list[index].copy(enabled = enabled)
        store.saveEmulators(list)
        _state.update { it.copy(config = store.load()) }
    }

    fun removeEmulator(index: Int) {
        val list = _state.value.config.emulators.toMutableList()
        if (index !in list.indices) return
        val removed = list.removeAt(index)
        if (removed.isTree && list.none { it.path == removed.path }) {
            StorageHelper.releaseTree(getApplication(), removed.path)
        }
        store.saveEmulators(list)
        _state.update { it.copy(config = store.load()) }
    }

    fun syncNow() {
        val st = _state.value
        if (st.syncing) return
        if (!st.config.isPaired) return
        if (st.fileAccessMissing) {
            _state.update { it.copy(syncError = "Grant file access first so crossaver can read emulator folders.") }
            return
        }
        if (st.config.emulators.none { it.enabled }) {
            _state.update { it.copy(syncError = "Add and enable at least one emulator before syncing.") }
            return
        }

        _state.update { it.copy(syncing = true, syncError = null) }
        viewModelScope.launch {
            try {
                val (report, raw) = CoreBridge.sync(
                    serverUrl = st.config.serverUrl,
                    token = st.config.token,
                    emulators = st.config.emulators,
                )
                store.saveLastReportRaw(raw)
                _state.update {
                    it.copy(
                        syncing = false,
                        lastReport = report,
                        syncError = report.error.ifBlank { null },
                    )
                }
            } catch (e: Exception) {
                _state.update {
                    it.copy(
                        syncing = false,
                        syncError = e.message ?: "Sync failed",
                    )
                }
            }
        }
    }

    fun unlinkDevice() {
        pollJob?.cancel()
        store.clearPairing()
        _state.update {
            it.copy(
                config = store.load(),
                lastReport = null,
                syncError = null,
                pairing = null,
                bannerMessage = "Device unlinked.",
            )
        }
    }
}
