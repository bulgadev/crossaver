package com.bulgaaw.crossaver.model

import org.json.JSONArray
import org.json.JSONObject

data class EmulatorSpec(
    val type: String,
    val name: String,
    val platform: String,
    val defaultPaths: List<String>,
    val hint: String,
)

data class ConfiguredEmulator(
    val type: String,
    /** A file path, or a document tree URI picked through the system file picker. */
    val path: String,
    val enabled: Boolean = true,
    /** How the folder is shown. Empty means show [path]. */
    val label: String = "",
) {
    val isTree: Boolean get() = path.startsWith("content://")

    /** A folder in private storage, read with root ("root:/data/..."). */
    val isRoot: Boolean get() = path.startsWith(ROOT_PREFIX)

    companion object {
        const val ROOT_PREFIX = "root:"
    }
}

/** Whether a path-based emulator folder is enabled, which needs All Files Access. */
fun List<ConfiguredEmulator>.needFileAccess(): Boolean = any { it.enabled && !it.isTree && !it.isRoot }

data class DiscoveredEmulator(
    val type: String,
    val name: String,
    val platform: String,
    val path: String,
    val savesCount: Int,
)

data class ProbeProfile(
    val id: String,
    val label: String,
)

data class ProbeResult(
    val type: String,
    val path: String,
    val profiles: List<ProbeProfile>,
    val savesCount: Int,
    val games: List<String>,
)

data class PairStart(
    val code: String,
    val pollSecret: String,
    val expiresIn: Int,
    val interval: Int,
    val linkUrl: String,
)

data class PairPoll(
    val status: String,
    val token: String,
    val deviceId: Long,
)

data class SyncProfileStatus(
    val id: String,
    val label: String,
    val bound: Boolean,
    val player: String,
)

data class SyncItem(
    val emulator: String,
    val game: String,
    val profile: String,
    val action: String,
    val line: Long,
    val snapshot: Long,
    val error: String,
)

data class SyncReport(
    val syncedAt: Long,
    val results: List<SyncItem>,
    val profiles: List<SyncProfileStatus>,
    val skipped: List<String>,
    val pushed: Int,
    val pulled: Int,
    val conflicts: Int,
    val unboundProfiles: Int,
    val failed: Int,
    val error: String,
)

object ModelJson {
    fun parseSpecs(raw: String): List<EmulatorSpec> {
        val arr = JSONArray(raw)
        return List(arr.length()) { i ->
            val o = arr.getJSONObject(i)
            val dp = o.optJSONArray("default_paths")
            val paths = if (dp != null) List(dp.length()) { j -> dp.getString(j) } else emptyList()
            EmulatorSpec(
                type = o.getString("type"),
                name = o.getString("name"),
                platform = o.getString("platform"),
                defaultPaths = paths,
                hint = o.optString("hint", ""),
            )
        }
    }

    fun parseDiscovered(raw: String): List<DiscoveredEmulator> {
        val arr = JSONArray(raw)
        return List(arr.length()) { i ->
            val o = arr.getJSONObject(i)
            DiscoveredEmulator(
                type = o.getString("type"),
                name = o.getString("name"),
                platform = o.getString("platform"),
                path = o.getString("path"),
                savesCount = o.optInt("saves_count", 0),
            )
        }
    }

    fun parseProbe(raw: String): ProbeResult {
        val o = JSONObject(raw)
        val pArr = o.optJSONArray("profiles")
        val profiles = if (pArr != null) {
            List(pArr.length()) { i ->
                val p = pArr.getJSONObject(i)
                ProbeProfile(id = p.getString("id"), label = p.optString("label", ""))
            }
        } else {
            emptyList()
        }
        val gArr = o.optJSONArray("games")
        val games = if (gArr != null) List(gArr.length()) { i -> gArr.getString(i) } else emptyList()
        return ProbeResult(
            type = o.getString("type"),
            path = o.getString("path"),
            profiles = profiles,
            savesCount = o.optInt("saves_count", 0),
            games = games,
        )
    }

    fun parsePairStart(raw: String): PairStart {
        val o = JSONObject(raw)
        return PairStart(
            code = o.getString("code"),
            pollSecret = o.getString("poll_secret"),
            expiresIn = o.optInt("expires_in", 600),
            interval = o.optInt("interval", 3),
            linkUrl = o.optString("link_url", ""),
        )
    }

    fun parsePairPoll(raw: String): PairPoll {
        val o = JSONObject(raw)
        return PairPoll(
            status = o.getString("status"),
            token = o.optString("token", ""),
            deviceId = o.optLong("device_id", 0L),
        )
    }

    fun encodeSyncConfig(
        server: String,
        token: String,
        emulators: List<ConfiguredEmulator>,
        skipTypes: List<String> = emptyList(),
    ): String {
        val emArr = JSONArray()
        emulators.filter { it.enabled }.forEach { e ->
            emArr.put(
                JSONObject()
                    .put("type", e.type)
                    .put("path", e.path),
            )
        }
        val skipArr = JSONArray()
        skipTypes.forEach { skipArr.put(it) }
        return JSONObject()
            .put("server", server)
            .put("token", token)
            .put("emulators", emArr)
            .put("skip_types", skipArr)
            .toString()
    }

    fun parseSyncReport(raw: String): SyncReport {
        val o = JSONObject(raw)
        val rArr = o.optJSONArray("results")
        val results = if (rArr != null) {
            List(rArr.length()) { i ->
                val r = rArr.getJSONObject(i)
                SyncItem(
                    emulator = r.optString("emulator", ""),
                    game = r.optString("game", ""),
                    profile = r.optString("profile", ""),
                    action = r.optString("action", ""),
                    line = r.optLong("line", 0L),
                    snapshot = r.optLong("snapshot", 0L),
                    error = r.optString("error", ""),
                )
            }
        } else {
            emptyList()
        }
        val pArr = o.optJSONArray("profiles")
        val profiles = if (pArr != null) {
            List(pArr.length()) { i ->
                val p = pArr.getJSONObject(i)
                SyncProfileStatus(
                    id = p.optString("id", ""),
                    label = p.optString("label", ""),
                    bound = p.optBoolean("bound", false),
                    player = p.optString("player", ""),
                )
            }
        } else {
            emptyList()
        }
        val sArr = o.optJSONArray("skipped")
        val skipped = if (sArr != null) List(sArr.length()) { i -> sArr.getString(i) } else emptyList()
        return SyncReport(
            syncedAt = o.optLong("synced_at", 0L),
            results = results,
            profiles = profiles,
            skipped = skipped,
            pushed = o.optInt("pushed", 0),
            pulled = o.optInt("pulled", 0),
            conflicts = o.optInt("conflicts", 0),
            unboundProfiles = o.optInt("unbound_profiles", 0),
            failed = o.optInt("failed", 0),
            error = o.optString("error", ""),
        )
    }

    fun encodeConfiguredEmulators(list: List<ConfiguredEmulator>): String {
        val arr = JSONArray()
        list.forEach { e ->
            arr.put(
                JSONObject()
                    .put("type", e.type)
                    .put("path", e.path)
                    .put("enabled", e.enabled)
                    .put("label", e.label),
            )
        }
        return arr.toString()
    }

    fun parseConfiguredEmulators(raw: String): List<ConfiguredEmulator> {
        if (raw.isBlank()) return emptyList()
        return try {
            val arr = JSONArray(raw)
            List(arr.length()) { i ->
                val o = arr.getJSONObject(i)
                ConfiguredEmulator(
                    type = o.getString("type"),
                    path = o.getString("path"),
                    enabled = o.optBoolean("enabled", true),
                    label = o.optString("label", ""),
                )
            }
        } catch (_: Exception) {
            emptyList()
        }
    }
}
