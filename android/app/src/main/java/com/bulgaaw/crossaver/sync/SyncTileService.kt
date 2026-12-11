package com.bulgaaw.crossaver.sync

import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import android.widget.Toast
import com.bulgaaw.crossaver.data.AppConfigStore
import com.bulgaaw.crossaver.model.needFileAccess
import com.bulgaaw.crossaver.util.StorageHelper

/**
 * Quick Settings Tile letting players trigger a save sync right after closing
 * an emulator without leaving the launcher.
 */
class SyncTileService : TileService() {

    override fun onStartListening() {
        super.onStartListening()
        val cfg = AppConfigStore(this).load()
        qsTile?.apply {
            state = if (cfg.isPaired && cfg.emulators.any { it.enabled }) {
                Tile.STATE_INACTIVE
            } else {
                Tile.STATE_UNAVAILABLE
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                subtitle = if (cfg.isPaired) "${cfg.emulators.count { it.enabled }} emulators" else "Not linked"
            }
            updateTile()
        }
    }

    override fun onClick() {
        super.onClick()
        val cfg = AppConfigStore(this).load()
        if (!cfg.isPaired) {
            Toast.makeText(this, "Open crossaver to link this device first.", Toast.LENGTH_SHORT).show()
            return
        }
        if (cfg.emulators.needFileAccess() && !StorageHelper.hasStorageAccess(this)) {
            Toast.makeText(this, "Grant file access in crossaver first.", Toast.LENGTH_SHORT).show()
            return
        }
        SyncWorker.enqueueNow(this, notifyAlways = true)
        Toast.makeText(this, "Syncing saves…", Toast.LENGTH_SHORT).show()
    }
}
