package com.bulgaaw.crossaver

import android.Manifest
import android.content.Intent
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.runtime.getValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import com.bulgaaw.crossaver.ui.CrossaverTheme
import com.bulgaaw.crossaver.ui.MainScreen
import com.bulgaaw.crossaver.sync.SyncWorker
import com.bulgaaw.crossaver.ui.MainViewModel
import com.bulgaaw.crossaver.util.StorageHelper
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class MainActivity : ComponentActivity() {
    private val vm: MainViewModel by viewModels()
    private var pendingFolderCallback: ((StorageHelper.Folder) -> Unit)? = null

    private val legacyStoragePerm = registerForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions(),
    ) {
        vm.refreshPermissionsAndReport()
    }

    private val manageFilesLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) {
        vm.refreshPermissionsAndReport()
    }

    private val notifPerm = registerForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { }

    private val pickFolderLauncher = registerForActivityResult(
        ActivityResultContracts.OpenDocumentTree(),
    ) { uri ->
        val cb = pendingFolderCallback
        pendingFolderCallback = null
        if (uri != null && cb != null) {
            lifecycleScope.launch {
                withContext(Dispatchers.IO) { StorageHelper.pickedFolder(this@MainActivity, uri) }?.let(cb)
            }
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        SyncWorker.cancelLegacyPeriodic(this)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            notifPerm.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        handleDeepLink(intent)

        setContent {
            CrossaverTheme {
                val state by vm.state.collectAsStateWithLifecycle()
                MainScreen(
                    state = state,
                    onRequestStorageAccess = { requestStorageAccess() },
                    onOpenUrl = { url -> StorageHelper.openUrl(this, url) },
                    onPickFolder = { cb ->
                        pendingFolderCallback = cb
                        pickFolderLauncher.launch(null)
                    },
                    onStartPairing = { server, name ->
                        vm.startPairing(server, name) { linkUrl ->
                            StorageHelper.openUrl(this, linkUrl)
                        }
                    },
                    onCancelPairing = vm::cancelPairing,
                    onSyncNow = vm::syncNow,
                    onAutoDiscover = { vm.autoDiscoverEmulators(silent = false) },
                    onProbeFolder = vm::probeFolder,
                    onClearProbe = vm::clearProbe,
                    onAddEmulator = vm::addEmulator,
                    onToggleEmulator = vm::toggleEmulator,
                    onRemoveEmulator = vm::removeEmulator,
                    onUnlinkDevice = vm::unlinkDevice,
                    onDismissBanner = vm::clearBanner,
                )
            }
        }
    }

    override fun onResume() {
        super.onResume()
        vm.refreshPermissionsAndReport()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleDeepLink(intent)
    }

    private fun handleDeepLink(intent: Intent?) {
        val data = intent?.data ?: return
        if (data.scheme == "crossaver" && data.host == "paired") {
            vm.onReturnedFromPairingDeepLink()
        }
    }

    private fun requestStorageAccess() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            manageFilesLauncher.launch(StorageHelper.manageAllFilesIntent(this))
        } else {
            legacyStoragePerm.launch(
                arrayOf(
                    Manifest.permission.READ_EXTERNAL_STORAGE,
                    Manifest.permission.WRITE_EXTERNAL_STORAGE,
                ),
            )
        }
    }
}
