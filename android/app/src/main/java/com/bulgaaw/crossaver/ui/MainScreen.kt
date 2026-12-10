package com.bulgaaw.crossaver.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Error
import androidx.compose.material.icons.filled.FolderOpen
import androidx.compose.material.icons.filled.Gamepad
import androidx.compose.material.icons.filled.Link
import androidx.compose.material.icons.filled.OpenInBrowser
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Sync
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExposedDropdownMenuBox
import androidx.compose.material3.ExposedDropdownMenuDefaults
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuAnchorType
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.bulgaaw.crossaver.BuildConfig
import com.bulgaaw.crossaver.model.ConfiguredEmulator
import com.bulgaaw.crossaver.model.EmulatorSpec
import com.bulgaaw.crossaver.model.SyncItem
import com.bulgaaw.crossaver.model.SyncReport
import java.text.DateFormat
import java.util.Date

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MainScreen(
    state: MainUiState,
    onRequestStorageAccess: () -> Unit,
    onOpenUrl: (String) -> Unit,
    onPickFolder: (onPicked: (String) -> Unit) -> Unit,
    onStartPairing: (serverUrl: String, deviceName: String) -> Unit,
    onCancelPairing: () -> Unit,
    onSyncNow: () -> Unit,
    onAutoDiscover: () -> Unit,
    onProbeFolder: (type: String, path: String) -> Unit,
    onClearProbe: () -> Unit,
    onAddEmulator: (type: String, path: String) -> Unit,
    onToggleEmulator: (index: Int, enabled: Boolean) -> Unit,
    onRemoveEmulator: (index: Int) -> Unit,
    onUpdateAutoSync: (enabled: Boolean, minutes: Long) -> Unit,
    onUnlinkDevice: () -> Unit,
    onDismissBanner: () -> Unit,
) {
    val snackbarHostState = remember { SnackbarHostState() }
    var selectedTab by rememberSaveable { mutableIntStateOf(0) }
    var showAddDialog by rememberSaveable { mutableStateOf(false) }

    LaunchedEffect(state.bannerMessage) {
        val msg = state.bannerMessage
        if (!msg.isNullOrBlank()) {
            snackbarHostState.showSnackbar(msg)
            onDismissBanner()
        }
    }

    Scaffold(
        snackbarHost = { SnackbarHost(snackbarHostState) },
        topBar = {
            TopAppBar(
                title = { Text("crossaver", fontWeight = FontWeight.SemiBold) },
                colors = TopAppBarDefaults.topAppBarColors(
                    containerColor = MaterialTheme.colorScheme.primary,
                    titleContentColor = MaterialTheme.colorScheme.onPrimary,
                    actionIconContentColor = MaterialTheme.colorScheme.onPrimary,
                ),
                actions = {
                    if (state.config.isPaired) {
                        IconButton(onClick = { onOpenUrl(state.config.serverUrl) }) {
                            Icon(Icons.Default.OpenInBrowser, contentDescription = "Open web panel")
                        }
                    }
                },
            )
        },
        bottomBar = {
            if (state.config.isPaired) {
                NavigationBar {
                    NavigationBarItem(
                        selected = selectedTab == 0,
                        onClick = { selectedTab = 0 },
                        icon = { Icon(Icons.Default.Sync, contentDescription = null) },
                        label = { Text("Sync") },
                    )
                    NavigationBarItem(
                        selected = selectedTab == 1,
                        onClick = { selectedTab = 1 },
                        icon = { Icon(Icons.Default.Gamepad, contentDescription = null) },
                        label = { Text("Emulators") },
                    )
                    NavigationBarItem(
                        selected = selectedTab == 2,
                        onClick = { selectedTab = 2 },
                        icon = { Icon(Icons.Default.Settings, contentDescription = null) },
                        label = { Text("Settings") },
                    )
                }
            }
        },
    ) { padding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(padding),
        ) {
            if (!state.config.isPaired) {
                PairingScreen(
                    state = state,
                    onRequestStorageAccess = onRequestStorageAccess,
                    onStartPairing = onStartPairing,
                    onCancelPairing = onCancelPairing,
                    onOpenUrl = onOpenUrl,
                )
            } else {
                when (selectedTab) {
                    0 -> SyncTab(
                        state = state,
                        onRequestStorageAccess = onRequestStorageAccess,
                        onSyncNow = onSyncNow,
                        onOpenEmulators = { selectedTab = 1 },
                        onOpenUrl = onOpenUrl,
                    )

                    1 -> EmulatorsTab(
                        state = state,
                        onRequestStorageAccess = onRequestStorageAccess,
                        onAutoDiscover = onAutoDiscover,
                        onOpenAddDialog = {
                            onClearProbe()
                            showAddDialog = true
                        },
                        onToggleEmulator = onToggleEmulator,
                        onRemoveEmulator = onRemoveEmulator,
                    )

                    2 -> SettingsTab(
                        state = state,
                        onOpenUrl = onOpenUrl,
                        onUpdateAutoSync = onUpdateAutoSync,
                        onUnlinkDevice = onUnlinkDevice,
                    )
                }
            }
        }
    }

    if (showAddDialog) {
        AddEmulatorDialog(
            specs = state.specs,
            probing = state.probing,
            probeResult = state.probeResult,
            probeError = state.probeError,
            onPickFolder = onPickFolder,
            onProbeFolder = onProbeFolder,
            onDismiss = {
                showAddDialog = false
                onClearProbe()
            },
            onConfirm = { type, path ->
                onAddEmulator(type, path)
                showAddDialog = false
            },
        )
    }
}

@Composable
private fun StoragePermissionCard(onRequestStorageAccess: () -> Unit) {
    Card(
        colors = CardDefaults.cardColors(containerColor = CrossaverWarnContainer),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Icon(Icons.Default.Warning, contentDescription = null, tint = CrossaverWarn)
                Spacer(Modifier.width(8.dp))
                Text(
                    "File access required",
                    style = MaterialTheme.typography.titleMedium,
                    color = CrossaverWarn,
                    fontWeight = FontWeight.SemiBold,
                )
            }
            Text(
                "crossaver needs All Files Access to read and write saves inside your emulator folders (Eden, Cemu, Dolphin, PPSSPP, Azahar, NetherSX2).",
                style = MaterialTheme.typography.bodyMedium,
                color = Color(0xFF451A03),
            )
            Button(onClick = onRequestStorageAccess) {
                Text("Grant file access")
            }
        }
    }
}

@Composable
private fun PairingScreen(
    state: MainUiState,
    onRequestStorageAccess: () -> Unit,
    onStartPairing: (String, String) -> Unit,
    onCancelPairing: () -> Unit,
    onOpenUrl: (String) -> Unit,
) {
    var serverUrl by rememberSaveable { mutableStateOf(state.config.serverUrl) }
    var deviceName by rememberSaveable { mutableStateOf(state.config.deviceName) }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(20.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text(
            "Link this device",
            style = MaterialTheme.typography.headlineSmall,
            fontWeight = FontWeight.SemiBold,
        )
        Text(
            "Sync saves between your phone, PC emulators, Switch, and Wii U on crossaver.bulgaaw.com or your own server.",
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )

        if (!state.hasStorageAccess) {
            StoragePermissionCard(onRequestStorageAccess)
        }

        if (state.pairing == null) {
            OutlinedTextField(
                value = serverUrl,
                onValueChange = { serverUrl = it },
                label = { Text("Server address") },
                placeholder = { Text("https://crossaver.bulgaaw.com") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedTextField(
                value = deviceName,
                onValueChange = { deviceName = it },
                label = { Text("Device name") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
            )
            if (!state.pairingError.isNullOrBlank()) {
                Text(
                    state.pairingError,
                    color = MaterialTheme.colorScheme.error,
                    style = MaterialTheme.typography.bodyMedium,
                )
            }
            Button(
                onClick = { onStartPairing(serverUrl, deviceName) },
                enabled = !state.pairingBusy,
                modifier = Modifier
                    .fillMaxWidth()
                    .height(50.dp),
            ) {
                if (state.pairingBusy) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(20.dp),
                        color = MaterialTheme.colorScheme.onPrimary,
                        strokeWidth = 2.dp,
                    )
                    Spacer(Modifier.width(10.dp))
                } else {
                    Icon(Icons.Default.Link, contentDescription = null)
                    Spacer(Modifier.width(8.dp))
                }
                Text("Link device")
            }
        } else {
            Card(modifier = Modifier.fillMaxWidth()) {
                Column(
                    modifier = Modifier.padding(20.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Text("Approve this code in your browser", style = MaterialTheme.typography.titleMedium)
                    Text(
                        state.pairing.code,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 32.sp,
                        fontWeight = FontWeight.Bold,
                        color = MaterialTheme.colorScheme.primary,
                    )
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                        Spacer(Modifier.width(8.dp))
                        Text(
                            "Waiting for approval…",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    if (state.pairing.linkUrl.isNotBlank()) {
                        Button(
                            onClick = { onOpenUrl(state.pairing.linkUrl) },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Icon(Icons.Default.OpenInBrowser, contentDescription = null)
                            Spacer(Modifier.width(8.dp))
                            Text("Open approval page")
                        }
                    }
                    TextButton(onClick = onCancelPairing) {
                        Text("Cancel")
                    }
                }
            }
        }
    }
}

@Composable
private fun SyncTab(
    state: MainUiState,
    onRequestStorageAccess: () -> Unit,
    onSyncNow: () -> Unit,
    onOpenEmulators: () -> Unit,
    onOpenUrl: (String) -> Unit,
) {
    val report = state.lastReport
    val enabledCount = state.config.emulators.count { it.enabled }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (!state.hasStorageAccess) {
            item { StoragePermissionCard(onRequestStorageAccess) }
        }

        item {
            Card(modifier = Modifier.fillMaxWidth()) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                state.config.deviceName,
                                style = MaterialTheme.typography.titleMedium,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                state.config.serverUrl,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        AssistChip(
                            onClick = onOpenEmulators,
                            label = { Text("$enabledCount emulator${if (enabledCount == 1) "" else "s"}") },
                        )
                    }

                    Button(
                        onClick = onSyncNow,
                        enabled = !state.syncing && state.hasStorageAccess && enabledCount > 0,
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(52.dp),
                    ) {
                        if (state.syncing) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(20.dp),
                                color = MaterialTheme.colorScheme.onPrimary,
                                strokeWidth = 2.dp,
                            )
                            Spacer(Modifier.width(10.dp))
                            Text("Syncing saves…")
                        } else {
                            Icon(Icons.Default.Sync, contentDescription = null)
                            Spacer(Modifier.width(8.dp))
                            Text("Sync now")
                        }
                    }

                    if (enabledCount == 0) {
                        TextButton(onClick = onOpenEmulators) {
                            Text("Add your emulators first →")
                        }
                    }

                    if (!state.syncError.isNullOrBlank()) {
                        Text(
                            state.syncError,
                            color = MaterialTheme.colorScheme.error,
                            style = MaterialTheme.typography.bodyMedium,
                        )
                    }

                    if (report != null && report.syncedAt > 0) {
                        val formatted = remember(report.syncedAt) {
                            DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT)
                                .format(Date(report.syncedAt * 1000L))
                        }
                        Text(
                            "Last sync: $formatted · ${report.pushed} pushed · ${report.pulled} pulled · ${report.conflicts} conflicts",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }

        if (report != null && report.unboundProfiles > 0) {
            item {
                Card(
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.primaryContainer),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            "${report.unboundProfiles} profile(s) waiting to be bound",
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                        )
                        val unboundNames = report.profiles.filter { !it.bound }.joinToString(", ") { it.label.ifBlank { it.id } }
                        Text(
                            "Assign $unboundNames to a player on the Devices page so crossaver knows whose saves they belong to.",
                            style = MaterialTheme.typography.bodySmall,
                        )
                        Button(onClick = { onOpenUrl("${state.config.serverUrl}/devices") }) {
                            Icon(Icons.Default.OpenInBrowser, contentDescription = null)
                            Spacer(Modifier.width(8.dp))
                            Text("Open Devices in panel")
                        }
                    }
                }
            }
        }

        if (report != null && report.conflicts > 0) {
            item {
                Card(
                    colors = CardDefaults.cardColors(containerColor = CrossaverWarnContainer),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            "${report.conflicts} save conflict(s) need your choice",
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = CrossaverWarn,
                        )
                        Text(
                            "Both this device and another device played since the last sync. Nothing was overwritten — pick which save to keep in the web panel.",
                            style = MaterialTheme.typography.bodySmall,
                            color = Color(0xFF451A03),
                        )
                    }
                }
            }
        }

        if (report != null && report.results.isNotEmpty()) {
            item {
                Text(
                    "Latest results",
                    style = MaterialTheme.typography.titleSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            items(report.results) { item ->
                SyncResultRow(
                    item = item,
                    serverUrl = state.config.serverUrl,
                    onOpenUrl = onOpenUrl,
                )
            }
        }
    }
}

@Composable
private fun SyncResultRow(
    item: SyncItem,
    serverUrl: String,
    onOpenUrl: (String) -> Unit,
) {
    val isConflict = item.action == "conflict" || item.action == "wait"
    val isError = item.error.isNotBlank()
    val statusText = when {
        isError -> "Error"
        item.action == "push" -> "Pushed"
        item.action == "pull" -> "Pulled"
        isConflict -> "Conflict"
        item.action == "unbound" -> "Unbound"
        else -> "Up to date"
    }
    val statusColor = when {
        isError -> MaterialTheme.colorScheme.error
        isConflict -> CrossaverWarn
        item.action == "push" || item.action == "pull" -> CrossaverSuccess
        else -> MaterialTheme.colorScheme.onSurfaceVariant
    }

    Card(modifier = Modifier.fillMaxWidth()) {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        item.game.ifBlank { item.emulator },
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.Medium,
                        fontFamily = FontFamily.Monospace,
                    )
                    Text(
                        "${item.emulator}${if (item.profile.isNotBlank()) " · ${item.profile}" else ""}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Icon(
                        imageVector = when {
                            isError -> Icons.Default.Error
                            isConflict -> Icons.Default.Warning
                            else -> Icons.Default.CheckCircle
                        },
                        contentDescription = null,
                        tint = statusColor,
                        modifier = Modifier.size(18.dp),
                    )
                    Spacer(Modifier.width(4.dp))
                    Text(
                        statusText,
                        style = MaterialTheme.typography.labelMedium,
                        color = statusColor,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
            if (isError) {
                Text(
                    item.error,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error,
                )
            }
            if (isConflict && item.line > 0) {
                OutlinedButton(
                    onClick = { onOpenUrl("$serverUrl/games/${item.line}") },
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Default.OpenInBrowser, contentDescription = null)
                    Spacer(Modifier.width(8.dp))
                    Text("Resolve conflict in panel")
                }
            }
        }
    }
}

@Composable
private fun EmulatorsTab(
    state: MainUiState,
    onRequestStorageAccess: () -> Unit,
    onAutoDiscover: () -> Unit,
    onOpenAddDialog: () -> Unit,
    onToggleEmulator: (Int, Boolean) -> Unit,
    onRemoveEmulator: (Int) -> Unit,
) {
    val specsByType = remember(state.specs) { state.specs.associateBy { it.type } }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (!state.hasStorageAccess) {
            item { StoragePermissionCard(onRequestStorageAccess) }
        }

        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Button(
                    onClick = onOpenAddDialog,
                    modifier = Modifier.weight(1f),
                ) {
                    Icon(Icons.Default.Add, contentDescription = null)
                    Spacer(Modifier.width(6.dp))
                    Text("Add emulator")
                }
                OutlinedButton(
                    onClick = onAutoDiscover,
                    enabled = state.hasStorageAccess,
                    modifier = Modifier.weight(1f),
                ) {
                    Icon(Icons.Default.Search, contentDescription = null)
                    Spacer(Modifier.width(6.dp))
                    Text("Auto-detect")
                }
            }
        }

        if (state.config.emulators.isEmpty()) {
            item {
                Card(modifier = Modifier.fillMaxWidth()) {
                    Column(
                        modifier = Modifier.padding(20.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            "No emulators configured yet",
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Text(
                            "Supports Eden, Citron, Sudachi, yuzu, Kenji-NX, Ryujinx, Cemu, Dolphin (GameCube/Wii), PPSSPP, Azahar/Citra (3DS), NetherSX2/AetherSX2 (PS2), and RetroArch.",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        Text(
                            "Tip: On Android 11+, set a user data folder outside Android/data in your emulator settings so crossaver can reach it cleanly.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        } else {
            itemsIndexed(state.config.emulators) { index, em ->
                val spec = specsByType[em.type]
                EmulatorCard(
                    emulator = em,
                    spec = spec,
                    onToggle = { onToggleEmulator(index, it) },
                    onRemove = { onRemoveEmulator(index) },
                )
            }
        }
    }
}

@Composable
private fun EmulatorCard(
    emulator: ConfiguredEmulator,
    spec: EmulatorSpec?,
    onToggle: (Boolean) -> Unit,
    onRemove: () -> Unit,
) {
    Card(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    "${spec?.name ?: emulator.type} · ${spec?.platform ?: ""}".trimEnd(' ', '·'),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                )
                Text(
                    emulator.path,
                    style = MaterialTheme.typography.bodySmall,
                    fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Switch(checked = emulator.enabled, onCheckedChange = onToggle)
            IconButton(onClick = onRemove) {
                Icon(Icons.Default.Delete, contentDescription = "Remove")
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AddEmulatorDialog(
    specs: List<EmulatorSpec>,
    probing: Boolean,
    probeResult: com.bulgaaw.crossaver.model.ProbeResult?,
    probeError: String?,
    onPickFolder: (onPicked: (String) -> Unit) -> Unit,
    onProbeFolder: (type: String, path: String) -> Unit,
    onDismiss: () -> Unit,
    onConfirm: (type: String, path: String) -> Unit,
) {
    var expanded by remember { mutableStateOf(false) }
    var selectedSpec by remember(specs) { mutableStateOf(specs.firstOrNull()) }
    var path by remember {
        mutableStateOf(
            specs.firstOrNull()?.defaultPaths?.firstOrNull()?.let { "/storage/emulated/0/$it" } ?: "",
        )
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Add emulator") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                ExposedDropdownMenuBox(
                    expanded = expanded,
                    onExpandedChange = { expanded = !expanded },
                ) {
                    OutlinedTextField(
                        value = selectedSpec?.let { "${it.name} (${it.platform})" } ?: "",
                        onValueChange = {},
                        readOnly = true,
                        label = { Text("Emulator") },
                        trailingIcon = { ExposedDropdownMenuDefaults.TrailingIcon(expanded = expanded) },
                        modifier = Modifier
                            .menuAnchor(MenuAnchorType.PrimaryNotEditable)
                            .fillMaxWidth(),
                    )
                    ExposedDropdownMenu(
                        expanded = expanded,
                        onDismissRequest = { expanded = false },
                    ) {
                        specs.forEach { spec ->
                            DropdownMenuItem(
                                text = { Text("${spec.name} · ${spec.platform}") },
                                onClick = {
                                    selectedSpec = spec
                                    expanded = false
                                    val suggestion = spec.defaultPaths.firstOrNull()?.let { "/storage/emulated/0/$it" } ?: ""
                                    path = suggestion
                                    if (suggestion.isNotBlank()) {
                                        onProbeFolder(spec.type, suggestion)
                                    }
                                },
                            )
                        }
                    }
                }

                selectedSpec?.hint?.takeIf { it.isNotBlank() }?.let { hint ->
                    Text(
                        hint,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }

                OutlinedTextField(
                    value = path,
                    onValueChange = { path = it },
                    label = { Text("User data folder") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )

                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(
                        onClick = {
                            onPickFolder { picked ->
                                path = picked
                                selectedSpec?.let { onProbeFolder(it.type, picked) }
                            }
                        },
                        modifier = Modifier.weight(1f),
                    ) {
                        Icon(Icons.Default.FolderOpen, contentDescription = null)
                        Spacer(Modifier.width(6.dp))
                        Text("Browse")
                    }
                    OutlinedButton(
                        onClick = { selectedSpec?.let { onProbeFolder(it.type, path) } },
                        enabled = !probing && path.isNotBlank() && selectedSpec != null,
                    ) {
                        Text("Check")
                    }
                }

                when {
                    probing -> {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                            Spacer(Modifier.width(8.dp))
                            Text("Inspecting folder…", style = MaterialTheme.typography.bodySmall)
                        }
                    }

                    probeResult != null -> {
                        Text(
                            "Ready: ${probeResult.savesCount} save(s), ${probeResult.profiles.size} profile(s) detected.",
                            style = MaterialTheme.typography.bodySmall,
                            color = CrossaverSuccess,
                            fontWeight = FontWeight.Medium,
                        )
                    }

                    !probeError.isNullOrBlank() -> {
                        Text(
                            probeError,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error,
                        )
                    }
                }
            }
        },
        confirmButton = {
            Button(
                onClick = { selectedSpec?.let { onConfirm(it.type, path) } },
                enabled = selectedSpec != null && path.isNotBlank(),
            ) {
                Text("Add")
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text("Cancel")
            }
        },
    )
}

@Composable
private fun SettingsTab(
    state: MainUiState,
    onOpenUrl: (String) -> Unit,
    onUpdateAutoSync: (Boolean, Long) -> Unit,
    onUnlinkDevice: () -> Unit,
) {
    var confirmUnlink by remember { mutableStateOf(false) }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Card(modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("Connection", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                Text("Server: ${state.config.serverUrl}", style = MaterialTheme.typography.bodyMedium)
                Text("Device: ${state.config.deviceName}", style = MaterialTheme.typography.bodyMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(onClick = { onOpenUrl("${state.config.serverUrl}/devices") }) {
                        Text("Devices")
                    }
                    OutlinedButton(onClick = { onOpenUrl(state.config.serverUrl) }) {
                        Text("Games")
                    }
                }
            }
        }

        Card(modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            "Periodic background sync",
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Text(
                            "Runs via WorkManager when online. Make sure emulators are closed when background sync runs, or use the Quick Settings tile after playing.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    Switch(
                        checked = state.config.autoSyncEnabled,
                        onCheckedChange = { onUpdateAutoSync(it, state.config.autoSyncMinutes) },
                    )
                }
                if (state.config.autoSyncEnabled) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(15L, 30L, 60L).forEach { mins ->
                            FilterChip(
                                selected = state.config.autoSyncMinutes == mins,
                                onClick = { onUpdateAutoSync(true, mins) },
                                label = { Text("${mins}m") },
                            )
                        }
                    }
                }
            }
        }

        Card(modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("Account & Device", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                OutlinedButton(
                    onClick = { confirmUnlink = true },
                    colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                ) {
                    Text("Unlink this device")
                }
                Text(
                    "crossaver Android ${BuildConfig.VERSION_NAME}",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }

    if (confirmUnlink) {
        AlertDialog(
            onDismissRequest = { confirmUnlink = false },
            title = { Text("Unlink this device?") },
            text = { Text("Your local saves and server history stay intact. You'll need to pair again to resume syncing.") },
            confirmButton = {
                Button(
                    onClick = {
                        confirmUnlink = false
                        onUnlinkDevice()
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                ) {
                    Text("Unlink")
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmUnlink = false }) { Text("Cancel") }
            },
        )
    }
}
